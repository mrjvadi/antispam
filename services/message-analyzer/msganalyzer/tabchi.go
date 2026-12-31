package msganalyzer

import (
	"context"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// tabchiStatusCache is the narrow slice of *redisstore.Store TabchiShouldBan
// and recordTabchiEvidence need for their read-through/invalidated cache in
// front of pgstore.TabchiStatus — kept as its own optional interface,
// matching recentFeaturesPusher's own pattern in recentfeatures.go, so the
// existing storeIface test mocks (which have no reason to model this cache)
// keep satisfying storeIface unchanged.
type tabchiStatusCache interface {
	GetTabchiStatusCache(ctx context.Context, userID int64) (status string, found bool, err error)
	SetTabchiStatusCache(ctx context.Context, userID int64, status string, ttl time.Duration) error
	ClearTabchiStatusCache(ctx context.Context, userID int64) error
}

// tabchiStatusCacheTTL: TabchiShouldBan runs on every single message in
// every group with BlockTabchi on, so this is a genuine per-message hot
// path — but it also gates an automated ban, which makes it
// security-relevant in a way most of this codebase's read caches are not:
// a stale "not confirmed" answer lets a few more ad messages through
// before the ban catches up. Kept short (seconds, not minutes) for that
// reason, even though every write path that can actually change a user's
// status (SetTabchiStatus's admin override, RecordTabchiEvidence's
// auto-confirm/clear transition — see recordTabchiEvidence below) already
// invalidates this cache directly; the TTL only bounds the damage from
// whichever future write path forgets to. 10 seconds is enough to absorb
// a burst of messages from the same user in the same group — the actual
// hot-path benefit — without letting a missed invalidation stay wrong for
// long.
const tabchiStatusCacheTTL = 10 * time.Second

// tabchi.go decides which Rule Engine violations count as evidence that a
// user is a تبچی (Tabchi — an automated advertising account; see
// db/migrations/024_tabchi.sql). The scoring itself lives in
// shared/pgstore.ScoreTabchi; this file only answers the narrower
// question "is this particular message, in this particular place,
// evidence at all?" — and it lives in message-analyzer specifically
// because this is the one service that already holds both the violation
// and the group's settings, so the check costs no extra lookup.

// tabchiEvidenceKind maps an ad-shaped violation to its evidence kind.
// Only these three count toward the ad ratio: they are the violation
// types that actually mean "this message was promotional". Profanity,
// emoji spam, flood and the rest say something about a user's manners,
// not about them running an ad campaign, and including them would drag
// ordinary rude users into a Tabchi verdict.
func tabchiEvidenceKind(t models.ViolationType) (string, bool) {
	switch t {
	case models.ViolationCrossGroup:
		return pgstore.TabchiEvidenceCrossGroup, true
	case models.ViolationLink:
		return pgstore.TabchiEvidenceLinkSpam, true
	case models.ViolationForwarded:
		return pgstore.TabchiEvidenceForwarded, true
	}
	return "", false
}

// tabchiEvidenceFor returns the evidence kinds this message contributes,
// or nothing at all when the message must not count.
//
// The AdRestrictive gate is the important half. A group (or a single
// forum topic) that permits both links and forwards has declared itself
// an advertising venue; a promotional message there is what that room is
// for, and counting it would flag every ordinary participant of an ad
// group as a Tabchi — the exact failure mode the user called out
// ("باعث میشه همه‌ی افراد داخل اون چت رو به عنوان تبچی شناسایی بشه").
//
// Note this runs off the violations the Rule Engine produced, which in an
// ad-permissive group would mostly not exist anyway (the link/forward
// rules are off there). The explicit gate matters for the cases that
// survive that — above all CrossGroupRule, which is driven by
// CrossGroupEnabled alone and fires regardless of a group's link/forward
// policy.
func tabchiEvidenceFor(settings groupsettings.Settings, topicID int64, violations []models.Violation) []string {
	if !settings.AdRestrictive(topicID) {
		return nil
	}
	var kinds []string
	seen := make(map[string]bool, 3)
	for _, v := range violations {
		kind, ok := tabchiEvidenceKind(v.Type)
		if !ok || seen[kind] {
			continue
		}
		seen[kind] = true
		kinds = append(kinds, kind)
	}
	return kinds
}

// recordTabchiEvidence is the observation half: it records what this
// message contributes and, if that tips the sender over the confirmation
// line, hands off to enforcement. Entirely best-effort — a Tabchi
// bookkeeping failure must never affect whether this message's real
// moderation actions get published, so every error here is logged and
// swallowed (the same contract archiveViolations already follows).
func (a *Analyzer) recordTabchiEvidence(ctx context.Context, event models.TextEvent, settings groupsettings.Settings, violations []models.Violation) {
	if a.pg == nil || event.UserID == 0 {
		return
	}
	kinds := tabchiEvidenceFor(settings, event.MessageThreadID, violations)
	if len(kinds) == 0 {
		return
	}

	for _, kind := range kinds {
		state, newlyConfirmed, err := a.pg.RecordTabchiEvidence(
			ctx, event.UserID, kind, event.ChatID,
			fmt.Sprintf("msg:%d", event.MessageID), pgstore.DefaultTabchiThresholds())
		if err != nil {
			a.log.Warn("tabchi: evidence record failed", logger.Error(err),
				logger.Int64("user_id", event.UserID), logger.String("kind", kind))
			continue
		}
		// Invalidate TabchiShouldBan's cache whenever this call could have
		// changed the persisted status — the early-return no-op for an
		// already-terminal (confirmed/cleared) user in
		// pgstore.RecordTabchiEvidence means this is occasionally a no-op
		// clear too, but that costs one cheap Redis DEL and is far simpler
		// than threading "did status actually change" back out of pgstore.
		if cache, ok := a.store.(tabchiStatusCache); ok && cache != nil {
			if err := cache.ClearTabchiStatusCache(ctx, event.UserID); err != nil {
				a.log.Debug("tabchi: status cache invalidation failed", logger.Error(err),
					logger.Int64("user_id", event.UserID))
			}
		}
		if newlyConfirmed {
			a.log.Warn("tabchi: user confirmed",
				logger.Int64("user_id", event.UserID),
				logger.Float64("score", state.Score),
				logger.Int64("ad_messages", state.AdMessages),
				logger.Int64("groups_hit", state.GroupsHit))
			a.enforceTabchi(ctx, event.UserID)
		}
	}
}

// tabchiFanoutDecision is the pure per-destination-group gate for the
// fan-out: "ban", "dry_run", or "" (skip this group). Unknown settings,
// anti-spam off, tabchi not opted in, and target immunity in the
// destination group all skip.
func tabchiFanoutDecision(snap *groupsettings.Snapshot, settingsErr error, userID int64) string {
	if settingsErr != nil || snap == nil {
		return ""
	}
	if !snap.Settings.AntiSpamEnabled || !snap.Settings.BlockTabchi {
		return ""
	}
	if snapshotImmune(snap, userID) {
		return ""
	}
	if snap.Settings.DryRunEnabled {
		return "dry_run"
	}
	return "ban"
}

// enforceTabchi fans a freshly-confirmed Tabchi out to exactly the groups
// that asked for it — the user's own description: "داخل هر گروهی که قفل
// تبچی فعال شد چک میکنیم ببینیم این ایدی داخل گروهش هست یا نه".
//
// Deliberately NOT an ActionGlobalBan: that would ban across every group
// the bot serves and add a blacklist row, overriding groups that never
// opted in. Instead each opted-in group the user is actually known to be
// in gets its own scoped ban, and every other group is left alone.
func (a *Analyzer) enforceTabchi(ctx context.Context, userID int64) {
	groupIDs, err := a.pg.GetGroupsForUser(ctx, userID)
	if err != nil {
		a.log.Warn("tabchi: group lookup failed", logger.Error(err), logger.Int64("user_id", userID))
		return
	}
	for _, groupID := range groupIDs {
		// Per-destination-group gate (court categories 1+6): the fan-out
		// checks THIS group's anti-spam switch, tabchi opt-in, dry-run,
		// and the target's VIP/exempt/admin immunity in THIS group. An
		// unknown settings read skips the group — never bans from a
		// default snapshot.
		if a.settings == nil {
			a.log.Warn("tabchi: settings store unwired — fan-out suppressed", logger.Int64("group_id", groupID))
			continue
		}
		snap, err := a.settings.Get(ctx, groupID)
		decision := tabchiFanoutDecision(snap, err, userID)
		if decision == "" {
			if err != nil || snap == nil {
				a.log.Warn("tabchi: destination settings unknown — group skipped", logger.Error(err), logger.Int64("group_id", groupID))
			}
			continue
		}
		req := models.ActionRequest{
			GroupID: groupID, UserID: userID, Action: models.ActionBan,
			Reason: "tabchi: confirmed advertising account", RuleName: "tabchi", Producer: "message-analyzer/tabchi",
		}
		if decision == "dry_run" {
			a.suppressDryRun(ctx, req)
			continue
		}
		if err := a.pub.Publish(ctx, req.ActionSubject(), req); err != nil {
			a.log.Warn("tabchi: ban publish failed", logger.Error(err), logger.Int64("group_id", groupID))
			continue
		}
		lang := locale.Lang(snap.Settings.Language)
		notice := models.ActionRequest{
			GroupID: groupID, UserID: userID, Action: models.ActionSendMessage,
			Reason: locale.T(lang, "auto.tabchi_banned", locale.Mention(userID, "")),
		}
		_ = a.pub.Publish(ctx, notice.ActionSubject(), notice)
	}
}

// publishBestEffort publishes an action, logging rather than returning a
// failure — used by the Tabchi enforcement paths, where a publish failure
// must not Nak and redeliver the whole message (that would risk banning
// the same user repeatedly on retry).
func (a *Analyzer) publishBestEffort(ctx context.Context, req models.ActionRequest) {
	if err := a.pub.Publish(ctx, req.ActionSubject(), req); err != nil {
		a.log.Warn("tabchi: action publish failed", logger.Error(err),
			logger.String("action", string(req.Action)), logger.Int64("group_id", req.GroupID))
	}
}

// TabchiShouldBan reports whether userID is a confirmed Tabchi that this
// group has opted into acting on. Used by the two enforcement entry
// points a user hits after being confirmed elsewhere — joining a group
// (events-manager) and speaking in one.
//
// cache is optional (nil-safe): a caller with no Redis-backed cache
// available (e.g. a test's fake store) simply always reads through to
// Postgres, exactly like this function's pre-cache behavior. On a cache
// hit or miss/error, this fails open toward Postgres — a Redis outage
// must never make this run any less correctly than it did before caching
// existed, only slower.
func TabchiShouldBan(ctx context.Context, pg *pgstore.Store, cache tabchiStatusCache, settings groupsettings.Settings, userID int64) bool {
	if pg == nil || !settings.BlockTabchi || userID == 0 {
		return false
	}
	if cache != nil {
		if status, found, err := cache.GetTabchiStatusCache(ctx, userID); err == nil && found {
			return status == pgstore.TabchiConfirmed
		}
	}
	status, err := pg.TabchiStatus(ctx, userID)
	if err != nil {
		return false // fail open — never block traffic on a bookkeeping lookup
	}
	if cache != nil {
		if err := cache.SetTabchiStatusCache(ctx, userID, status, tabchiStatusCacheTTL); err != nil {
			// Best-effort: this cache only ever smooths the hot path, so a
			// failed write here must never affect the ban decision itself.
			_ = err
		}
	}
	return status == pgstore.TabchiConfirmed
}

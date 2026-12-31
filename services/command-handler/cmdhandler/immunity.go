package cmdhandler

// immunity.go is the ONE shared target-immunity gate for every manual
// punitive path this service produces (fix-COURT.md §1.2, categories 2
// and 7, packages 4 and 10): ban/kick/mute/warn, deleting a user's
// message, purge, global/federation fan-out and review-queue approval.
//
// Court default for this cycle: VIP / exempt / admin immunity is closed
// against a manual punitive command too, not only against automation.
// The lawful route is two separate auditable steps — first remove the
// immunity (removevip/unexempt/demote/removebotadmin, each with its own
// audit), then punish. The group creator is absolutely immune, even
// against a super-admin. Fan-out, federation, review-queue approval and
// bulk delete never cross the destination group's immunity.
//
// The check is three-state in effect: immune, not immune, or unknown.
// Unknown (any lookup error) is fail-closed: no punitive action is
// published, the admin gets a clear retry message, and the refusal is
// audited. A default/empty snapshot is never a basis for punishment.

import (
	"context"
	"fmt"
	"strconv"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// Immunity kinds, recorded verbatim in audit metadata so a refusal says
// exactly which protection fired.
const (
	immunityCreator = "creator"
	immunityAdmin   = "admin"
	immunityVIP     = "vip"
	immunityExempt  = "exempt"
	// immunityDryRun / immunityDryRunUnknown are gatePunitiveTarget's
	// dry-run refusal kinds (fix-COURT.md category 6): the destination
	// group is in dry-run, or its settings could not be read clearly.
	immunityDryRun        = "dry_run"
	immunityDryRunUnknown = "dry_run_unknown"
)

// Producer values stamped on every punitive ActionRequest this service
// publishes (models.ActionRequest.Producer), so action-worker's final
// gate and audit can tell a manual command from fan-out, federation,
// review-queue approval and bulk delete without guessing from an empty
// RuleName.
const (
	producerManual      = "command-handler/manual"
	producerGlobal      = "command-handler/global"
	producerFederation  = "command-handler/federation"
	producerReviewQueue = "command-handler/review-queue"
	producerPurge       = "command-handler/purge"
	producerDelete      = "command-handler/delete"
	producerWarn        = "command-handler/warn"
	producerExecutor    = "commandengine/manual"
)

// checkTargetImmunity reports whether targetID is immune to a punitive
// action in groupID, and why. It reads, in order: the group's VIP and
// exemption lists and its registered (non-expired) admins from the
// settings snapshot, then the target's live Telegram standing
// (creator/administrator) — the snapshot's admin list is event-driven
// and creator-blind, so Telegram is the only source that can name the
// creator, and a Telegram administrator who is missing from our table
// is still an admin. Any lookup error is returned as an error and the
// caller must fail closed.
func (h *Handler) checkTargetImmunity(ctx context.Context, groupID, targetID int64) (immune bool, kind string, err error) {
	if targetID == 0 {
		return false, "", fmt.Errorf("immunity check: no target")
	}
	if h.immunityLookup != nil {
		return h.immunityLookup(ctx, groupID, targetID)
	}
	if h.settings == nil {
		return false, "", fmt.Errorf("immunity check: settings store unavailable")
	}
	// The one shared three-state decision (shared/groupsettings):
	// VIP/exempt/admin/creator/anonymous-admin from a real, fresh
	// snapshot of THIS group; degraded/mismatched/stale is unknown.
	res, err := h.settings.CheckImmunity(ctx, groupID, targetID)
	if err != nil || res.State == groupsettings.ImmunityUnknown {
		if err == nil {
			err = fmt.Errorf("immunity unknown")
		}
		return false, "", fmt.Errorf("immunity check: %w", err)
	}
	if res.State == groupsettings.ImmunityImmune {
		return true, res.Reason, nil
	}
	// Snapshot says not immune, but the snapshot's admin list is
	// event-driven and can miss a Telegram administrator (and the
	// creator before their record syncs). Telegram standing is the
	// supplement; its failure is unknown, never "not immune".
	info, err := h.getChatMemberInfo(ctx, groupID, targetID)
	if err != nil {
		return false, "", fmt.Errorf("immunity check: member lookup: %w", err)
	}
	switch info.Status {
	case "creator":
		return true, immunityCreator, nil
	case "administrator":
		return true, immunityAdmin, nil
	}
	return false, "", nil
}

// checkDryRun reads the destination group's CURRENT dry-run flag
// (fix-COURT.md category 6, LAW-ANTISPAM-DRYRUN-01): a manual punitive
// command, and each destination of a global/federation fan-out, must not
// execute in a dry-run group. A read error, a nil/degraded snapshot
// (defaults carry DryRunEnabled=false because the read failed) or a
// snapshot of another group is unknown — the caller fails closed, never
// treats it as dry-run off.
func (h *Handler) checkDryRun(ctx context.Context, groupID int64) (bool, error) {
	if h.dryRunLookup != nil {
		return h.dryRunLookup(ctx, groupID)
	}
	if h.settings == nil {
		return false, fmt.Errorf("dry-run check: settings store unavailable")
	}
	snap, err := h.settings.Get(ctx, groupID)
	if err != nil {
		return false, fmt.Errorf("dry-run check: %w", err)
	}
	if snap == nil || snap.Degraded || snap.GroupID != groupID {
		return false, fmt.Errorf("dry-run check: settings snapshot degraded or mismatched")
	}
	return snap.Settings.DryRunEnabled, nil
}

// gateDryRun is the dry-run half of the manual gate, shared by
// gatePunitiveTarget and the demote branch (demote skips the immunity
// gate but not dry-run). proceed=false means the refusal was audited
// with outcome dry_run (or refused_dry_run_unknown); the caller owes the
// admin immunityRefusalText with the returned kind/unknown.
func (h *Handler) gateDryRun(ctx context.Context, groupID, actorID, targetID int64, action, producer string) (proceed bool, kind string, unknown bool) {
	dryRun, err := h.checkDryRun(ctx, groupID)
	if err != nil {
		if h.log != nil {
			h.log.Warn("dry-run check failed — refusing punitive action (fail-closed)",
				logger.Error(err), logger.String("action", action),
				logger.Int64("group_id", groupID), logger.Int64("target_id", targetID))
		}
		h.auditRefusal(ctx, groupID, actorID, targetID, action, producer, immunityDryRunUnknown, true)
		return false, immunityDryRunUnknown, true
	}
	if dryRun {
		h.auditRefusal(ctx, groupID, actorID, targetID, action, producer, immunityDryRun, false)
		return false, immunityDryRun, false
	}
	return true, "", false
}

// immunityRefusalText is the clear, short refusal an admin sees when a
// punitive command hits an immune target or the immunity lookup fails.
// It names the two-step lawful route instead of just saying no. Plain
// fa/en strings rather than new locale keys: shared/locale and
// config/locale are outside this package's change scope, and the
// existing cmd.mod_target_protected_admin text ("only the owner may
// restrict admins") no longer states the court's rule.
func immunityRefusalText(lang locale.Lang, kind string, unknown bool) string {
	if kind == immunityDryRun {
		if lang == locale.En {
			return "No action was taken: this group is in dry-run mode, so the action was only recorded."
		}
		return "اقدامی انجام نشد: این گروه در حالت dry-run است و اقدام فقط ثبت شد."
	}
	if kind == immunityDryRunUnknown {
		if lang == locale.En {
			return "Could not verify this group's dry-run setting right now, so no action was taken. Please try again in a moment."
		}
		return "تنظیم dry-run این گروه الان قابل بررسی نیست، پس هیچ اقدامی انجام نشد. چند لحظه دیگر دوباره تلاش کنید."
	}
	if lang == locale.En {
		if unknown {
			return "Could not verify this user's immunity right now, so no action was taken. Please try again in a moment."
		}
		switch kind {
		case immunityCreator:
			return "This user is the group creator and can never be punished."
		case immunityAdmin:
			return "This user is a group admin and is immune to manual punishment. Demote them first (a separate, audited step), then retry."
		case immunityVIP:
			return "This user is a VIP member of this group and is immune to manual punishment. Remove their VIP status first (a separate, audited step), then retry."
		case immunityExempt:
			return "This user is exempt in this group and is immune to manual punishment. Remove their exemption first (a separate, audited step), then retry."
		default:
			return "This user is immune to manual punishment in this group. Remove their immunity first (a separate, audited step), then retry."
		}
	}
	if unknown {
		return "مصونیت این کاربر الان قابل بررسی نیست، پس هیچ اقدامی انجام نشد. چند لحظه دیگر دوباره تلاش کنید."
	}
	switch kind {
	case immunityCreator:
		return "این کاربر سازندهٔ گروه است و در هیچ حالتی قابل مجازات نیست."
	case immunityAdmin:
		return "این کاربر مدیر گروه است و در برابر اقدام دستی تنبیهی مصون است. اول او را عزل کنید (قدمی جدا و ثبت‌شده)، بعد دوباره تلاش کنید."
	case immunityVIP:
		return "این کاربر عضو ویژهٔ این گروه است و در برابر اقدام دستی تنبیهی مصون است. اول عضویت ویژه‌اش را بردارید (قدمی جدا و ثبت‌شده)، بعد دوباره تلاش کنید."
	case immunityExempt:
		return "این کاربر در این گروه معاف است و در برابر اقدام دستی تنبیهی مصون است. اول معافیتش را بردارید (قدمی جدا و ثبت‌شده)، بعد دوباره تلاش کنید."
	default:
		return "این کاربر در این گروه در برابر اقدام دستی تنبیهی مصون است. اول مصونیتش را بردارید (قدمی جدا و ثبت‌شده)، بعد دوباره تلاش کنید."
	}
}

// targetNotFoundText is the short reason a known admin gets when a
// command's target cannot be resolved (court category 7: a rejected
// command for a known admin carries a short reason — permission,
// target not found, invalid value).
func targetNotFoundText(lang locale.Lang) string {
	if lang == locale.En {
		return "Target not found. Reply to the user's message, or give their @username or numeric id."
	}
	return "هدف پیدا نشد. روی پیام کاربر ریپلای کنید یا یوزرنیم یا شناسهٔ عددی او را بدهید."
}

// writeAudit writes one audit row through the injected writer (tests)
// or pgstore. A nil pgstore is an error, never a silent success: audit
// failure on a punitive path must surface, not be swallowed.
func (h *Handler) writeAudit(ctx context.Context, entry pgstore.AuditEntry) error {
	if h.auditWrite != nil {
		return h.auditWrite(ctx, entry)
	}
	if h.pg == nil {
		return fmt.Errorf("audit: postgres store unavailable")
	}
	return h.pg.WriteAuditLog(ctx, entry)
}

// auditRequired writes one audit row for a settings/panel/command
// mutation and returns the failure instead of swallowing it
// (fix-COURT.md categories 3 and 7): a mutation whose audit write fails
// must not be reported as success. The failure is logged loudly here;
// the caller answers with auditFailureText (or a panel error toast)
// instead of its success reply. A nil pgstore is a failure, exactly as
// in writeAudit — production always wires Postgres, so an unwired store
// is a misconfiguration to surface, not a mode to silently accept.
func (h *Handler) auditRequired(ctx context.Context, entry pgstore.AuditEntry) error {
	if err := h.writeAudit(ctx, entry); err != nil {
		if h.log != nil {
			h.log.Error("audit write failed — success not reported",
				logger.Error(err), logger.String("action", entry.Action),
				logger.Int64("group_id", entry.GroupID), logger.Int64("actor_id", entry.ActorID))
		}
		return fmt.Errorf("audit write failed for %s: %w", entry.Action, err)
	}
	return nil
}

// auditFailureText is the honest answer when a change was applied but
// its audit record could not be written: it neither claims clean
// success nor pretends the change did not happen.
func auditFailureText(lang locale.Lang) string {
	if lang == locale.En {
		return "The change was applied, but recording it in the audit log failed. Please tell the bot owner so the record can be checked."
	}
	return "تغییر اعمال شد، اما ثبت آن در گزارش audit ناموفق بود. لطفاً به مالک ربات اطلاع دهید تا ثبت آن بررسی شود."
}

// auditRefusal records a refused punitive attempt (immune target or
// unknown immunity). The refusal itself stands even if this write
// fails — failing closed is the safe side — but the failure is logged
// loudly, never swallowed.
func (h *Handler) auditRefusal(ctx context.Context, groupID, actorID, targetID int64, action, producer, kind string, unknown bool) {
	outcome := "refused_immune"
	switch {
	case kind == immunityDryRun:
		outcome = "dry_run"
	case kind == immunityDryRunUnknown:
		outcome = "refused_dry_run_unknown"
	case unknown:
		outcome = "refused_immunity_unknown"
	}
	err := h.writeAudit(ctx, pgstore.AuditEntry{
		GroupID: groupID, TargetID: targetID, ActorID: actorID,
		Action: action,
		Reason: fmt.Sprintf("%s: %s (kind=%s)", producer, outcome, kind),
		Metadata: map[string]any{
			"producer": producer, "outcome": outcome, "immunity_kind": kind,
		},
	})
	if err != nil && h.log != nil {
		h.log.Error("audit write failed for refused punitive action",
			logger.Error(err), logger.String("action", action),
			logger.Int64("group_id", groupID), logger.Int64("target_id", targetID))
	}
}

// gatePunitiveTarget is the shared pre-action gate: it returns true
// when the action may proceed. Dry-run of the destination group is
// checked first (category 6: no real punitive action in a dry-run
// group, manual or fan-out), then target immunity. When it returns
// false the refusal has already been audited; the caller only owes the
// admin the message (immunityRefusalText with the returned
// kind/unknown).
func (h *Handler) gatePunitiveTarget(ctx context.Context, groupID, actorID, targetID int64, action, producer string) (proceed bool, kind string, unknown bool) {
	if proceed, kind, unknown := h.gateDryRun(ctx, groupID, actorID, targetID, action, producer); !proceed {
		return false, kind, unknown
	}
	immune, kind, err := h.checkTargetImmunity(ctx, groupID, targetID)
	if err != nil {
		if h.log != nil {
			h.log.Warn("immunity check failed — refusing punitive action (fail-closed)",
				logger.Error(err), logger.String("action", action),
				logger.Int64("group_id", groupID), logger.Int64("target_id", targetID))
		}
		h.auditRefusal(ctx, groupID, actorID, targetID, action, producer, "", true)
		return false, "", true
	}
	if immune {
		h.auditRefusal(ctx, groupID, actorID, targetID, action, producer, kind, false)
		return false, kind, false
	}
	return true, "", false
}

// publishChecked publishes one ActionRequest and returns the publish
// error, unlike publishBestEffort. Fan-out counting and every punitive
// path that reports a result must use this: a count built on attempts
// is a fake success.
func (h *Handler) publishChecked(ctx context.Context, req models.ActionRequest) error {
	if h.publishAction != nil {
		return h.publishAction(ctx, req.ActionSubject(), req)
	}
	if h.pub == nil {
		return fmt.Errorf("publish: publisher unavailable")
	}
	return h.pub.Publish(ctx, req.ActionSubject(), req)
}

// fanoutResult is the honest outcome of a fan-out: how many destination
// groups accepted the action, how many refused it because the target
// is immune there (or immunity was unknown), and how many failed to
// publish. Replies report these three numbers, never the attempt count.
type fanoutResult struct {
	Succeeded int
	Refused   int
	Failed    int
	Total     int
}

// fanOutChecked publishes one action per destination group. For a
// punitive action each destination group gets its OWN dry-run +
// immunity gate first — immunity/dry-run in the origin group says
// nothing about the destination, and fan-out never crosses a
// destination's immunity or dry-run; a dry-run destination is counted
// refused, never executed there.
// Every request carries ActorID, Producer and AuthorID (the punished
// user is the author the action is about; for ban/mute that is the
// target). Refusals are audited per destination group.
func (h *Handler) fanOutChecked(ctx context.Context, groupIDs []int64, action models.ActionType, targetID, actorID int64, duration int, reason, producer, decisionID string, punitive bool) fanoutResult {
	res := fanoutResult{Total: len(groupIDs)}
	for _, groupID := range groupIDs {
		if punitive {
			proceed, _, _ := h.gatePunitiveTarget(ctx, groupID, actorID, targetID, string(action), producer)
			if !proceed {
				res.Refused++
				continue
			}
		}
		req := models.ActionRequest{
			GroupID: groupID, UserID: targetID, Action: action,
			Reason: reason, Duration: duration, ActorID: actorID,
			Producer: producer, AuthorID: targetID, DecisionID: decisionID,
		}
		if err := h.publishChecked(ctx, req); err != nil {
			if h.log != nil {
				h.log.Warn("fan-out publish failed", logger.Error(err),
					logger.String("action", string(action)), logger.Int64("group_id", groupID))
			}
			res.Failed++
			continue
		}
		res.Succeeded++
	}
	return res
}

// fanoutSummaryText renders the succeeded/refused/failed counts an
// admin is owed after a fan-out, in the group's language.
func fanoutSummaryText(lang locale.Lang, res fanoutResult) string {
	if lang == locale.En {
		return fmt.Sprintf("Result: %d group(s) done, %d refused (target immune there, immunity unknown, or that group is in dry-run mode), %d failed, out of %d group(s).",
			res.Succeeded, res.Refused, res.Failed, res.Total)
	}
	return fmt.Sprintf("نتیجه: در %d گروه انجام شد، در %d گروه رد شد (هدف آن‌جا مصون است، مصونیتش نامعلوم بود، یا آن گروه در حالت dry-run است)، در %d گروه شکست خورد؛ از مجموع %d گروه.",
		res.Succeeded, res.Refused, res.Failed, res.Total)
}

// auditFanout writes the mother audit row for a fan-out with the real
// counts. Its error is returned, never swallowed: the caller must not
// report a clean success when the audit row did not land.
func (h *Handler) auditFanout(ctx context.Context, originGroupID, actorID, targetID int64, action, producer, reason string, res fanoutResult) error {
	return h.writeAudit(ctx, pgstore.AuditEntry{
		GroupID: originGroupID, TargetID: targetID, ActorID: actorID,
		Action: action,
		Reason: fmt.Sprintf("%s: succeeded=%d refused=%d failed=%d total=%d: %s",
			producer, res.Succeeded, res.Refused, res.Failed, res.Total, reason),
		Metadata: map[string]any{
			"producer": producer, "succeeded": res.Succeeded,
			"refused": res.Refused, "failed": res.Failed, "total": res.Total,
		},
	})
}

// isKnownAdmin reports whether userID is a recognized admin of the
// group (root super-admin, creator, anonymous admin, or a registered
// non-expired admin) — the audience owed a short rejection reason.
// A lookup error answers false: silence for a stranger is the safe
// side, a reason for a known admin is the court's rule.
func (h *Handler) isKnownAdmin(ctx context.Context, groupID, userID int64, isAnonymousAdmin bool) bool {
	if isAnonymousAdmin || h.isRootSuperAdmin(userID) {
		return true
	}
	if h.settings != nil {
		if ok, err := h.settings.IsAdmin(ctx, groupID, userID); err == nil && ok {
			return true
		}
	}
	return h.isGroupOwner(ctx, groupID, userID)
}

// auditOrLog writes an audit row for a non-punitive-but-recorded
// mutation (federation roster, join/leave, VIP/exempt already handled
// by their callers) and logs loudly on failure, returning the error so
// the caller can avoid a fake success reply.
func (h *Handler) auditOrLog(ctx context.Context, entry pgstore.AuditEntry) error {
	err := h.writeAudit(ctx, entry)
	if err != nil && h.log != nil {
		h.log.Error("audit write failed", logger.Error(err),
			logger.String("action", entry.Action), logger.Int64("group_id", entry.GroupID))
	}
	return err
}

// containsImmuneAuthorMessage is a small helper for purge: it removes
// messageID from ids when that message's author is immune, returning
// the filtered list and whether anything was held back. Only a message
// whose author is actually known can be held back; an unknown author
// is reported by the caller in audit metadata instead of guessed.
func filterOutMessage(ids []int64, messageID int64) ([]int64, bool) {
	out := ids[:0]
	removed := false
	for _, id := range ids {
		if id == messageID {
			removed = true
			continue
		}
		out = append(out, id)
	}
	return out, removed
}

// immunityListPresent reports whether targetID is currently on the
// named immunity list ("vip" or "exempt") in groupID — the honest
// basis for "was not on the list" replies when removing VIP/exempt
// standing. A lookup error is returned; callers must not claim a
// removal they cannot verify.
func (h *Handler) immunityListPresent(ctx context.Context, groupID, targetID int64, kind string) (bool, error) {
	if h.listPresent != nil {
		return h.listPresent(ctx, groupID, targetID, kind)
	}
	if h.settings == nil {
		return false, fmt.Errorf("immunity list check: settings store unavailable")
	}
	snap, err := h.settings.Get(ctx, groupID)
	if err != nil {
		return false, err
	}
	key := strconv.FormatInt(targetID, 10)
	switch kind {
	case immunityVIP:
		_, ok := snap.Settings.VIPs[key]
		return ok, nil
	case immunityExempt:
		_, ok := snap.Settings.Exemptions[key]
		return ok, nil
	}
	return false, fmt.Errorf("immunity list check: unknown kind %q", kind)
}

// notOnListText is the honest removal reply when the target was not
// on the VIP/exempt list to begin with.
func notOnListText(lang locale.Lang, kind string) string {
	if lang == locale.En {
		if kind == immunityVIP {
			return "This user was not a VIP member of this group; nothing was removed."
		}
		return "This user was not exempt in this group; nothing was removed."
	}
	if kind == immunityVIP {
		return "این کاربر عضو ویژهٔ این گروه نبود؛ چیزی برداشته نشد."
	}
	return "این کاربر در این گروه معاف نبود؛ چیزی برداشته نشد."
}

// jointolink.go implements /jointolink (پیوستن به لینک, 2026-08-31 explicit
// user request): root-admin-only (isRootSuperAdmin — the bot's actual
// owner/root tier, never a group's own admin), usable from any chat
// including a private DM with no group context at all — same "handled
// specially, bypasses the generic permission gate" precedent as
// /userbotlogin right next to it in handler.go's early dispatch switch (see
// commands.JoinToLink's own doc comment). Asks the userbot-pool fleet's
// always-on "default" account to join an arbitrary invite link given as the
// command's argument — unlike /installhelper (installhelper.go), the
// target group is NOT necessarily the chat the command was typed in.
//
// 2026-09-01 explicit user request ("وقتی این خطا رو میده باید ربات api
// درجا ببینه ایا این یوزربات داخل بنی ها هست یا نه و درجا ان بنش کنه و اگه
// نبود از ی یوزربات دیگه بگه وارد بشه"): a failed join is no longer just
// reported and dropped — see handleJoinToLinkCommand's own two self-heal
// steps below.
//
// 2026-09-03 explicit user request ("وقتی ربات میره جوین بشه یا هر کاری تو
// گروه میکنه اگه بن بود یا هر مشکلی داشت باید حلش کنه"): the single
// (slot, link) "try, then ban-check+unban+retry" self-heal step that used
// to live only inline in handleJoinToLinkCommand is now
// attemptJoinWithSelfHeal below — /joinallbots (joinallbots.go) reuses it
// per fleet account instead of its old bare join_invite call with no
// insight into *why* an account failed.
package cmdhandler

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/userbotagent"
)

// unbanRetrySettleDelay gives action-worker's async ActionUnban a moment to
// actually reach Telegram before jointolink's self-heal retries the join —
// racing it would very likely just reproduce the same banned-member error.
const unbanRetrySettleDelay = 2 * time.Second

// handleJoinToLinkCommand mirrors handleUserbotloginCommand's own shape
// exactly (userbotlogin.go): resolve this bot's own id from BotLabel first
// (silently no-op without it — no chat to reply into at all, same as that
// function), then gate on the root tier before doing anything else.
func (h *Handler) handleJoinToLinkCommand(ctx context.Context, event models.CommandEvent) {
	botID, hasBotID := resolveBotIDFromLabel(event.BotLabel)
	if !hasBotID {
		return
	}
	lang := locale.DefaultLang

	if !h.isRootSuperAdmin(event.UserID) {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_no_permission"))
		return
	}

	link := strings.TrimSpace(event.Args)
	if link == "" {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.jointolink_usage"))
		return
	}

	slot, err := h.resolveHelperSlot(ctx)
	if err != nil {
		h.log.Warn("jointolink: resolving helper account failed", logger.Error(err), logger.Int64("user_id", event.UserID))
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.jointolink_failed", err.Error()))
		return
	}

	// Self-heal, step 1 (attemptJoinWithSelfHeal below): try the join, and
	// if it fails and this link resolves to a group we already know about,
	// check whether this SAME account is banned there and, if so, lift the
	// ban and retry once before ever trying a different account.
	outcome := h.attemptJoinWithSelfHeal(ctx, slot, link)
	switch outcome.Kind {
	case joinOutcomeSucceeded:
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.jointolink_done", outcome.Result.Title))
		return
	case joinOutcomeSucceededAfterUnban:
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.jointolink_done_after_unban", outcome.Result.Title))
		return
	}
	h.log.Warn("jointolink: userbot join failed — attempting self-heal step 2 (fallback account)",
		logger.Error(outcome.Err), logger.Int64("user_id", event.UserID), logger.String("slot", slot))

	// Self-heal, step 2 (explicit user request: "اگه نبود از ی یوزربات
	// دیگه بگه وارد بشه" — if it wasn't [a ban], have a different userbot
	// join instead): try every other known account against the same link,
	// in order, until one succeeds or all are exhausted. Best-effort per
	// account — one candidate failing must not stop the rest from being
	// tried.
	slots, slotsErr := h.pg.ListAllUserbotSlots(ctx)
	if slotsErr != nil {
		h.log.Warn("jointolink: listing fallback accounts failed", logger.Error(slotsErr))
	}
	for _, candidate := range slots {
		if candidate == slot {
			continue // already tried above
		}
		result, err := h.attemptUserbotJoin(ctx, candidate, link)
		if err != nil {
			h.log.Warn("jointolink: fallback account also failed to join", logger.Error(err), logger.String("slot", candidate))
			continue
		}
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.jointolink_done_fallback", result.Title))
		return
	}

	// Nothing worked — report the ORIGINAL failure (the one the admin can
	// actually act on, e.g. an expired invite link), not whichever fallback
	// attempt happened to run last.
	h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.jointolink_failed", outcome.Err.Error()))
}

// attemptUserbotJoin is the single join_invite call+parse, factored out of
// handleJoinToLinkCommand so both the first attempt and every self-heal
// retry (same account after an unban, or a different account entirely)
// share it instead of duplicating the response-parsing dance.
func (h *Handler) attemptUserbotJoin(ctx context.Context, slot, link string) (joinInviteResult, error) {
	respPayload, err := userbotagent.Call(ctx, h.js, slot, "join_invite", map[string]string{"invite": link}, userbotJoinTimeout)
	if err != nil {
		return joinInviteResult{}, err
	}
	var joined joinInviteResult
	if jsonErr := json.Unmarshal(respPayload, &joined); jsonErr != nil {
		// The join itself already succeeded (userbotagent.Call only
		// returns a non-nil error for an actual op failure) — a response
		// we can't parse is a shape-drift bug, not a reason to treat this
		// as a failed join.
		h.log.Warn("jointolink: parsing join_invite response failed — join itself succeeded", logger.Error(jsonErr), logger.String("slot", slot))
	}
	return joined, nil
}

// tryUnbanAndRejoin checks whether slot's own account is currently banned
// ("kicked", Telegram's status name for it) in groupID and, if so, publishes
// the same async models.ActionUnban /unban itself uses, waits briefly for it
// to land, then retries the join once. ok is false for every case where this
// step didn't get the account in — not banned there, the session/user id
// couldn't be resolved, the unban didn't help — and the caller falls back to
// trying a different account.
func (h *Handler) tryUnbanAndRejoin(ctx context.Context, groupID int64, slot, link string) (result joinInviteResult, ok bool) {
	session, found, err := h.pg.GetUserbotSession(ctx, slot)
	if err != nil || !found || session.UserID == 0 {
		return joinInviteResult{}, false // no known Telegram user id for this slot — can't check its ban status
	}

	member, err := h.getChatMemberInfo(ctx, groupID, session.UserID)
	if err != nil || member.Status != "kicked" {
		return joinInviteResult{}, false // not banned there (or the lookup itself failed) — a ban isn't what's wrong here
	}

	h.log.Info("jointolink: userbot is banned in this link's own group — lifting it and retrying",
		logger.Int64("group_id", groupID), logger.Int64("user_id", session.UserID), logger.String("slot", slot))
	unbanReq := models.ActionRequest{GroupID: groupID, UserID: session.UserID, Action: models.ActionUnban}
	h.publishBestEffort(ctx, unbanReq.ActionSubject(), unbanReq)

	select {
	case <-time.After(unbanRetrySettleDelay):
	case <-ctx.Done():
		return joinInviteResult{}, false
	}

	result, err = h.attemptUserbotJoin(ctx, slot, link)
	if err != nil {
		return joinInviteResult{}, false
	}
	return result, true
}

// joinOutcomeKind classifies how attemptJoinWithSelfHeal resolved one
// (slot, link) attempt. /jointolink and /joinallbots each render this
// differently (jointolink picks which of its 3 existing reply variants to
// use; joinallbots folds it into a succeeded/failed tally plus, for a
// failure, ReasonKey) — this type is the one thing both share.
//
// Deliberately has no "already a member" case: confirmed by reading
// services/userbot-pool/userbotpool/client.go's Client.JoinOrResolve
// (used by both service.go's startup joinAndRegister and agent.go's own
// "join_invite" op, the only two producers of the error this package ever
// sees) — USER_ALREADY_PARTICIPANT is already caught there and turned into
// a successful ResolveInvite instead of ever surfacing as an error, so an
// account that's already in the group joins again through the exact same
// path a brand-new member uses and is indistinguishable from
// joinOutcomeSucceeded by the time it reaches this package. There is
// nothing left here to detect or report separately.
type joinOutcomeKind int

const (
	joinOutcomeSucceeded joinOutcomeKind = iota
	joinOutcomeSucceededAfterUnban
	joinOutcomeFailed
)

// joinAttemptOutcome is attemptJoinWithSelfHeal's full result.
type joinAttemptOutcome struct {
	// Result is the joined group's identity — only meaningful when Kind
	// is joinOutcomeSucceeded or joinOutcomeSucceededAfterUnban.
	Result joinInviteResult
	Kind   joinOutcomeKind
	// Err is the real underlying join error, always non-nil when Kind is
	// joinOutcomeFailed — kept for logging (and for /jointolink's own
	// existing cmd.jointolink_failed reply, which has always shown this
	// raw text and keeps doing so unchanged).
	Err error
	// ReasonKey is a short locale key classifying Err for a human-facing
	// reply (see joinFailureReasonKey) — set only when Kind is
	// joinOutcomeFailed.
	ReasonKey string
}

// joinAttemptDeps groups the three pieces of I/O attemptJoinWithSelfHeal
// needs beyond a slot+link pair, purely so this function's own decision
// tree (try → check for a known ban → retry → give up) can be unit-tested
// against fake outcomes without a real Postgres/NATS connection — this
// package has no existing convention for mocking *pgstore.Store or
// shared/userbotagent (both talk to real infrastructure directly), so the
// tree itself is pulled out into something that takes plain functions
// instead.
type joinAttemptDeps struct {
	join            func(ctx context.Context, slot, link string) (joinInviteResult, error)
	lookupLinkGroup func(ctx context.Context, link string) (groupID int64, found bool, err error)
	unbanAndRejoin  func(ctx context.Context, groupID int64, slot, link string) (joinInviteResult, bool)
}

// realJoinAttemptDeps wires joinAttemptDeps to this Handler's real
// dependencies — the only implementation production code ever uses;
// attemptJoinWithSelfHealDeps's own doc comment explains why tests use a
// different one instead.
func (h *Handler) realJoinAttemptDeps() joinAttemptDeps {
	return joinAttemptDeps{
		join: h.attemptUserbotJoin,
		lookupLinkGroup: func(ctx context.Context, link string) (int64, bool, error) {
			entry, found, err := h.pg.GetInviteLinkByLink(ctx, link)
			return entry.GroupID, found, err
		},
		unbanAndRejoin: h.tryUnbanAndRejoin,
	}
}

// attemptJoinWithSelfHeal tries slot joining link once and, on failure,
// runs the ban-check-and-unban-and-retry self-heal handleJoinToLinkCommand
// always ran inline before this was extracted — for exactly ONE
// (slot, link) pair. It does NOT try any other account: /jointolink's own
// "try every other known slot" fallback loop, and /joinallbots' own "one
// call per fleet account" fan-out, both stay in their own callers,
// unchanged in shape, just built on this shared single-pair primitive now
// instead of two independent copies of it (jointolink had this logic
// inline; joinallbots had no self-heal at all).
func (h *Handler) attemptJoinWithSelfHeal(ctx context.Context, slot, link string) joinAttemptOutcome {
	return attemptJoinWithSelfHealDeps(ctx, slot, link, h.realJoinAttemptDeps(), h.log)
}

// attemptJoinWithSelfHealDeps is attemptJoinWithSelfHeal's actual decision
// tree, taking its I/O as deps so it can be exercised directly in tests —
// see joinAttemptDeps' own doc comment.
func attemptJoinWithSelfHealDeps(ctx context.Context, slot, link string, deps joinAttemptDeps, log *logger.Logger) joinAttemptOutcome {
	result, err := deps.join(ctx, slot, link)
	if err == nil {
		return joinAttemptOutcome{Result: result, Kind: joinOutcomeSucceeded}
	}

	// Only a link we created/observed ourselves (shared/pgstore/
	// invitelinks.go) has a known group_id to check a ban status against —
	// an external link we never touched skips straight to returning the
	// classified failure below.
	if groupID, found, lookupErr := deps.lookupLinkGroup(ctx, link); lookupErr != nil {
		if log != nil {
			log.Warn("jointolink: resolving this link's own group failed — skipping ban self-heal", logger.Error(lookupErr), logger.String("slot", slot))
		}
	} else if found {
		if healed, ok := deps.unbanAndRejoin(ctx, groupID, slot, link); ok {
			return joinAttemptOutcome{Result: healed, Kind: joinOutcomeSucceededAfterUnban}
		}
	}

	return joinAttemptOutcome{Kind: joinOutcomeFailed, Err: err, ReasonKey: joinFailureReasonKey(err)}
}

// joinFailureReasonKey classifies a failed join attempt's underlying error
// into one of a small number of locale keys a human-facing reply can
// render (today only /joinallbots' cmd.joinallbots_failed_line does;
// /jointolink's own cmd.jointolink_failed reply keeps showing err.Error()
// raw, unchanged from before this existed).
//
// Matches against gotd/td's own tgerr.Error.Error() shape
// ("rpc error code %d: %s (%d)"/"rpc error code %d: %s", where %s is
// Telegram's own error Type/Message, e.g. "USER_BANNED_IN_CHANNEL") —
// every layer between the raw MTProto client and here (service.go's
// joinAndRegister, agent.go's errResponse, userbotagent.Call's own
// fmt.Errorf) wraps with %w/%s and never drops the original text, so a
// plain substring match survives all of them. Kept to only the reasons
// these calls have actually been observed or documented to produce —
// not a speculative large taxonomy.
func joinFailureReasonKey(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "USER_BANNED_IN_CHANNEL"):
		// Reaching this classification at all means the ban self-heal
		// above either didn't apply (external link, no known group_id) or
		// ran and still didn't get the account back in — either way, from
		// the caller's perspective this account IS banned there and
		// nothing here fixed it.
		return "cmd.joinallbots_reason_banned"
	case strings.Contains(msg, "INVITE_HASH_EXPIRED"), strings.Contains(msg, "INVITE_HASH_INVALID"), strings.Contains(msg, "INVITE_HASH_EMPTY"):
		return "cmd.joinallbots_reason_link_expired"
	case strings.Contains(msg, "FLOOD_WAIT"):
		return "cmd.joinallbots_reason_rate_limited"
	default:
		return "cmd.joinallbots_reason_unknown"
	}
}

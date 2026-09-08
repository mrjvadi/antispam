// joinallbots.go implements /joinallbots (جوین همه یوزربات‌ها, 2026-09-01
// explicit user request: "یه دستور بذار وقتی من میزنم همه یوزربات ها بیان
// تو اون گروه" — a command so every userbot joins that group when I run
// it): a root-super-admin-only, fleet-wide counterpart to /installhelper
// (installhelper.go). Where /installhelper resolves ONE "helper"-typed
// account and brings just that one into the group, /joinallbots enumerates
// EVERY known userbot account regardless of type (ListAllUserbotSlots) and
// brings all of them into the group the command was typed in, sharing one
// freshly generated invite link across all of them.
//
// Gated on isRootSuperAdmin, checked inside this handler — the same
// "permNone, fleet-wide operation" shape /jointolink (jointolink.go) uses,
// not /installhelper's own groupsettings.PermManageAdmins tier: this joins
// every account this project manages into whatever group the caller
// names, so a group's own owner/admin (who already holds PermManageAdmins
// there) must not be able to trigger it — see commands.JoinAllBots' own
// doc comment for the full reasoning. Unlike /jointolink, though, the
// target group is always the chat the command was typed in
// (event.ChatID), not an arbitrary invite-link argument — matching
// /installhelper's own "acts on the group it was typed in" convention.
//
// 2026-09-03 explicit user request ("وقتی ربات میره جوین بشه یا هر کاری
// تو گروه میکنه اگه بن بود یا هر مشکلی داشت باید حلش کنه"): each account's
// join now goes through jointolink.go's attemptJoinWithSelfHeal instead of
// a bare join_invite call, so a fleet account that happens to be banned in
// this group gets auto-unbanned and retried before ever being counted as
// failed — and a genuine failure now carries a classified reason (see
// joinFailureReasonKey) instead of just a bare tally.
//
// Same day, separate real-incident fix ("/joinallbots holds up the whole
// system, exactly like /ping did" — the same class of bug action-worker's
// own relayPingToUserbot had, worker.go): the per-account loop below used
// to await each join one after another, each up to userbotJoinTimeout
// (plus, now, an added self-heal unban-retry delay) — blocking
// command-handler's own processing goroutine for up to N times that long.
// It now fans every account's attempt out into its own goroutine and
// waits for all of them, bounding the whole command's wall-clock time to
// roughly the SLOWEST single account's attempt instead of their sum. This
// command genuinely needs every account's real result to build its
// summary (unlike /ping's relay, which is truly fire-and-forget), so it
// still can't return before the slowest one finishes — just no longer
// pays for every account's timeout back to back.
package cmdhandler

import (
	"context"
	"strings"
	"sync"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func (h *Handler) handleJoinAllBotsCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)

	if !h.isRootSuperAdmin(event.UserID) {
		h.replyJoinAllBots(ctx, event, lang, "cmd.panel_no_permission")
		return
	}

	// createInviteLink (telegram.go) is the same direct, synchronous
	// Bot-API call /installhelper already uses — the link's URL must be in
	// hand before any of the join attempts below can even begin.
	link, err := h.createInviteLink(ctx, event.ChatID, "join-all-bots", 0, 0, false)
	if err != nil {
		h.log.Warn("joinallbots: creating invite link failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
		h.replyJoinAllBots(ctx, event, lang, "cmd.joinallbots_link_failed")
		return
	}
	// 2026-09-03 real-incident fix ("یوزربات‌ها رو دستی بن کردم، /joinallbots
	// بازم خطا می‌ده"): attemptJoinWithSelfHeal's ban-check-and-unban step
	// (jointolink.go) only fires when the link resolves to a known group via
	// pgstore.GetInviteLinkByLink — a link this command just generated and
	// never recorded anywhere could never resolve, so the self-heal was
	// structurally unreachable for every /joinallbots run, always, ban or
	// no ban. Recording it here (same call /newlink already makes for its
	// own links, invitelinks.go) is what makes the self-heal usable at all
	// for this command.
	if err := h.pg.RecordCreatedInviteLink(ctx, link, event.ChatID, event.UserID, "join-all-bots", nil, nil, false); err != nil {
		h.log.Warn("joinallbots: recording invite link failed — self-heal ban check will be skipped for this run",
			logger.Error(err), logger.Int64("group_id", event.ChatID))
	}

	slots, err := h.pg.ListAllUserbotSlots(ctx)
	if err != nil {
		h.log.Warn("joinallbots: listing known accounts failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
		h.replyJoinAllBots(ctx, event, lang, "cmd.joinallbots_link_failed")
		return
	}
	if len(slots) == 0 {
		h.replyJoinAllBots(ctx, event, lang, "cmd.joinallbots_none")
		return
	}

	// 2026-09-03 real-incident fix ("/joinallbots هیچ جوابی نمیده"): even
	// parallelized, this command's total wall-clock is bounded by the
	// SLOWEST single account's attempt (up to userbotJoinTimeout, plus a
	// self-heal unban-retry's own settle delay and second attempt) — which
	// can reach or exceed NATS's own CMD_ACK_WAIT (30s default, config.go).
	// Running the fan-out synchronously here risked JetStream deciding this
	// consumer died and redelivering the same command message mid-flight
	// before handler.go's own `_ = msg.Ack()` ever ran — the exact "zero
	// reply, then a fresh 27s+ queue backlog for everything behind it"
	// symptom reported live. Same fix shape as action-worker's own
	// relayPingToUserbot: return immediately (handler.go acks right after),
	// finish the actual join fan-out and reply in a detached goroutine.
	go h.finishJoinAllBots(ctx, event, lang, link, slots)
}

// finishJoinAllBots is handleJoinAllBotsCommand's own continuation, split
// out so the command handler itself can return (and get acked) immediately
// — see that function's own doc comment for why.
func (h *Handler) finishJoinAllBots(ctx context.Context, event models.CommandEvent, lang locale.Lang, link string, slots []string) {
	// One shared invite link, one self-healing join attempt
	// (attemptJoinWithSelfHeal, jointolink.go) per known account — fanned
	// out concurrently, one goroutine per slot, each writing only to its
	// own index of a pre-sized slice. No shared mutable state between
	// goroutines and so no mutex needed: index i is written exactly once,
	// only by the i'th goroutine, and only read back after wg.Wait()
	// returns.
	//
	// An account already present in this group needs no special casing
	// here — attemptJoinWithSelfHeal's own joinOutcomeKind doc comment
	// explains why USER_ALREADY_PARTICIPANT never reaches this package as
	// anything other than a plain success.
	outcomes := make([]joinAttemptOutcome, len(slots))
	var wg sync.WaitGroup
	for i, slot := range slots {
		wg.Add(1)
		go func(i int, slot string) {
			defer wg.Done()
			outcomes[i] = h.attemptJoinWithSelfHeal(ctx, slot, link)
		}(i, slot)
	}
	wg.Wait()

	var succeeded, failed int
	var failLines []string
	for i, outcome := range outcomes {
		if outcome.Kind != joinOutcomeFailed {
			succeeded++
			continue
		}
		failed++
		h.log.Warn("joinallbots: account join failed", logger.Error(outcome.Err), logger.String("slot", slots[i]), logger.Int64("group_id", event.ChatID))
		failLines = append(failLines, locale.T(lang, "cmd.joinallbots_failed_line", slots[i], locale.T(lang, outcome.ReasonKey)))
	}

	resultText := locale.T(lang, "cmd.joinallbots_result", succeeded, failed, len(slots))
	if len(failLines) > 0 {
		resultText += "\n\n" + locale.T(lang, "cmd.joinallbots_failed_detail", strings.Join(failLines, "\n"))
	}

	reply := models.ActionRequest{
		GroupID: event.ChatID, Action: models.ActionSendMessage,
		Reason: resultText,
	}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)
	h.cleanupCommandMessage(ctx, event)
}

// replyJoinAllBots mirrors installhelper.go's own replyInstallHelper
// exactly: a plain-text reply into the group the command was typed in (no
// BotID pin — action-worker picks any candidate bot present there, same
// as every other moderation reply this package publishes), followed by
// cleaning up the command invocation itself.
func (h *Handler) replyJoinAllBots(ctx context.Context, event models.CommandEvent, lang locale.Lang, key string) {
	reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, key)}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)
	h.cleanupCommandMessage(ctx, event)
}

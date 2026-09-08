// simulate is a one-shot, standalone end-to-end test harness (2026-09-04,
// explicit user request: "یکی از ربات‌های یوزربات رو برای دستورات بذار و
// یکی رو برای شبیه‌سازی کاربر عادی بذار و تمام قابلیت‌های سیستم رو بیا
// داخل یه فایل شبیه‌سازی کن" — put one userbot account on commands, one
// simulating an ordinary user, and bring every system capability into one
// simulation file). Built into the same image as /worker and /agentctl
// (Dockerfile), run via:
//
//	docker exec <userbot-pool container> /simulate <group_id> <commander_slot> <actor_slot> [forced_join_channel]
//
// It reuses the EXACT same shared/pgstore, shared/groupsettings,
// shared/redisstore clients every real service uses (via
// shared/bootstrap.Infra) — no hand-rolled mongosh/psql/curl driving state
// blind, no drift from what the real bot code path actually reads. The
// only genuinely new capability this needed and didn't have is
// services/userbot-pool's own "leave_chat" op (agent.go/client.go,
// LeaveChannel) — added alongside this file, per the same explicit
// instruction ("اگه سرویس یوزربات چیزی رو پشتیبانی نمیکنه خودت براش
// بنویس").
//
// Two accounts, two roles, never swapped mid-run:
//   - commander: stays a real Telegram admin and a fleet account (bots.mode
//     stays 'userbot') for the ENTIRE run — issues moderation commands,
//     reads/deletes test messages, and is the harmless read-only witness
//     to everything the actor does.
//   - actor: temporarily demoted to a plain member AND stripped of its
//     Rule-Engine immunity (bots.mode flipped away from 'userbot') for the
//     lock/flood battery, so message-analyzer treats it exactly like an
//     ordinary group member would be treated — then fully restored before
//     the fleet-immunity battery, where it goes back to being the intended
//     TARGET of commander's ban/mute/kick/warn commands (which must all be
//     refused, per plan 090's fleet-account guard).
//
// Every phase follows the same shape: record prior state -> change it ->
// act -> verify against the real Postgres/Mongo tables the bot itself
// reads -> clean up the test artifact immediately -> restore the prior
// state. A panic or early return still leaves best-effort restore attempts
// logged, never a silent bailout with the group left mid-test.
package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/mrjvadi/antispamV2/shared/bootstrap"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

func main() {
	if len(os.Args) < 4 {
		fmt.Fprintln(os.Stderr, "usage: simulate <group_id> <commander_slot> <actor_slot> [forced_join_channel]")
		fmt.Fprintln(os.Stderr, "  commander: stays admin+immune the whole run — issues commands, reads/deletes")
		fmt.Fprintln(os.Stderr, "  actor: temporarily demoted+de-immunized to simulate an ordinary member")
		fmt.Fprintln(os.Stderr, "  forced_join_channel (optional): a @username or invite link the harness can point")
		fmt.Fprintln(os.Stderr, "    forced-join at — omit to skip that one battery (needs a real, joinable channel)")
		os.Exit(2)
	}
	groupID, err := strconv.ParseInt(os.Args[1], 10, 64)
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid group_id:", err)
		os.Exit(2)
	}
	commanderSlot := os.Args[2]
	actorSlot := os.Args[3]
	forcedJoinChannel := ""
	if len(os.Args) > 4 {
		forcedJoinChannel = os.Args[4]
	}

	bootstrap.Run("simulate", func(ctx context.Context, inf bootstrap.Infra) error {
		apiBase := sharedcfg.Env("TELEGRAM_API_BASE", "https://api.telegram.org")
		token := sharedcfg.Env("BOT_TOKEN_BOT1", sharedcfg.Env("BOT_TOKEN", ""))
		if token == "" {
			return fmt.Errorf("BOT_TOKEN_BOT1 (or BOT_TOKEN) is not configured")
		}

		h := &harness{
			inf:               inf,
			apiBase:           apiBase,
			token:             token,
			groupID:           groupID,
			commanderSlot:     commanderSlot,
			actorSlot:         actorSlot,
			forcedJoinChannel: forcedJoinChannel,
			results:           []caseResult{},
		}
		return h.run(ctx)
	})
}

// harness carries everything every phase needs — one struct instead of a
// long parameter list threaded through a dozen functions.
type harness struct {
	inf     bootstrap.Infra
	apiBase string
	token   string

	groupID           int64
	commanderSlot     string
	actorSlot         string
	forcedJoinChannel string

	commanderID int64
	actorID     int64

	// actorPriorRights/actorPriorMode/actorPriorTitle are recorded once at
	// the very start of the run and restored at the very end — the single
	// source of truth restoreActorAdminRights checks itself against, so
	// that restore step is never guessing what "back to normal" means.
	actorPriorRights memberRights
	actorPriorMode   string
	actorPriorTitle  string

	// actorDemotedStatus is the .Status getChatMember actually reports
	// right after demoteChatMember — not necessarily "member" (Telegram's
	// own demotion semantics decide that), and never assumed to equal
	// actorPriorRights.Status, which is what the run started at (usually
	// "administrator") — used by immunity.go to verify the actor's
	// membership stayed untouched DURING phase 4, when it is deliberately
	// still demoted.
	actorDemotedStatus string

	results []caseResult
}

// caseResult is one row of the final report — deliberately plain data, no
// behavior, so printReport (report.go) can render it without reaching back
// into any live state.
type caseResult struct {
	Name    string
	Verdict string // "PASS" | "FAIL" | "SKIP"
	Detail  string
}

func (h *harness) record(name, verdict, detail string) {
	h.results = append(h.results, caseResult{Name: name, Verdict: verdict, Detail: detail})
	h.inf.Log.Info("simulate: case finished", logger.String("case", name), logger.String("verdict", verdict), logger.String("detail", detail))
}

func (h *harness) run(ctx context.Context) error {
	if err := h.resolveAccounts(ctx); err != nil {
		return fmt.Errorf("resolve accounts: %w", err)
	}
	h.inf.Log.Info("simulate: starting",
		logger.Int64("group_id", h.groupID),
		logger.Int64("commander_id", h.commanderID),
		logger.Int64("actor_id", h.actorID),
	)

	// ── Phase 1: strip the actor's admin rights + Rule-Engine immunity ──────
	if err := h.recordAndDemoteActor(ctx); err != nil {
		return fmt.Errorf("phase 1 (demote actor): %w", err)
	}
	// message-analyzer's userbotIDs cache only refreshes every
	// userbotRefreshInterval (60s, analyzer.go) — there is no RPC to force
	// it, and this container has no docker socket to restart that service
	// itself (deliberately isolated — only orchestrator gets that mount).
	// Waiting it out is the only honest option; a one-shot harness can
	// afford to.
	h.inf.Log.Info("simulate: waiting for message-analyzer's immunity cache to refresh (~65s)")
	sleepCtx(ctx, 65*time.Second)

	// ── Phase 2: lock + flood battery, actor as the non-immune sender ──────
	// The real "قفل"/"باز" commands (lockcycle.go) need the commander to
	// hold PermConfig, which neither fleet account has by default (see
	// permissions.go's own doc comment) — grant it just for this phase,
	// restore it exactly afterward regardless of how the battery itself
	// turns out. Wrapped in a before/after diff cleanup (actions.go's
	// cleanupSince) — found live that command echoes, the bot's own
	// delete-confirmation notices, and even a promotion-announcement side
	// effect of AddAdmin all accumulate here with no single case owning
	// their cleanup.
	//
	// Also raises FloodMaxMsgs for the duration (restored right before the
	// dedicated flood battery — see that restore's own doc comment) —
	// found live (2026-09-04): the actor sends 2 messages per lock case
	// roughly every
	// 9-12s, right at the edge of the DEFAULT flood window (FLOOD_WINDOW,
	// 10s) — and since IncrFlood is a fixed window that renews its own TTL
	// on every increment, a gap that's ever slightly under 10s means the
	// counter never truly resets for the rest of the battery. By the
	// 5th/6th lock case the cumulative count had climbed past the default
	// FLOOD_MAX_MSGS (10), and audit_log confirmed several of THIS
	// battery's own later test messages were deleted by rule_name=flood,
	// not by the lock actually under test — a real methodology bug, not a
	// product one.
	beforeLockPhase, snapErr := h.snapshotMessageIDs(ctx, h.commanderSlot, 30)
	if snapErr != nil {
		h.record("lock-phase-snapshot", "FAIL", snapErr.Error())
	}
	var restoreFloodCeiling func(*groupsettings.Settings)
	if _, err := h.inf.Settings.UpdateSettings(ctx, h.groupID, func(s *groupsettings.Settings) {
		priorMax := s.FloodMaxMsgs
		ceiling := 500
		s.FloodMaxMsgs = &ceiling
		restoreFloodCeiling = func(s *groupsettings.Settings) { s.FloodMaxMsgs = priorMax }
	}); err != nil {
		h.record("lock-phase-flood-ceiling", "FAIL", err.Error())
	}
	priorCommanderAdmin, grantErr := h.grantCommanderManageLocks(ctx)
	if grantErr != nil {
		h.record("grant-commander-manage-locks", "FAIL", grantErr.Error())
	} else {
		h.runLockBattery(ctx)
		if err := h.restoreCommanderPermissions(ctx, priorCommanderAdmin); err != nil {
			h.record("restore-commander-permissions", "FAIL", err.Error())
		} else {
			h.record("restore-commander-permissions", "PASS", "commander's original admin entry restored exactly")
		}
	}
	if beforeLockPhase != nil {
		if err := h.cleanupSince(ctx, h.commanderSlot, beforeLockPhase, 60); err != nil {
			h.record("lock-phase-cleanup", "FAIL", err.Error())
		}
	}

	// A real-moderation battery (commander issuing genuine بن/اخراج/سکوت/
	// اخطار against the actor while demoted, to verify EXECUTION rather
	// than immunity.go's refusal-only coverage) was attempted here and
	// removed (2026-09-04): shared/pgstore.IsFleetAccount's own doc
	// comment is explicit — it reports true for "any row in `bots`,
	// regardless of mode", by design (a moderation command must never be
	// able to reach a fleet identity no matter how it got there). Flipping
	// the actor's bots.mode away from 'userbot' (this phase's own
	// recordAndDemoteActor) only lifts message-analyzer's Rule-Engine
	// immunity — it can never make harmfulModerationActions' fleet check
	// (ban/kick/mute/warn) see the actor as an ordinary target, confirmed
	// both by reading the code and by every real ban/kick/mute/warn
	// attempt live-testing this: all refused with reason=protected_fleet
	// regardless of mode. Testing genuine EXECUTION against an ordinary
	// member needs a third, non-fleet test account this harness doesn't
	// have — not a timing or permission bug to chase further here.

	if restoreFloodCeiling != nil {
		if _, err := h.inf.Settings.UpdateSettings(ctx, h.groupID, restoreFloodCeiling); err != nil {
			h.record("lock-phase-flood-ceiling-restore", "FAIL", err.Error())
		}
	}
	h.runFloodBattery(ctx)

	// ── Phase 3: restore ONLY the actor's fleet immunity before the
	// fleet-immunity battery — it must stay demoted (non-admin) for that
	// battery to isolate the fleet-specific guard at all: with the actor
	// already re-promoted to admin, handler.go's generic "don't let one
	// admin moderate another" guard intercepts every ban/kick/mute/warn
	// before the fleet-specific check ever runs, and the run would report
	// a correct refusal for the wrong reason (found live, 2026-09-04) ──────
	if err := h.restoreActorFleetMode(ctx); err != nil {
		// Not fatal to the rest of the report, but definitely the single
		// most important line in it if it happens.
		h.record("restore-actor-fleet-mode", "FAIL", err.Error())
	} else {
		h.record("restore-actor-fleet-mode", "PASS", "bots.mode matches the recorded pre-run state, actor still demoted")
	}

	// message-analyzer's cache needs the same ~65s to see the actor as
	// immune again before phase 4 can trust a "correctly refused" result.
	h.inf.Log.Info("simulate: waiting for message-analyzer's immunity cache to pick the restored actor back up (~65s)")
	sleepCtx(ctx, 65*time.Second)

	// ── Phase 4: fleet-immunity battery — actor is fleet-immune again but
	// still a demoted plain member, the only state that actually isolates
	// the fleet-specific guard from the generic admin-protection guard ────
	h.runFleetImmunityBattery(ctx)

	// ── Phase 5: restore the actor's admin rights — the very last state
	// change this run makes, so a crash anywhere above still leaves a
	// clear, single "restore-actor-admin-rights" line as the last thing
	// worth checking by hand ──────────────────────────────────────────────
	if err := h.restoreActorAdminRights(ctx); err != nil {
		h.record("restore-actor-admin-rights", "FAIL", err.Error())
	} else {
		h.record("restore-actor-admin-rights", "PASS", "rights/title match the recorded pre-run state")
	}

	// ── Phase 6: forced-join, only if a real channel was given ─────────────
	if h.forcedJoinChannel != "" {
		h.runForcedJoinBattery(ctx)
	} else {
		h.record("forced-join", "SKIP", "no forced_join_channel argument given — needs a real, joinable channel to point at")
	}

	h.printReport()
	return nil
}

// sleepCtx sleeps d or returns early if ctx is cancelled — never a bare
// time.Sleep on a context-carrying function, matching this codebase's own
// convention everywhere else a wait is context-bound.
func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}

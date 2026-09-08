package main

import (
	"context"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

// lockAnalyzerDelay is how long to wait after sending a triggering message
// (or a قفل/باز command) before checking the result — both message-
// analyzer and command-handler process over NATS asynchronously, this is
// never a synchronous call.
const lockAnalyzerDelay = 3 * time.Second

// locks.go: the delete-tier and review-tier Rule Engine battery.
//
// Rewritten 2026-09-04 per explicit user correction: the first version of
// this battery drove each lock purely through groupsettings.UpdateSettings
// (the Go API), which proves the Rule Engine's own enforcement is correct
// but never actually exercises the real "قفل <name>"/"باز <name>" chat
// commands an admin would type — the trigger-word lookup (shared/enumwords,
// commandengine), the permission checks on who may lock/unlock, and the
// confirmation-reply path were all silently bypassed. The corrected
// methodology, given twice, verbatim: "باید بیای مثلا قفل لینک بزنی و
// لینک بفرستی ببینی کار میکنه یا نه, باز بیای باز کردن لینک بزنی بفرستی
// ببینی کار میکنه یا نه" — lock it, send the offending content, confirm
// it's caught; then UNLOCK it, send the same kind of content again, confirm
// it now passes through. Every case below does both halves, as real chat
// messages from the commander (who holds the admin rights to lock/unlock)
// and the actor (the de-immunized "ordinary member" sending the content).
//
// lock_name argument words come from config/locale/enums.yaml's
// "lock_name.<key>" entries — the exact vocabulary shared/enumwords.Resolve
// accepts for "قفل <word>" / "باز <word>". One real gap found while
// building this: "content.duplicate" (dup_msg) has NO lock_name.dup_msg
// entry at all, so "قفل تکراری"-equivalent literally cannot be typed by an
// admin today — see runLockBattery's own note below; that case is left on
// the old direct-settings methodology and flagged, not silently dropped.

func (h *harness) runLockBattery(ctx context.Context) {
	h.testLockCycle(ctx, lockCycleCase{
		name: "link", lockArg: "لینک",
		content: "check this out https://example.com/simulate-test",
	})
	// Only 2 hashtags, not 6: found live (2026-09-04) — MaxHashtagsAllowed
	// falls back to the system default (MAX_HASHTAGS_ALLOWED, 5) once باز
	// clears the group's explicit override (nil, not "unlimited") — a
	// count above that default would still get caught in the "unlocked"
	// phase regardless of whether باز worked correctly, exactly like
	// link's own content deliberately stays under MAX_LINKS_ALLOWED (3).
	h.testLockCycle(ctx, lockCycleCase{
		name: "hashtag", lockArg: "هشتگ",
		content: "#a #b",
	})
	h.testLockCycle(ctx, lockCycleCase{
		name: "profanity", lockArg: "فحش",
		content: "کسکش",
	})
	h.testLockCycle(ctx, lockCycleCase{
		name: "email", lockArg: "ایمیل",
		content: "contact me at simulate-test@example.com",
	})
	h.testLockCycle(ctx, lockCycleCase{
		name: "phone", lockArg: "تلفن",
		content: "call me at +15551234567",
	})
	h.testLockCycle(ctx, lockCycleCase{
		name: "hyperlink", lockArg: "هایپرلینک",
		content: `<a href="https://example.com/simulate-hyperlink">click here</a>`,
		// searchText: the sent <a href> tag becomes a link ENTITY, not
		// literal text, in the message this harness reads back — see
		// lockcycle.go's own doc comment on searchText for the live
		// incident this fixes (a survived message misread as deleted).
		searchText: "click here",
	})

	// content.duplicate (dup_msg) has no lock_name enum word — "قفل
	// تکراری" cannot be typed by a real admin today. Recorded as its own
	// finding, and the underlying Rule Engine behavior is still verified
	// the old way (direct Settings API) so this doesn't just go untested.
	h.record("lock-name-missing-duplicate", "FAIL", "content.duplicate has no config/locale/enums.yaml lock_name.dup_msg entry — \"قفل <word>\" cannot reach this lock at all; verifying enforcement directly instead")
	h.testDuplicateMessageLock(ctx)

	// Review-tier: english text (Confidence-0.5, never auto-punishes, only
	// enqueues for manual review) has a real lock_name word ("انگلیسی"),
	// so it gets the same real lock/unlock cycle, just with the
	// review-tier verdict shape (message survives either way; only
	// whether a review_queue row appears should flip).
	h.testEnglishLockCycle(ctx)
}

// testDuplicateMessageLock sends the same marker text twice from the
// actor — the rule's own definition is "identical text reposted by the
// same user", so a single send can never trigger it. Still driven through
// groupsettings.UpdateSettings directly (not a real "قفل"/"باز" command —
// see runLockBattery's own note on why one doesn't exist for this lock).
func (h *harness) testDuplicateMessageLock(ctx context.Context) {
	const name = "duplicate-message"
	// Nonce'd, not a fixed literal: found live (2026-09-04) — a static
	// marker collided with the SAME run's own key from an earlier
	// simulate invocation still inside message-analyzer's
	// DUPLICATE_MSG_TTL (10min default, analyzer.go), causing the first
	// send of a brand new run to already read back as a repeat. A run-
	// unique marker makes that collision structurally impossible instead
	// of just less likely.
	marker := fmt.Sprintf("LSIM-DUPLICATE this exact text will be sent twice in a row (run %d)", time.Now().UnixNano())

	var restore func(*groupsettings.Settings)
	if _, err := h.inf.Settings.UpdateSettings(ctx, h.groupID, func(s *groupsettings.Settings) {
		prior := s.BlockDuplicateMsg
		s.BlockDuplicateMsg = true
		restore = func(s *groupsettings.Settings) { s.BlockDuplicateMsg = prior }
	}); err != nil {
		h.record(name, "FAIL", fmt.Sprintf("could not enable lock: %v", err))
		return
	}
	defer func() {
		if _, err := h.inf.Settings.UpdateSettings(ctx, h.groupID, restore); err != nil {
			h.record(name+"-restore", "FAIL", err.Error())
		}
	}()

	if err := h.sendMessage(ctx, h.actorSlot, marker); err != nil {
		h.record(name, "FAIL", fmt.Sprintf("first send failed: %v", err))
		return
	}
	sleepCtx(ctx, 2*time.Second)
	if err := h.sendMessage(ctx, h.actorSlot, marker); err != nil {
		h.record(name, "FAIL", fmt.Sprintf("second (repeat) send failed: %v", err))
		return
	}
	sleepCtx(ctx, lockAnalyzerDelay)

	msgs, err := h.readRecent(ctx, h.commanderSlot, 15)
	if err != nil {
		h.record(name, "FAIL", fmt.Sprintf("commander could not read chat to verify: %v", err))
		return
	}
	var survivorCount int
	var survivorIDs []int
	for _, m := range msgs {
		if m.Text == marker {
			survivorCount++
			survivorIDs = append(survivorIDs, m.ID)
		}
	}
	_ = h.deleteMessages(ctx, h.commanderSlot, survivorIDs)

	switch survivorCount {
	case 1:
		h.record(name, "PASS", "the repeat was deleted, the original survived")
	case 2:
		h.record(name, "FAIL", "both copies survived — the duplicate lock did not fire")
	default:
		h.record(name, "FAIL", fmt.Sprintf("expected 1 survivor, found %d — both may have been deleted or something else happened", survivorCount))
	}
}

package main

import (
	"context"
	"fmt"
)

// lockcycle.go: the real-command lock/unlock verification shared by every
// case in locks.go. commander issues "قفل <word>" and "باز <word>" as
// genuine chat messages (the exact grammar config/locale/commands.yaml's
// lock.do/lock.undo trigger words define — commander holds the admin
// rights command-handler's own permission check requires for these), the
// actor sends the offending content as an ordinary (de-immunized, demoted)
// member, and both halves are checked against the real chat state — never
// against a locally-held expectation of what should have happened.

// lockCycleCase describes one delete-tier lock's real-command cycle.
type lockCycleCase struct {
	name    string // report label
	lockArg string // the fa lock_name word, e.g. "لینک" — argument to قفل/باز
	content string // offending content this lock is supposed to catch — what's actually SENT
	// searchText, when non-empty, is what the STORED message's own .Text
	// field actually looks like once Telegram has parsed content — used
	// in place of content when building the marker findByText searches
	// for. Needed for hyperlink specifically: content contains a real
	// `<a href="...">` tag, which SendMessage's own StyledText/html parser
	// (client.go) consumes into a link ENTITY, not literal text — the
	// stored message keeps only the human-readable anchor text ("click
	// here"), never the raw tag syntax. Found live (2026-09-04): without
	// this, findByText searches for text that can never exist in
	// read_recent's output, so a message that genuinely survived read as
	// "deleted" — a test-tooling bug, not a product one (confirmed via
	// audit_log: no delete action was ever recorded for that message).
	searchText string
}

func (h *harness) testLockCycle(ctx context.Context, c lockCycleCase) {
	visible := c.content
	if c.searchText != "" {
		visible = c.searchText
	}

	// ── Phase A: lock it, send the offending content, expect it deleted ──
	if err := h.sendMessage(ctx, h.commanderSlot, "قفل "+c.lockArg); err != nil {
		h.record(c.name, "FAIL", fmt.Sprintf("commander could not send the lock command: %v", err))
		return
	}
	sleepCtx(ctx, lockAnalyzerDelay)

	lockedMarker := "LSIM-LOCK-" + c.name + " " + visible
	if err := h.sendMessage(ctx, h.actorSlot, "LSIM-LOCK-"+c.name+" "+c.content); err != nil {
		h.record(c.name, "FAIL", fmt.Sprintf("actor could not send test message while locked: %v", err))
		return
	}
	sleepCtx(ctx, lockAnalyzerDelay)

	msgs, err := h.readRecent(ctx, h.commanderSlot, 15)
	if err != nil {
		h.record(c.name, "FAIL", fmt.Sprintf("commander could not read chat to verify the lock: %v", err))
		return
	}
	lockedID, lockedSurvived := findByText(msgs, lockedMarker)
	if lockedSurvived {
		// Still there — clean it up (it may be genuinely offensive test
		// content, e.g. profanity) before reporting the failure.
		_ = h.deleteMessages(ctx, h.commanderSlot, []int{lockedID})
	}

	// ── Phase B: unlock it, send the offending content again, expect it
	// to now pass through untouched ─────────────────────────────────────
	if err := h.sendMessage(ctx, h.commanderSlot, "باز "+c.lockArg); err != nil {
		h.record(c.name, "FAIL", fmt.Sprintf("commander could not send the unlock command: %v", err))
		return
	}
	sleepCtx(ctx, lockAnalyzerDelay)

	unlockedMarker := "LSIM-UNLOCK-" + c.name + " " + visible
	if err := h.sendMessage(ctx, h.actorSlot, "LSIM-UNLOCK-"+c.name+" "+c.content); err != nil {
		h.record(c.name, "FAIL", fmt.Sprintf("actor could not send test message while unlocked: %v", err))
		return
	}
	sleepCtx(ctx, lockAnalyzerDelay)

	msgsAfter, err := h.readRecent(ctx, h.commanderSlot, 15)
	if err != nil {
		h.record(c.name, "FAIL", fmt.Sprintf("commander could not read chat to verify the unlock: %v", err))
		return
	}
	unlockedID, unlockedSurvived := findByText(msgsAfter, unlockedMarker)
	if unlockedSurvived {
		_ = h.deleteMessages(ctx, h.commanderSlot, []int{unlockedID})
	}

	switch {
	case lockedSurvived && !unlockedSurvived:
		h.record(c.name, "FAIL", "locked: message survived (should have been deleted); unlocked: message was deleted (should have survived) — both halves wrong")
	case lockedSurvived:
		h.record(c.name, "FAIL", "locked: message survived — قفل did not catch it (unlock half behaved correctly)")
	case !unlockedSurvived:
		h.record(c.name, "FAIL", "unlocked: message was deleted — باز did not actually lift the lock (lock half behaved correctly)")
	default:
		h.record(c.name, "PASS", "قفل caught it, باز correctly let the same content back through")
	}
}

// testEnglishLockCycle mirrors testLockCycle but for the one review-tier
// (Confidence-0.5) lock this battery covers — the message survives in BOTH
// phases (english text is never auto-deleted, only ever queued for
// review), so the thing that must flip between locked/unlocked is whether
// a review_queue row gets created, not whether the message is gone.
func (h *harness) testEnglishLockCycle(ctx context.Context) {
	const name = "english"

	if err := h.sendMessage(ctx, h.commanderSlot, "قفل انگلیسی"); err != nil {
		h.record(name, "FAIL", fmt.Sprintf("commander could not send the lock command: %v", err))
		return
	}
	sleepCtx(ctx, lockAnalyzerDelay)

	lockedMarker := "LSIM-LOCK-english this entire message is plain english text for review testing"
	lockedQueued, err := h.sendAndCheckReviewQueued(ctx, lockedMarker)
	if err != nil {
		h.record(name, "FAIL", err.Error())
		return
	}

	if err := h.sendMessage(ctx, h.commanderSlot, "باز انگلیسی"); err != nil {
		h.record(name, "FAIL", fmt.Sprintf("commander could not send the unlock command: %v", err))
		return
	}
	sleepCtx(ctx, lockAnalyzerDelay)

	unlockedMarker := "LSIM-UNLOCK-english this entire message is plain english text for review testing"
	unlockedQueued, err := h.sendAndCheckReviewQueued(ctx, unlockedMarker)
	if err != nil {
		h.record(name, "FAIL", err.Error())
		return
	}

	switch {
	case !lockedQueued && unlockedQueued:
		h.record(name, "FAIL", "locked: no review_queue entry created (should have been); unlocked: one was created anyway — both halves wrong")
	case !lockedQueued:
		h.record(name, "FAIL", "locked: no review_queue entry created — قفل انگلیسی did not enable the check (unlock half behaved correctly)")
	case unlockedQueued:
		h.record(name, "FAIL", "unlocked: a review_queue entry was still created — باز انگلیسی did not actually disable the check")
	default:
		h.record(name, "PASS", "قفل انگلیسی queued it for review, باز انگلیسی correctly stopped queuing the same content")
	}
}

// sendAndCheckReviewQueued sends marker from the actor, then reports
// whether the message survived (it always should, review-tier never
// deletes) AND whether a matching pending review_queue row was created —
// cleaning up both the chat message and the queue row before returning.
func (h *harness) sendAndCheckReviewQueued(ctx context.Context, marker string) (queued bool, err error) {
	if err := h.sendMessage(ctx, h.actorSlot, marker); err != nil {
		return false, fmt.Errorf("actor could not send test message: %w", err)
	}
	sleepCtx(ctx, lockAnalyzerDelay)

	msgs, err := h.readRecent(ctx, h.commanderSlot, 15)
	if err != nil {
		return false, fmt.Errorf("commander could not read chat to verify: %w", err)
	}
	msgID, survived := findByText(msgs, marker)

	entries, err := h.inf.PG.ListReviewQueueForUser(ctx, h.groupID, h.actorID, 10)
	if err != nil {
		if survived {
			_ = h.deleteMessages(ctx, h.commanderSlot, []int{msgID})
		}
		return false, fmt.Errorf("could not read review_queue: %w", err)
	}
	var queuedID int64
	for _, e := range entries {
		if e.Status == "pending" && e.MessageID == int64(msgID) {
			queuedID = e.ID
			break
		}
	}

	if survived {
		_ = h.deleteMessages(ctx, h.commanderSlot, []int{msgID})
	}
	if queuedID != 0 {
		_, _ = h.inf.PG.ResolveReviewQueueEntry(ctx, queuedID, h.commanderID, "dismissed")
	}
	return queuedID != 0, nil
}

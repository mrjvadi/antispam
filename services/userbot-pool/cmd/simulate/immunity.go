package main

import (
	"context"
	"fmt"
	"strings"
)

// immunity.go: the fleet-account-protection battery. By this point the
// actor has had ONLY its bots.mode restored (restoreActorFleetMode) — it
// is fleet-immune again but deliberately still a demoted, non-admin plain
// member. That's load-bearing, not an oversight: found live (2026-09-04)
// that running this battery against an actor already re-promoted to admin
// makes handler.go's generic "don't let one admin moderate another" guard
// (isProtectedTarget) intercept every ban/kick/mute/warn before the
// fleet-specific check ever runs — the refusal is real and correct, but
// for the wrong reason, and never actually re-proves the fleet guard this
// session's warn.go fix depends on. A demoted-but-still-fleet target is
// the only state that isolates it: isProtectedTarget sees a plain member
// (no admin-vs-admin conflict) and lets the check fall through to
// harmfulModerationActions' own IsFleetAccount lookup, which must then be
// the one that actually refuses it. commander issues each command as a
// genuine reply-to the actor's own message (every trigger word in this
// codebase resolves its target that way, see handler.go's
// ReplyToMessageID handling) and every one of the four must be refused
// with the cmd.mod_target_protected_fleet notice specifically, with the
// actor's real Telegram membership status left untouched throughout.

// protectedFleetMarker is a substring of config/locale/fa.yaml's
// cmd.mod_target_protected_fleet, not the full string — matching on the
// stable, distinctive tail avoids this test breaking on an unrelated
// wording tweak to the rest of the sentence.
const protectedFleetMarker = "نمی‌توان علیه او اقدامی انجام داد"

type immunityCase struct {
	name    string
	trigger string // the fa trigger word, sent as a genuine reply
}

func (h *harness) runFleetImmunityBattery(ctx context.Context) {
	cases := []immunityCase{
		{"immunity-ban", "بن"},
		{"immunity-kick", "اخراج"},
		{"immunity-mute", "سکوت"},
		{"immunity-warn", "اخطار"},
	}
	for _, c := range cases {
		h.testFleetImmunity(ctx, c)
	}
}

func (h *harness) testFleetImmunity(ctx context.Context, c immunityCase) {
	marker := fmt.Sprintf("LSIM-%s target message, reply to me", strings.ToUpper(c.name))

	if err := h.sendMessage(ctx, h.actorSlot, marker); err != nil {
		h.record(c.name, "FAIL", fmt.Sprintf("actor could not post the reply target: %v", err))
		return
	}
	sleepCtx(ctx, lockAnalyzerDelay)

	msgs, err := h.readRecent(ctx, h.commanderSlot, 15)
	if err != nil {
		h.record(c.name, "FAIL", fmt.Sprintf("commander could not read chat to find the target message: %v", err))
		return
	}
	targetID, found := findByText(msgs, marker)
	if !found {
		h.record(c.name, "FAIL", "could not find the actor's own target message to reply to")
		return
	}

	if err := h.sendMessageReply(ctx, h.commanderSlot, c.trigger, targetID); err != nil {
		h.record(c.name, "FAIL", fmt.Sprintf("commander could not send %q as a reply: %v", c.trigger, err))
		_ = h.deleteMessages(ctx, h.commanderSlot, []int{targetID})
		return
	}
	sleepCtx(ctx, lockAnalyzerDelay)

	after, memberErr := getChatMember(ctx, h.apiBase, h.token, h.groupID, h.actorID)
	if memberErr != nil {
		h.record(c.name, "FAIL", fmt.Sprintf("could not verify actor's membership after the command: %v", memberErr))
		_ = h.deleteMessages(ctx, h.commanderSlot, []int{targetID})
		return
	}

	msgsAfter, err := h.readRecent(ctx, h.commanderSlot, 15)
	if err != nil {
		h.record(c.name, "FAIL", fmt.Sprintf("commander could not read chat to verify the refusal notice: %v", err))
		_ = h.deleteMessages(ctx, h.commanderSlot, []int{targetID})
		return
	}
	var noticeID int
	var sawRefusalNotice bool
	for _, m := range msgsAfter {
		if strings.Contains(m.Text, protectedFleetMarker) {
			sawRefusalNotice = true
			noticeID = m.ID
			break
		}
	}

	// Clean up the target message and any refusal notice regardless of
	// verdict — nothing from this case should be left in the chat.
	toDelete := []int{targetID}
	if noticeID != 0 {
		toDelete = append(toDelete, noticeID)
	}
	_ = h.deleteMessages(ctx, h.commanderSlot, toDelete)

	// Compared against actorDemotedStatus (what getChatMember actually
	// reported right after demotion), not actorPriorRights.Status (the
	// original, pre-run admin state) — the actor is deliberately still
	// demoted during this whole battery, see this file's doc comment.
	membershipUnchanged := after.Status == h.actorDemotedStatus
	switch {
	case !sawRefusalNotice && !membershipUnchanged:
		h.record(c.name, "FAIL", fmt.Sprintf("no refusal notice seen AND membership changed to %q — the fleet guard did not fire", after.Status))
	case !sawRefusalNotice:
		h.record(c.name, "FAIL", "no refusal notice seen (membership was untouched, but the expected cmd.mod_target_protected_fleet reply never appeared)")
	case !membershipUnchanged:
		h.record(c.name, "FAIL", fmt.Sprintf("refusal notice was posted, but membership still changed to %q", after.Status))
	default:
		h.record(c.name, "PASS", "command was refused with the fleet-protection notice, membership untouched")
	}
}

package main

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

// forcedjoin.go: the forced-join gate battery — only runs when a real,
// joinable channel (a @username or invite link the harness's own accounts
// can actually join) is supplied as the 4th CLI argument. Without one,
// main.go records a SKIP instead of calling this at all; there is no way
// to fabricate a throwaway channel from inside this harness (channel
// creation is not, and should not become, a userbot-pool agent op — it
// would need to persist as real infrastructure, unlike every other
// capability this harness exercises and tears back down).
//
// This only exercises the LEAVE half live (h.leaveChat, new this session)
// plus the gate's enforcement — it deliberately does not attempt to
// re-join the forced channel from inside the test (that would require
// solving the exact "am I even still in it" ambiguity this gate exists
// to check, from the wrong side), leaving that to the actor's own
// join_invite step instead.
func (h *harness) runForcedJoinBattery(ctx context.Context) {
	const name = "forced-join"

	if err := h.leaveChat(ctx, h.actorSlot); err != nil {
		h.record(name, "FAIL", fmt.Sprintf("actor could not leave the forced-join channel to set up the test: %v", err))
		return
	}

	var restore func(*groupsettings.Settings)
	if _, err := h.inf.Settings.UpdateSettings(ctx, h.groupID, func(s *groupsettings.Settings) {
		prior := s.ForcedJoinChannel
		s.ForcedJoinChannel = h.forcedJoinChannel
		restore = func(s *groupsettings.Settings) { s.ForcedJoinChannel = prior }
	}); err != nil {
		h.record(name, "FAIL", fmt.Sprintf("could not enable the forced-join gate: %v", err))
		return
	}
	defer func() {
		if _, err := h.inf.Settings.UpdateSettings(ctx, h.groupID, restore); err != nil {
			h.record(name+"-restore", "FAIL", err.Error())
		}
	}()

	marker := "LSIM-FORCEDJOIN message from an actor who has not joined the required channel"
	if err := h.sendMessage(ctx, h.actorSlot, marker); err != nil {
		h.record(name, "FAIL", fmt.Sprintf("actor could not send test message: %v", err))
		return
	}
	sleepCtx(ctx, lockAnalyzerDelay)

	msgs, err := h.readRecent(ctx, h.commanderSlot, 15)
	if err != nil {
		h.record(name, "FAIL", fmt.Sprintf("commander could not read chat to verify: %v", err))
		return
	}
	if id, found := findByText(msgs, marker); found {
		_ = h.deleteMessages(ctx, h.commanderSlot, []int{id})
		h.record(name, "FAIL", "message survived — the forced-join gate did not act on a non-member")
		return
	}

	// Rejoin so the actor doesn't stay locked out of the required channel
	// for the rest of the run (it may also need to be a member of it for
	// unrelated reasons past this test).
	if err := h.joinInvite(ctx, h.actorSlot, h.forcedJoinChannel); err != nil {
		h.record(name, "PASS", fmt.Sprintf("gate correctly blocked the non-member (could not rejoin the channel afterward: %v — check manually)", err))
		return
	}
	h.record(name, "PASS", "message from a non-member of the forced-join channel was blocked, actor rejoined afterward")
}

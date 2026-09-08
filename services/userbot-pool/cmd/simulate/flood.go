package main

import (
	"context"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

// flood.go: the flood-lock battery. Proven live, by hand, earlier this
// session: message-analyzer's FloodRule (checks.go) flags a violation once
// Redis's per-user, per-window counter exceeds FloodMax — every message
// past the threshold gets flagged individually (severity 2, delete tier),
// not just a retroactive trim of the burst. Lowering FloodMaxMsgs to a
// small, known value and sending a few more than that from the actor
// reproduces the exact same result deterministically.

const (
	floodTestMax   = 5
	floodTestSends = 7 // > floodTestMax, so sends 6 and 7 must be the only casualties
	// floodTestWindow is generous on purpose — this harness's own send
	// pacing (below) already takes several seconds, and the window must
	// comfortably outlast the whole burst or the counter would reset
	// mid-test and silently invalidate the result.
	floodTestWindowSecs = 30
	// floodSendSpacing matches userbot-pool's own internal send_message
	// rate limiter (agentpolicy.go: 1 token/2s, burst 5) — spacing sends at
	// exactly that refill rate means every call finds a token waiting
	// instead of failing outright, without slowing the test down further
	// than necessary.
	floodSendSpacing = 2200 * time.Millisecond
	// floodQuietDown: found live (2026-09-04) — the actor sends ~9 messages
	// across the lock battery immediately before this runs. FloodRule
	// counts messages in a rolling window off real send timestamps, not a
	// fresh-per-test-case counter, so those still count toward the flood
	// window once it's widened to floodTestWindowSecs — the very first
	// burst message got flagged as already-over-threshold, and all 7
	// (not just the last 2) were deleted. Waiting out a window comfortably
	// longer than floodTestWindowSecs, in true silence, before the burst
	// starts guarantees nothing from the lock battery is still inside it
	// once the count starts for real.
	floodQuietDown = 35 * time.Second
)

func (h *harness) runFloodBattery(ctx context.Context) {
	const name = "flood"

	sleepCtx(ctx, floodQuietDown)

	var restore func(*groupsettings.Settings)
	if _, err := h.inf.Settings.UpdateSettings(ctx, h.groupID, func(s *groupsettings.Settings) {
		priorMax, priorWindow := s.FloodMaxMsgs, s.FloodWindowSecs
		max, window := floodTestMax, floodTestWindowSecs
		s.FloodMaxMsgs = &max
		s.FloodWindowSecs = &window
		restore = func(s *groupsettings.Settings) {
			s.FloodMaxMsgs = priorMax
			s.FloodWindowSecs = priorWindow
		}
	}); err != nil {
		h.record(name, "FAIL", fmt.Sprintf("could not lower flood threshold: %v", err))
		return
	}
	defer func() {
		if _, err := h.inf.Settings.UpdateSettings(ctx, h.groupID, restore); err != nil {
			h.record(name+"-restore", "FAIL", err.Error())
		}
	}()

	markers := make([]string, floodTestSends)
	for i := 0; i < floodTestSends; i++ {
		markers[i] = fmt.Sprintf("LSIM-FLOOD msg %d/%d", i+1, floodTestSends)
		if err := h.sendMessage(ctx, h.actorSlot, markers[i]); err != nil {
			h.record(name, "FAIL", fmt.Sprintf("send %d/%d failed: %v", i+1, floodTestSends, err))
			return
		}
		if i < floodTestSends-1 {
			sleepCtx(ctx, floodSendSpacing)
		}
	}
	sleepCtx(ctx, lockAnalyzerDelay)

	msgs, err := h.readRecent(ctx, h.commanderSlot, 20)
	if err != nil {
		h.record(name, "FAIL", fmt.Sprintf("commander could not read chat to verify: %v", err))
		return
	}

	var survived, deleted []int
	var survivorIDs []int
	for i, marker := range markers {
		if id, found := findByText(msgs, marker); found {
			survived = append(survived, i+1)
			survivorIDs = append(survivorIDs, id)
		} else {
			deleted = append(deleted, i+1)
		}
	}
	// Clean up regardless of verdict — nothing from this burst should be
	// left in the chat either way.
	_ = h.deleteMessages(ctx, h.commanderSlot, survivorIDs)

	wantSurvived := floodTestMax
	if len(survived) == wantSurvived && len(deleted) == floodTestSends-floodTestMax {
		h.record(name, "PASS", fmt.Sprintf("first %d messages survived, the %d over the threshold were deleted", len(survived), len(deleted)))
	} else {
		h.record(name, "FAIL", fmt.Sprintf("expected %d survivors/%d deleted, got %d survivors (msgs %v) / %d deleted (msgs %v)",
			wantSurvived, floodTestSends-floodTestMax, len(survived), survived, len(deleted), deleted))
	}
}

package main

import (
	"context"
	"fmt"
)

// setup.go: resolving which Telegram user each slot is, and the
// demote/restore pair around the actor account — the only state this
// whole harness mutates outside of a test case's own scoped settings
// change.

func (h *harness) resolveAccounts(ctx context.Context) error {
	commander, found, err := h.inf.PG.GetUserbotSession(ctx, h.commanderSlot)
	if err != nil {
		return fmt.Errorf("look up commander slot %q: %w", h.commanderSlot, err)
	}
	if !found || commander.UserID == 0 {
		return fmt.Errorf("commander slot %q has no completed login", h.commanderSlot)
	}
	h.commanderID = commander.UserID

	actor, found, err := h.inf.PG.GetUserbotSession(ctx, h.actorSlot)
	if err != nil {
		return fmt.Errorf("look up actor slot %q: %w", h.actorSlot, err)
	}
	if !found || actor.UserID == 0 {
		return fmt.Errorf("actor slot %q has no completed login", h.actorSlot)
	}
	h.actorID = actor.UserID

	if h.commanderID == h.actorID {
		return fmt.Errorf("commander and actor must be two different accounts, both resolved to %d", h.commanderID)
	}
	return nil
}

// recordAndDemoteActor records the actor's exact current Telegram rights,
// custom title, and bots.mode — the ONLY copy of "what normal looks like"
// this whole run relies on — then strips both: Telegram-side rights (so
// the actor is a plain member for the lock battery, matching what the
// user asked to test — "یکی رو برای شبیه‌سازی کاربر عادی بذار") and
// bots.mode (so message-analyzer's isUserbotAccount immunity check, which
// is independent of admin status, actually treats it as an ordinary
// member too — see analyzer.go's own doc comment on why demoting alone is
// not enough).
func (h *harness) recordAndDemoteActor(ctx context.Context) error {
	rights, err := getChatMember(ctx, h.apiBase, h.token, h.groupID, h.actorID)
	if err != nil {
		return fmt.Errorf("record actor's current rights: %w", err)
	}
	h.actorPriorRights = rights
	h.actorPriorTitle = rights.CustomTitle

	mode, found, err := h.inf.PG.GetBotMode(ctx, h.actorID)
	if err != nil {
		return fmt.Errorf("record actor's current bots.mode: %w", err)
	}
	if !found {
		return fmt.Errorf("actor %d has no bots row at all — nothing to safely flip back later", h.actorID)
	}
	h.actorPriorMode = mode

	if err := demoteChatMember(ctx, h.apiBase, h.token, h.groupID, h.actorID); err != nil {
		return fmt.Errorf("demote actor: %w", err)
	}
	if err := h.inf.PG.SetBotMode(ctx, h.actorID, "polling"); err != nil {
		return fmt.Errorf("strip actor's fleet immunity: %w", err)
	}

	demoted, err := getChatMember(ctx, h.apiBase, h.token, h.groupID, h.actorID)
	if err != nil {
		return fmt.Errorf("record actor's demoted status: %w", err)
	}
	h.actorDemotedStatus = demoted.Status
	return nil
}

// restoreActorFleetMode restores ONLY bots.mode, leaving Telegram-side
// rights exactly as recordAndDemoteActor left them (demoted). Split out
// (2026-09-04, found live) because the fleet-immunity battery needs a
// target that is fleet-immune but NOT a group admin — with the actor
// already re-promoted to a real admin, handler.go's generic "don't let
// one admin moderate another" guard (isProtectedTarget, "protected_admin")
// intercepts every ban/kick/mute/warn before the fleet-specific check ever
// runs, so the run reports a correct refusal for the wrong reason and
// never actually re-proves the fleet guard this session's warn.go fix
// depends on. A demoted-but-still-fleet target isolates it properly.
func (h *harness) restoreActorFleetMode(ctx context.Context) error {
	if err := h.inf.PG.SetBotMode(ctx, h.actorID, h.actorPriorMode); err != nil {
		return fmt.Errorf("restore bots.mode to %q: %w", h.actorPriorMode, err)
	}
	mode, _, err := h.inf.PG.GetBotMode(ctx, h.actorID)
	if err != nil {
		return fmt.Errorf("verify restored bots.mode: %w", err)
	}
	if mode != h.actorPriorMode {
		return fmt.Errorf("restore verification mismatch: bots.mode is %q, want %q", mode, h.actorPriorMode)
	}
	return nil
}

// restoreActorAdminRights undoes the Telegram-side half of
// recordAndDemoteActor exactly, byte-for-byte against what was recorded —
// never a hardcoded "administrator with common rights" guess. Called last,
// after the fleet-immunity battery (immunity.go) is done needing a
// non-admin target.
func (h *harness) restoreActorAdminRights(ctx context.Context) error {
	if h.actorPriorRights.Status == "administrator" {
		if err := promoteChatMember(ctx, h.apiBase, h.token, h.groupID, h.actorID, h.actorPriorRights); err != nil {
			return fmt.Errorf("re-promote actor: %w", err)
		}
		if err := setCustomTitle(ctx, h.apiBase, h.token, h.groupID, h.actorID, h.actorPriorTitle); err != nil {
			return fmt.Errorf("restore actor's custom title %q: %w", h.actorPriorTitle, err)
		}
	}

	after, err := getChatMember(ctx, h.apiBase, h.token, h.groupID, h.actorID)
	if err != nil {
		return fmt.Errorf("verify restore: %w", err)
	}
	if after.Status != h.actorPriorRights.Status || after.CustomTitle != h.actorPriorTitle {
		return fmt.Errorf("restore verification mismatch: got status=%q title=%q, want status=%q title=%q",
			after.Status, after.CustomTitle, h.actorPriorRights.Status, h.actorPriorTitle)
	}
	return nil
}

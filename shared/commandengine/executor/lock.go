// lock.go is the executor for Definitions whose execution.kind is
// "settings_toggle" — lock/unlock, the one command family Phase 1's own
// report explicitly skipped ("Target: TargetNone... and real bespoke
// logic: topic-qualifier splitting, lock-mode splitting, per-lock-name
// resolution"). This file is that skipped work.
//
// Execute (executor.go) implements exactly one shape: resolve a user
// target, check protected-target policy, build and publish one
// models.ActionRequest. Lock/unlock do not fit that shape at all for
// their most common use ("قفل لینک", "باز کردن لینک اخطار"): there is no
// user target, and no models.ActionRequest is published — instead
// groupsettings.Settings (a toggle field, or Policies[key], or
// TopicOverrides[topicID]) is mutated directly. Only lock/unlock's OWN
// "whole group" qualifier ("قفل گروه"/"unlock group") is a plain
// ActionType command (models.ActionLockGroup/ActionReopenGroup, target
// none) — see ExecuteLock's own "groupWide" branch below, which reuses
// Execute unchanged for exactly that one case.
//
// Every actual decision below (which word means what, what a toggle
// writes, the delete-capability pre-check, the "already on/off" no-op,
// the confirmation text, the audit row) still happens inside the real,
// injected cmdhandler functions (LockDeps' fields) — this file only
// reproduces handler.go's own dispatch SEQUENCE (topic-qualifier strip ->
// mode strip (lock direction only) -> resolve -> branch), relocated, not
// reimplemented. See services/command-handler/cmdhandler/locktext.go and
// lockmode.go for the real logic this sequences.
package executor

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// LockDeps is Execute's Deps plus the additional seams ExecuteLock needs.
// Deps is embedded (not duplicated): ExecuteLock's own "whole group"
// branch delegates straight to Execute with the SAME Definition and the
// SAME embedded Deps, because group-wide lock/unlock genuinely IS a
// plain ActionType command — reusing that path is what keeps its
// publish/confirm/audit behavior byte-identical to every other migrated
// command instead of a second implementation of it.
type LockDeps struct {
	Deps

	// SplitTopicQualifier matches cmdhandler's own splitTopicQualifier
	// (locktext.go) — strips a trailing "این تاپیک"/"topic"/"here"
	// qualifier, reporting whether one was present. Consulted for BOTH
	// directions (lock and unlock), matching handler.go's own
	// unconditional call site.
	SplitTopicQualifier func(args string) (remainder string, topicScoped bool)
	// SplitLockMode matches cmdhandler's own splitLockMode (lockmode.go)
	// — strips a trailing اخطار/سکوت/مسدود/اخراج/حذف mode word, plus (plan
	// 090) an optional trailing custom duration after the mute mode word
	// specifically ("قفل لینک سکوت 30"). Only ever consulted when
	// def.SupportsLockMode() is true (the "lock" direction; "unlock" never
	// parses one).
	SplitLockMode func(args string) (remainder, mode string, durationSeconds int)
	// ResolveLockCommand matches cmdhandler's own resolveLockCommand
	// (isLockAllWord + resolveLockToggleWord + findToggle), reduced to a
	// plain string key so this package never needs cmdhandler's
	// unexported *panelToggle type: groupWide is true and toggleKey is
	// "" for the whole-group qualifier ("گروه"/"group"/"all"/"همه");
	// otherwise toggleKey is the resolved lock's panelToggle.Key
	// ("link", "photo", ...). ok is false for bare/unrecognized text —
	// the "بره قفل هیچ‌کاری نمی‌کنه" (a bare لock does nothing) safety
	// rule.
	ResolveLockCommand func(args string) (toggleKey string, groupWide, ok bool)
	// HandleLockNameCommand matches cmdhandler's own handleLockNameCommand
	// for the resolved toggle key — plain "قفل <name>"/"باز <name>"
	// on/off, including its own bot-capability pre-check, "already
	// on/off" no-op reply, confirmation and command-message cleanup.
	// locked reports which direction (true = enable this lock).
	HandleLockNameCommand func(ctx context.Context, event models.CommandEvent, toggleKey string, locked bool)
	// HandleLockModeCommand matches cmdhandler's own handleLockModeCommand
	// (lockmode.go) — "قفل <name> <mode> [duration]", writing both the
	// toggle and its PolicySpec (Action/Delete/Duration). Only ever called
	// on the "lock" direction (see SplitLockMode's own doc comment:
	// "unlock" never produces a non-empty mode to trigger this).
	HandleLockModeCommand func(ctx context.Context, event models.CommandEvent, toggleKey string, mode string, durationSeconds int)
	// HandleLockNameCommandForTopic matches cmdhandler's own
	// handleLockNameCommandForTopic (locktext.go) — "قفل <name> این
	// تاپیک" / "unlock <name> topic", writing
	// TopicOverrides[topicID][key] instead of the group-wide field.
	HandleLockNameCommandForTopic func(ctx context.Context, event models.CommandEvent, toggleKey string, locked bool, topicID int64)
}

const (
	// DenyLockNotRecognized matches the old dispatch's own safety rule:
	// bare or unrecognized text after قفل/باز does nothing at all — no
	// reply, no settings write, just a silent Ack.
	DenyLockNotRecognized DenyReason = "lock_not_recognized"
	// DenyLockNotInTopic matches handler.go's own topic-qualifier guard:
	// "قفل <name> این تاپیک" sent outside any forum topic is rejected
	// with a reply (cmd.locktopic_not_in_topic) rather than silently
	// applying group-wide.
	DenyLockNotInTopic DenyReason = "lock_topic_qualifier_outside_topic"
)

// ExecuteLock runs def (a Kind == "settings_toggle" Definition, see
// registry.Definition.IsSettingsToggle) against event. Mirrors
// services/command-handler/cmdhandler/handler.go's own dispatch block for
// models.ActionLockGroup/ActionReopenGroup exactly: strip the topic
// qualifier, strip the mode word (lock direction only), resolve what
// remains, then branch on the four real outcomes (unrecognized,
// topic-scoped, mode-qualified, plain toggle) or fall through to the
// existing plain-ActionType path for the whole-group qualifier.
func ExecuteLock(ctx context.Context, deps LockDeps, def *registry.Definition, event models.CommandEvent) (Result, error) {
	if deps.ResolveLockCommand == nil {
		return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no ResolveLockCommand dependency configured")
	}

	locked := def.LockDirectionLocked()

	// "قفل <name> این تاپیک" / "unlock <name> topic" — checked first,
	// exactly like handler.go's own ordering, so the mode word (if any)
	// is parsed from the ALREADY topic-stripped remainder next.
	lockArgs := event.Args
	topicScoped := false
	if deps.SplitTopicQualifier != nil {
		unqualified, scoped := deps.SplitTopicQualifier(event.Args)
		if scoped {
			lockArgs, topicScoped = unqualified, true
		}
	}

	// "قفل <name> اخطار|سکوت|مسدود|..." — only meaningful when locking
	// (see SupportsLockMode's own doc comment); "باز کردن لینک اخطار"
	// would be contradictory, matching handler.go's own
	// `if action == models.ActionLockGroup` gate around this call.
	var mode string
	var modeDurationSecs int
	if def.SupportsLockMode() && deps.SplitLockMode != nil {
		lockArgs, mode, modeDurationSecs = deps.SplitLockMode(lockArgs)
	}

	toggleKey, groupWide, ok := deps.ResolveLockCommand(lockArgs)
	if !ok {
		return Result{Deny: DenyLockNotRecognized}, nil
	}

	if groupWide {
		// "قفل گروه"/"unlock group" — a genuinely plain ActionType
		// command (target none, no protected targets: see lock.yaml/
		// unlock.yaml's own policy section) — reuses Execute with the
		// SAME Definition and the SAME embedded Deps rather than a
		// second implementation of publish/confirm/audit.
		return Execute(ctx, deps.Deps, def, event)
	}

	if topicScoped {
		if event.MessageThreadID == 0 {
			// Matches handler.go's own guard exactly: a topic qualifier
			// sent outside any forum topic is rejected with a reply, not
			// silently applied group-wide.
			if deps.Lang != nil && deps.PublishBestEffort != nil {
				lang := deps.Lang(ctx, event.ChatID)
				reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.locktopic_not_in_topic")}
				deps.PublishBestEffort(ctx, reply.ActionSubject(), reply)
				cleanup := cleanupRequest(event)
				deps.PublishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
			}
			return Result{Deny: DenyLockNotInTopic}, nil
		}
		if deps.HandleLockNameCommandForTopic != nil {
			deps.HandleLockNameCommandForTopic(ctx, event, toggleKey, locked, event.MessageThreadID)
		}
		return Result{}, nil
	}

	if mode != "" {
		if deps.HandleLockModeCommand != nil {
			deps.HandleLockModeCommand(ctx, event, toggleKey, mode, modeDurationSecs)
		}
		return Result{}, nil
	}

	if deps.HandleLockNameCommand != nil {
		deps.HandleLockNameCommand(ctx, event, toggleKey, locked)
	}
	return Result{}, nil
}

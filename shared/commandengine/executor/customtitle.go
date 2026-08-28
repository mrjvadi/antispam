// customtitle.go is the executor for Definitions whose execution.kind is
// "custom_title" — users.settitle/users.cleartitle (Phase 4 of the plan
// at /home/javad/.claude/plans/shimmying-rolling-pillow.md).
//
// Neither command fits Execute's own plain-ActionType shape at all: there
// is no protected-target policy in the isProtectedTarget sense (settitle
// has its own, differently-tiered authority check — mayTitleTarget, see
// services/command-handler/cmdhandler/titles.go — root admin names anyone,
// a group's owner names that group's admins, an admin names an ordinary
// member, nobody rewrites the root admin), and no models.ActionRequest is
// ever published for the title mutation itself (only the confirmation
// reply + command cleanup, both handled inside the real injected
// function, exactly like list_membership's own shape).
//
// Every actual decision (target resolution, title-text extraction,
// mayTitleTarget's authority check, the groupsettings.Store mutation, the
// confirmation text, the audit write) still happens inside the real,
// injected cmdhandler functions (TitleDeps' own fields) — this file only
// picks which one to call, based on def.CustomTitleDirectionSet(),
// mirroring listmembership.go's own "sequence, don't reimplement" shape.
package executor

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// TitleDeps is Execute's Deps (embedded for consistency with LockDeps/
// WarnDeps/ListDeps, even though ExecuteCustomTitle never actually calls
// any of Execute's own dependencies — HandleSetTitle/HandleClearTitle
// below resolve their own target internally, exactly like
// ListDeps.HandleExempt/HandleVIP) plus the two real cmdhandler functions
// this kind dispatches to.
type TitleDeps struct {
	Deps

	// HandleSetTitle matches cmdhandler's own (*Handler).handleSetTitleCommand
	// exactly — resolves its own target, extracts the title text (or, with
	// no title text given, replies with the target's current title
	// instead), enforces mayTitleTarget, calls
	// h.settings.SetUserTitle, and publishes the confirmation + command-
	// cleanup pair plus the audit row.
	HandleSetTitle func(ctx context.Context, event models.CommandEvent)
	// HandleClearTitle matches cmdhandler's own
	// (*Handler).handleClearTitleCommand — same shape as HandleSetTitle,
	// minus the title-text extraction (clearing takes no argument).
	HandleClearTitle func(ctx context.Context, event models.CommandEvent)
}

// ExecuteCustomTitle runs def (a Kind == "custom_title" Definition, see
// registry.Definition.IsCustomTitle) against event, dispatching to the
// real cmdhandler function def.CustomTitleDirectionSet() decides.
// Deliberately does NOT call def.Action() — see command.schema.json's own
// doc comment on execution.action for why settitle/cleartitle's action
// symbol is documentation-only, with no matching models.ActionType at all.
func ExecuteCustomTitle(ctx context.Context, deps TitleDeps, def *registry.Definition, event models.CommandEvent) (Result, error) {
	if def.CustomTitleDirectionSet() {
		if deps.HandleSetTitle == nil {
			return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleSetTitle dependency configured")
		}
		deps.HandleSetTitle(ctx, event)
		return Result{}, nil
	}
	if deps.HandleClearTitle == nil {
		return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleClearTitle dependency configured")
	}
	deps.HandleClearTitle(ctx, event)
	return Result{}, nil
}

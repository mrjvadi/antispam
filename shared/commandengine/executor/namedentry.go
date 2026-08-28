// namedentry.go is the executor for Definitions whose execution.kind is
// "named_entry" — notes.savenote/notes.clearnote and
// filters.savefilter/filters.stopfilter (Phase 4 of the plan at
// /home/javad/.claude/plans/shimmying-rolling-pillow.md).
//
// Notes and filters share a real shape: a group-scoped mutation keyed by
// an arbitrary STRING trigger word (services/command-handler/cmdhandler/
// notesfilters.go's own splitTriggerContent), never a resolved user id —
// a materially different key shape from list_membership's own
// exempt/vip (always a resolved USER added to or removed from a settings
// list), which is why this is its own kind rather than an extension of
// list_membership (see command.schema.json's own doc comment on
// execution.named_entry for the full reasoning). Like list_membership,
// there is no protected-target policy at all and no models.ActionRequest
// is ever published for the mutation itself (only the confirmation reply
// + command cleanup, both handled inside the real injected function).
//
// Unlike list_membership (where ONE real function, e.g. handleExemptCommand,
// handles both directions via its own `add bool` parameter),
// save/clear-note and save/stop-filter are each a genuinely SEPARATE real
// Go function with different parsing logic (handleSaveNoteCommand splits
// "<trigger> <content...>"; handleClearNoteCommand only reads a bare
// trigger; handleSaveFilterCommand/handleStopFilterCommand additionally
// branch on a replied-to media message before falling back to a bare
// trigger) — hence NamedEntryDeps below has four distinct HandleXxx
// fields instead of two, and ExecuteNamedEntry's dispatch is a nested
// switch (entry, then direction) rather than one switch-plus-bool-call.
//
// getnote/listnotes/listfilters/clearfilters are DELIBERATELY NOT part of
// this kind — this task's own triage found each of them to be either a
// read-only lookup (getnote/listnotes/listfilters) or a bulk "clear
// everything, no name given at all" mutation (clearfilters) — neither
// fits the single-named-entry add/remove shape this kind exists for, the
// same reasoning that left /warns (Phase 3) unmigrated. They keep their
// existing dispatch in handler.go's own switch, untouched by this task.
//
// allowmention/unallowmention/allowlink/unallowlink (services/
// command-handler/cmdhandler/allowlists.go — moderation.allowmention/
// moderation.unallowmention/moderation.allowlink/moderation.unallowlink)
// are a THIRD named-entry family added later (the one Phase 3 explicitly
// left unmigrated as "genuinely different shape"): re-investigated and
// found to be a plain fit after all, not a parser gap — each command's
// real handler (handleAllowMentionCommand et al.) reads event.Args
// directly as ONE literal string (a @username or a domain, normalized/
// trimmed, never resolved via resolveTarget) and adds/removes it from
// groupsettings.Settings.AllowedUsernames/AllowedDomains — exactly
// notes/filters' own "arbitrary STRING trigger key, no resolved user, no
// models.ActionRequest, real function does its own parsing+store+reply+
// audit" shape, just with no second "content" piece to split off. Entry
// "mention" dispatches to HandleAllowMention/HandleUnallowMention
// (AllowedUsernames); "domain" dispatches to HandleAllowLink/
// HandleUnallowLink (AllowedDomains).
//
// Every actual decision (target-string normalization, the settings-store
// add/remove call, the confirmation text, the audit write) still happens
// inside the real, injected cmdhandler functions (NamedEntryDeps' own
// fields) — this file only picks which one to call, based on
// def.NamedEntryType()/def.NamedEntryDirectionAdd(), mirroring
// listmembership.go's own "sequence, don't reimplement" shape.
package executor

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// NamedEntryDeps is Execute's Deps (embedded for consistency with
// ListDeps/TitleDeps, even though ExecuteNamedEntry never actually calls
// any of Execute's own dependencies — every HandleXxx field below
// computes its own trigger/content and does its own store write +
// confirmation reply internally, exactly like ListDeps.HandleExempt/
// HandleVIP's own self-contained shape) plus the four real cmdhandler
// functions this kind dispatches to.
type NamedEntryDeps struct {
	Deps

	// HandleSaveNote matches cmdhandler's own (*Handler).handleSaveNoteCommand
	// exactly — splits "<trigger> <content...>", calls
	// h.mongo.SaveNote, and publishes the confirmation + command-cleanup
	// pair.
	HandleSaveNote func(ctx context.Context, event models.CommandEvent)
	// HandleClearNote matches cmdhandler's own
	// (*Handler).handleClearNoteCommand — reads a bare trigger, calls
	// h.mongo.DeleteNote.
	HandleClearNote func(ctx context.Context, event models.CommandEvent)
	// HandleSaveFilter matches cmdhandler's own
	// (*Handler).handleSaveFilterCommand — a replied-to media message
	// saves a media filter (h.settings.SaveMediaFilter), otherwise a bare
	// trigger word saves a text filter (h.settings.SaveFilter).
	HandleSaveFilter func(ctx context.Context, event models.CommandEvent)
	// HandleStopFilter matches cmdhandler's own
	// (*Handler).handleStopFilterCommand — same replied-to-media-or-bare-
	// trigger branch as HandleSaveFilter, calling
	// h.settings.DeleteMediaFilter/DeleteFilter.
	HandleStopFilter func(ctx context.Context, event models.CommandEvent)

	// HandleAllowMention matches cmdhandler's own
	// (*Handler).handleAllowMentionCommand — reads event.Args as a bare
	// @username (normalizeMentionArg prefixes "@" if missing), adds it to
	// groupsettings.Settings.AllowedUsernames, replies, and writes an
	// audit row. The real function returns an error (unlike
	// HandleSaveNote et al.); commandengine.go's engineNamedEntryDeps
	// wraps it to match this field's signature, same "thin DI wrapper"
	// pattern as engineLockDeps' HandleLockNameCommand.
	HandleAllowMention func(ctx context.Context, event models.CommandEvent)
	// HandleUnallowMention matches cmdhandler's own
	// (*Handler).handleUnallowMentionCommand — the "remove" counterpart of
	// HandleAllowMention.
	HandleUnallowMention func(ctx context.Context, event models.CommandEvent)
	// HandleAllowLink matches cmdhandler's own
	// (*Handler).handleAllowLinkCommand — reads event.Args as a bare
	// domain (normalizeDomainArg lowercases/trims), adds it to
	// groupsettings.Settings.AllowedDomains, replies, and writes an audit
	// row.
	HandleAllowLink func(ctx context.Context, event models.CommandEvent)
	// HandleUnallowLink matches cmdhandler's own
	// (*Handler).handleUnallowLinkCommand — the "remove" counterpart of
	// HandleAllowLink.
	HandleUnallowLink func(ctx context.Context, event models.CommandEvent)
}

// ExecuteNamedEntry runs def (a Kind == "named_entry" Definition, see
// registry.Definition.IsNamedEntry) against event, dispatching to the
// real cmdhandler function for def.NamedEntryType() ("note" or "filter")
// with the direction def.NamedEntryDirectionAdd() decides. Deliberately
// does NOT call def.Action() — see command.schema.json's own doc comment
// on execution.action for why savenote/clearnote/savefilter/stopfilter's
// action symbol is documentation-only, with no matching models.ActionType
// at all.
func ExecuteNamedEntry(ctx context.Context, deps NamedEntryDeps, def *registry.Definition, event models.CommandEvent) (Result, error) {
	add := def.NamedEntryDirectionAdd()
	switch def.NamedEntryType() {
	case "note":
		if add {
			if deps.HandleSaveNote == nil {
				return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleSaveNote dependency configured")
			}
			deps.HandleSaveNote(ctx, event)
		} else {
			if deps.HandleClearNote == nil {
				return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleClearNote dependency configured")
			}
			deps.HandleClearNote(ctx, event)
		}
	case "filter":
		if add {
			if deps.HandleSaveFilter == nil {
				return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleSaveFilter dependency configured")
			}
			deps.HandleSaveFilter(ctx, event)
		} else {
			if deps.HandleStopFilter == nil {
				return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleStopFilter dependency configured")
			}
			deps.HandleStopFilter(ctx, event)
		}
	case "mention":
		if add {
			if deps.HandleAllowMention == nil {
				return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleAllowMention dependency configured")
			}
			deps.HandleAllowMention(ctx, event)
		} else {
			if deps.HandleUnallowMention == nil {
				return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleUnallowMention dependency configured")
			}
			deps.HandleUnallowMention(ctx, event)
		}
	case "domain":
		if add {
			if deps.HandleAllowLink == nil {
				return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleAllowLink dependency configured")
			}
			deps.HandleAllowLink(ctx, event)
		} else {
			if deps.HandleUnallowLink == nil {
				return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleUnallowLink dependency configured")
			}
			deps.HandleUnallowLink(ctx, event)
		}
	default:
		return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: unknown named_entry entry %q", def.NamedEntryType())
	}
	return Result{}, nil
}

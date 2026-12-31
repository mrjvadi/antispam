package executor

// immunity.go is the declarative engine's half of the fix court's
// manual-punishment immunity gate (fix-COURT.md §1.2, categories 2
// and 7): creator/admin/VIP/exempt are immune to a manual punitive
// command, unknown immunity refuses (fail-closed), demote gets the
// hierarchy gate instead (it is step one of the two-step route), and
// every refusal is audited and answered with a clear reason. The
// actual immunity reading lives in cmdhandler (checkTargetImmunity)
// and arrives through Deps.IsImmune / IsDemoteProtected.

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// producerManual stamps every punitive ActionRequest this executor
// publishes, so the final execution gate never has to guess origin
// from an empty RuleName.
const producerManual = "commandengine/manual"

// punitiveAction reports whether action punishes a user and therefore
// needs the immunity gate before it is published. Demote is excluded
// on purpose (hierarchy gate, see gateTarget); promote/unban/unmute
// grant or restore and are never gated.
func punitiveAction(action models.ActionType) bool {
	switch action {
	case models.ActionBan, models.ActionKick, models.ActionMute,
		models.ActionWarn, models.ActionDelete, models.ActionPurge,
		models.ActionGlobalBan:
		return true
	}
	return false
}

func langOf(ctx context.Context, deps Deps, groupID int64) locale.Lang {
	if deps.Lang != nil {
		return deps.Lang(ctx, groupID)
	}
	return locale.DefaultLang
}

// replyDeny sends the short refusal reason plus command cleanup, the
// same shape every denial in this package uses.
func replyDeny(ctx context.Context, deps Deps, event models.CommandEvent, text string) {
	if deps.PublishBestEffort == nil {
		return
	}
	reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text}
	deps.PublishBestEffort(ctx, reply.ActionSubject(), reply)
	deps.PublishBestEffort(ctx, cleanupRequest(event).ActionSubject(), cleanupRequest(event))
}

// immunityRefusalText mirrors cmdhandler's wording: clear reason plus
// the two-step lawful route. Plain fa/en strings — shared/locale is
// outside this change's scope and the old protected-admin locale text
// states the pre-court hierarchy rule.
func immunityRefusalText(lang locale.Lang, kind string, unknown bool) string {
	if kind == "dry_run" {
		if lang == locale.En {
			return "No action was taken: this group is in dry-run mode, so the action was only recorded."
		}
		return "اقدامی انجام نشد: این گروه در حالت dry-run است و اقدام فقط ثبت شد."
	}
	if kind == "dry_run_unknown" {
		if lang == locale.En {
			return "Could not verify this group's dry-run setting right now, so no action was taken. Please try again in a moment."
		}
		return "تنظیم dry-run این گروه الان قابل بررسی نیست، پس هیچ اقدامی انجام نشد. چند لحظه دیگر دوباره تلاش کنید."
	}
	if lang == locale.En {
		if unknown {
			return "Could not verify this user's immunity right now, so no action was taken. Please try again in a moment."
		}
		switch kind {
		case "creator":
			return "This user is the group creator and can never be punished."
		case "admin":
			return "This user is a group admin and is immune to manual punishment. Demote them first (a separate, audited step), then retry."
		case "vip":
			return "This user is a VIP member of this group and is immune to manual punishment. Remove their VIP status first (a separate, audited step), then retry."
		case "exempt":
			return "This user is exempt in this group and is immune to manual punishment. Remove their exemption first (a separate, audited step), then retry."
		default:
			return "This user is immune to manual punishment in this group. Remove their immunity first (a separate, audited step), then retry."
		}
	}
	if unknown {
		return "مصونیت این کاربر الان قابل بررسی نیست، پس هیچ اقدامی انجام نشد. چند لحظه دیگر دوباره تلاش کنید."
	}
	switch kind {
	case "creator":
		return "این کاربر سازندهٔ گروه است و در هیچ حالتی قابل مجازات نیست."
	case "admin":
		return "این کاربر مدیر گروه است و در برابر اقدام دستی تنبیهی مصون است. اول او را عزل کنید (قدمی جدا و ثبت‌شده)، بعد دوباره تلاش کنید."
	case "vip":
		return "این کاربر عضو ویژهٔ این گروه است و در برابر اقدام دستی تنبیهی مصون است. اول عضویت ویژه‌اش را بردارید (قدمی جدا و ثبت‌شده)، بعد دوباره تلاش کنید."
	case "exempt":
		return "این کاربر در این گروه معاف است و در برابر اقدام دستی تنبیهی مصون است. اول معافیتش را بردارید (قدمی جدا و ثبت‌شده)، بعد دوباره تلاش کنید."
	default:
		return "این کاربر در این گروه در برابر اقدام دستی تنبیهی مصون است. اول مصونیتش را بردارید (قدمی جدا و ثبت‌شده)، بعد دوباره تلاش کنید."
	}
}

func targetNotFoundText(lang locale.Lang) string {
	if lang == locale.En {
		return "Target not found. Reply to the user's message, or give their @username or numeric id."
	}
	return "هدف پیدا نشد. روی پیام کاربر ریپلای کنید یا یوزرنیم یا شناسهٔ عددی او را بدهید."
}

// auditRefusal records a refused punitive attempt. The refusal stands
// even if the write fails (fail-closed is the safe side), but the
// failure is handed to Deps.OnAuditError — never swallowed.
func auditRefusal(ctx context.Context, deps Deps, event models.CommandEvent, action models.ActionType, targetID int64, kind string, unknown bool) {
	if deps.WriteAuditLog == nil {
		return
	}
	outcome := "refused_immune"
	switch {
	case kind == "dry_run":
		outcome = "dry_run"
	case kind == "dry_run_unknown":
		outcome = "refused_dry_run_unknown"
	case unknown:
		outcome = "refused_immunity_unknown"
	}
	err := deps.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, TargetID: targetID, ActorID: event.UserID,
		Action: string(action),
		Reason: fmt.Sprintf("%s: %s (kind=%s)", producerManual, outcome, kind),
		Metadata: map[string]any{
			"command": event.Command, "producer": producerManual,
			"outcome": outcome, "immunity_kind": kind,
		},
	})
	if err != nil && deps.OnAuditError != nil {
		deps.OnAuditError(err)
	}
}

// gateTarget runs the immunity + fleet gates for one resolved target.
// proceed=false means the refusal was already audited and answered;
// the returned DenyReason says why. The gate is keyed on the ACTION,
// not on the YAML's protected_targets declaration: a command whose
// definition forgot to declare protection must not become a hole
// (demote.yaml is exactly that case). When IsImmune is not wired
// (older callers/tests), IsProtectedTarget is the fallback for
// punitive actions; demote then stays ungated, which production
// wiring must not rely on — cmdhandler wires both.
func gateTarget(ctx context.Context, deps Deps, def *registry.Definition, event models.CommandEvent, action models.ActionType, targetID int64) (proceed bool, deny DenyReason) {
	lang := langOf(ctx, deps, event.ChatID)

	// Dry-run first (category 6): a punitive command — demote included —
	// never executes in a dry-run group, whatever the target; an
	// unreadable dry-run setting refuses too (fail-closed). The refusal
	// is audited dry_run and answered clearly, never published.
	if (punitiveAction(action) || action == models.ActionDemote || action == models.ActionLockGroup) && deps.IsDryRun != nil {
		dryRun, err := deps.IsDryRun(ctx, event.ChatID)
		if err != nil {
			auditRefusal(ctx, deps, event, action, targetID, "dry_run_unknown", true)
			replyDeny(ctx, deps, event, immunityRefusalText(lang, "dry_run_unknown", true))
			return false, DenyDryRunUnknown
		}
		if dryRun {
			auditRefusal(ctx, deps, event, action, targetID, "dry_run", false)
			replyDeny(ctx, deps, event, immunityRefusalText(lang, "dry_run", false))
			return false, DenyDryRun
		}
	}

	if targetID == 0 {
		return true, DenyNone
	}

	if action == models.ActionDemote {
		if deps.IsDemoteProtected == nil {
			return true, DenyNone
		}
		blocked, isCreator, err := deps.IsDemoteProtected(ctx, event.ChatID, event.UserID, targetID)
		if err != nil {
			auditRefusal(ctx, deps, event, action, targetID, "", true)
			replyDeny(ctx, deps, event, immunityRefusalText(lang, "", true))
			return false, DenyImmunityUnknown
		}
		if blocked {
			kind := "admin"
			deny := DenyProtectedAdmin
			if isCreator {
				kind = "creator"
				deny = DenyProtectedOwner
			}
			auditRefusal(ctx, deps, event, action, targetID, kind, false)
			replyDeny(ctx, deps, event, immunityRefusalText(lang, kind, false))
			return false, deny
		}
		return true, DenyNone
	}

	if !punitiveAction(action) {
		return true, DenyNone
	}

	// Immunity: full check when wired, protected-target fallback else.
	if deps.IsImmune != nil {
		immune, kind, err := deps.IsImmune(ctx, event.ChatID, targetID)
		if err != nil {
			auditRefusal(ctx, deps, event, action, targetID, "", true)
			replyDeny(ctx, deps, event, immunityRefusalText(lang, "", true))
			return false, DenyImmunityUnknown
		}
		if immune {
			auditRefusal(ctx, deps, event, action, targetID, kind, false)
			replyDeny(ctx, deps, event, immunityRefusalText(lang, kind, false))
			switch kind {
			case "creator":
				return false, DenyProtectedOwner
			case "admin":
				return false, DenyProtectedAdmin
			default:
				return false, DenyProtectedTarget
			}
		}
	} else if deps.IsProtectedTarget != nil {
		blocked, isCreator, err := deps.IsProtectedTarget(ctx, event.ChatID, event.UserID, targetID)
		if err != nil {
			auditRefusal(ctx, deps, event, action, targetID, "", true)
			replyDeny(ctx, deps, event, immunityRefusalText(lang, "", true))
			return false, DenyImmunityUnknown
		}
		if blocked {
			kind, deny := "admin", DenyProtectedAdmin
			if isCreator {
				kind, deny = "creator", DenyProtectedOwner
			}
			auditRefusal(ctx, deps, event, action, targetID, kind, false)
			replyDeny(ctx, deps, event, immunityRefusalText(lang, kind, false))
			return false, deny
		}
	}

	// Fleet accounts: same fail-closed posture. Unknown standing
	// never publishes a punitive action.
	if deps.IsFleetAccount != nil {
		isFleet, err := deps.IsFleetAccount(ctx, targetID)
		if err != nil {
			auditRefusal(ctx, deps, event, action, targetID, "", true)
			replyDeny(ctx, deps, event, immunityRefusalText(lang, "", true))
			return false, DenyImmunityUnknown
		}
		if isFleet {
			auditRefusal(ctx, deps, event, action, targetID, "fleet", false)
			replyDeny(ctx, deps, event, locale.T(lang, "cmd.mod_target_protected_fleet"))
			return false, DenyProtectedFleet
		}
	}
	return true, DenyNone
}

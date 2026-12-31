package cmdhandler

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// handleWarn adds a warn to DB, checks threshold, and auto-bans if exceeded.
func (h *Handler) handleWarn(ctx context.Context, event models.CommandEvent, targetID int64) error {
	// Immunity gate BEFORE the counter moves (fix-COURT.md §1.2): an
	// immune target's warn count must never climb toward escalation.
	// The engine/legacy callers gate too; this is the last line for
	// any other caller.
	if proceed, kind, unknown := h.gatePunitiveTarget(ctx, event.ChatID, event.UserID, targetID, string(models.ActionWarn), producerWarn); !proceed {
		reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage,
			Reason: immunityRefusalText(h.langFor(ctx, event.ChatID), kind, unknown)}
		h.publishBestEffort(ctx, reply.ActionSubject(), reply)
		return nil
	}
	reason := event.Args
	if reason == "" {
		reason = "warned by admin"
	}

	warnCount, err := h.pg.AddWarn(ctx, event.ChatID, targetID, event.UserID, reason)
	if err != nil {
		return fmt.Errorf("AddWarn: %w", err)
	}

	// Group warn limit, language, and what happens at the limit. The
	// escalation defaults to a mute — never a ban (2026-08-22 user
	// request); see groupsettings.EffectiveWarnLimitAction.
	warnLimit := 3
	lang := locale.DefaultLang
	escalation, escalationSecs := models.PolicyActionMute, int(groupsettings.DefaultWarnLimitDurationSecs)
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		warnLimit = snap.Settings.WarnLimit
		lang = locale.Lang(snap.Settings.Language)
		escalation, escalationSecs = snap.Settings.EffectiveWarnLimitAction()
	}

	if warnCount >= int64(warnLimit) {
		// Warn limit reached. What happens now is the group's choice, and
		// it is a mute unless its admins configured otherwise — this used
		// to be an unconditional ban with no way to opt out.
		action, ok := escalation.ToActionType()
		if !ok {
			// A delete-only/warn escalation restricts nobody; the warn
			// itself is already recorded above.
			h.log.Info("warn limit reached — escalation is non-restricting",
				logger.Int64("user_id", targetID), logger.Int64("group_id", event.ChatID),
				logger.String("escalation", string(escalation)))
		} else if isFleet, checkErr := h.isFleetAccountCached(ctx, targetID); checkErr != nil {
			// Unknown fleet standing: fail-closed, no escalation.
			h.log.Warn("warn limit reached — escalation refused, fleet check failed (fail-closed)",
				logger.Error(checkErr), logger.Int64("target_id", targetID), logger.Int64("group_id", event.ChatID))
			h.auditRefusal(ctx, event.ChatID, event.UserID, targetID, string(escalation), producerWarn, "", true)
		} else if isFleet {
			// Defense in depth (2026-09-03, found by a live test): the warn
			// COMMAND now refuses a fleet target up front
			// (commandengine/executor's ExecuteWarn), but escalation is the
			// point where a warn actually becomes a mute/ban/kick at
			// Telegram, and handleWarn is reachable from more than that one
			// command path. Refusing here too means no counter, however it
			// got incremented, can ever restrict one of this fleet's own
			// accounts. Fail-open on a lookup error, matching every other
			// fleet check in this package.
			h.log.Warn("warn limit reached — escalation refused, target is a fleet account",
				logger.Int64("user_id", targetID),
				logger.Int64("group_id", event.ChatID),
				logger.Int64("warn_count", warnCount),
				logger.String("escalation", string(escalation)),
			)
		} else {
			h.log.Warn("warn limit reached — escalating",
				logger.Int64("user_id", targetID),
				logger.Int64("group_id", event.ChatID),
				logger.Int64("warn_count", warnCount),
				logger.String("escalation", string(escalation)),
			)
			req := models.ActionRequest{
				GroupID: event.ChatID,
				UserID:  targetID,
				Action:  action,
				Reason:  fmt.Sprintf("warn limit %d/%d reached", warnCount, warnLimit),
				ActorID: event.UserID, Producer: producerWarn, AuthorID: targetID, DecisionID: fmt.Sprintf("cmd:%d:%d:warn", event.ChatID, event.MessageID),
			}
			if action == models.ActionMute {
				req.Duration = escalationSecs
			}
			// The confirmation rides on the action itself, so it is sent
			// only after the action actually lands (see modconfirm.go).
			req.ConfirmText = h.modActionConfirmText(ctx, event, action, targetID, req.Duration)
			h.publishBestEffort(ctx, req.ActionSubject(), req)
		}
	} else {
		// Send warning message in group
		req := models.ActionRequest{
			GroupID:   event.ChatID,
			UserID:    targetID,
			MessageID: event.MessageID,
			Action:    models.ActionWarn,
			Reason:    locale.T(lang, "cmd.warn_notice", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)), warnCount, warnLimit, reason),
			ActorID:   event.UserID, Producer: producerWarn, AuthorID: targetID,
		}
		h.publishBestEffort(ctx, req.ActionSubject(), req)
	}

	if err := h.writeAudit(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: targetID,
		ActorID:  event.UserID,
		Action:   "warn",
		Reason:   reason,
		Metadata: map[string]any{"warn_count": warnCount, "warn_limit": warnLimit, "escalation": string(escalation), "producer": producerWarn},
	}); err != nil {
		// Never swallowed: the caller Naks instead of Acking a warn
		// whose audit row did not land.
		h.log.Error("warn: audit write failed", logger.Error(err))
		return fmt.Errorf("warn audit: %w", err)
	}

	return nil
}

package eventsmanager

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// helperAdminTitle is the fallback custom admin title stamped on a userbot
// account auto-promoted via handleUserbotJoin below (2026-08-31 explicit
// user request: "تگ helper تغییر بده"). The user typed this exact English
// word — a Telegram custom admin title is one flat string shown identically
// to every viewer regardless of their own language, so there is no fa/en
// split to make here, unlike an ordinary locale.T string.
//
// Now only the FALLBACK: an account's own stored tag
// (pgstore.GetFleetAccountTag, bots.custom_title) is tried first — set via
// "/userbotlogin type <uuid> <name>" — and this constant is used only when
// no tag has been stored for the joining account, which keeps today's one
// "helper" account working identically without requiring a backfill.
const helperAdminTitle = "Helper"

// handleUserbotJoin is handleJoin's diversion (manager.go, gated by
// pgstore.IsUserbotAccount) for a userbot account — one of this project's
// own services/userbot-pool real MTProto accounts — joining a group. It is
// this project's own infrastructure, not a real member, so none of the
// ordinary human-join machinery (global/tabchi blacklist checks, profile-
// link/honeypot sybil evidence, welcome message, captcha/forced-join/
// forced-add gates) applies to it — see the call site's own comment for
// why each of those must never run for this event.
//
// This complements, rather than replaces, the separate, manually-triggered
// /installhelper command (services/command-handler/cmdhandler/
// installhelper.go): that command actively invites a userbot account into
// a group and promotes it on demand, while this is the passive counterpart
// — recognizing a userbot account that ended up in a group by any other
// means (added by an admin, joined via invite link, etc.) and promoting it
// the moment it arrives, with no admin action required, whenever this
// fleet's own Bot-API bot already has the rights to do so.
func (m *Manager) handleUserbotJoin(ctx context.Context, event models.ChatActionEvent) {
	m.log.Info("userbot account joined group",
		logger.Int64("user_id", event.UserID),
		logger.Int64("group_id", event.ChatID),
	)

	canPromote, err := m.botCanPromoteHere(ctx, event.ChatID)
	if err != nil {
		// Fails soft like installhelper.go's own identical check: an
		// unknown promote-rights fact is treated the same as "no rights
		// here yet" — no promote attempt, no notification, just a log line
		// for operators (see the "no dedicated notification mechanism"
		// reasoning below).
		m.log.Warn("userbot join: checking this bot's own promote rights failed",
			logger.Error(err), logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		return
	}
	if !canPromote {
		// Soft case (explicit scope): a passive auto-detect with no promote
		// rights available must never spam anyone — /installhelper already
		// exists as the deliberate, manual trigger for an admin who wants
		// this done regardless. Info level only, for operators to notice.
		m.log.Info("userbot joined group but bot lacks promote rights — needs manual promotion",
			logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		return
	}

	// Generalized custom tag (see helperAdminTitle's own doc comment): a
	// per-account stored tag wins when set, otherwise fall back to the
	// hardcoded "Helper" that already worked for today's one account. A
	// lookup failure is treated the same as "no tag set" — best-effort,
	// same fail-soft posture as botCanPromoteHere above, since a promote
	// with the wrong title is far better than skipping the promote entirely.
	title := helperAdminTitle
	if tag, found, err := m.pg.GetFleetAccountTag(ctx, event.UserID); err != nil {
		m.log.Warn("userbot join: looking up stored custom tag failed — using default",
			logger.Error(err), logger.Int64("user_id", event.UserID))
	} else if found {
		title = tag
	}

	// Same async ActionPromote path /promote and /installhelper already
	// publish — no BotID pin, so action-worker picks any candidate bot
	// present in the group, exactly like every other moderation action
	// this project publishes (see installhelper.go's identical comment).
	req := models.ActionRequest{
		GroupID:     event.ChatID,
		UserID:      event.UserID,
		Action:      models.ActionPromote,
		CustomTitle: title,
		Reason:      "userbot account auto-detected on join",
	}
	m.emit(ctx, req.ActionSubject(), req)
}

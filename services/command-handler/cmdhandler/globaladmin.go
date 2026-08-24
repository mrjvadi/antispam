// Package cmdhandler's globaladmin.go: /superpanel's "apply this
// everywhere" commands — at the user's request ("بن سراسری و لقب سراسری و
// چیزای دیگه"), the same handful of per-group admin actions (/ban, /unban,
// /mute, /unmute, /exempt) plus /settitle, fanned out across every group
// the bot manages (groupsettings.ListAllGroupIDs) instead of the one group
// a command was typed in. DM-only, gated on isSuperAdmin (root or
// DB-granted — unlike /addsuperadmin, any current super admin may use
// these, not just the root tier), never a group-message context at all.
//
// Ban/unban/mute/unmute reuse the exact same models.ActionRequest shape
// and Action constants the single-group commands already publish
// (handler.go's mapCommandToAction) — just one ActionRequest per group
// instead of one, each still going through action-worker's normal
// per-group candidate-bot selection (no BotID pin needed, same as the
// single-group case). Exempt/title have no Telegram action at all — they
// go straight to mongostore, once per group.
package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// globalCommandPreamble resolves the DM bot id and confirms the caller is
// any super admin (root or DB) — the common gate every /global* command
// needs before parsing its own target/args. ok is false when the command
// should stop: either silently (no BotLabel — not a real DM invocation,
// see handleSuperPanelCommand's identical reasoning) or after already
// publishing a "no permission" reply.
func (h *Handler) globalCommandPreamble(ctx context.Context, event models.CommandEvent) (botID int64, lang locale.Lang, ok bool) {
	botID, has := resolveBotIDFromLabel(event.BotLabel)
	if !has {
		return 0, "", false
	}
	lang = locale.DefaultLang

	allowed, err := h.isSuperAdmin(ctx, event.UserID)
	if err != nil {
		h.log.Warn("global command: admin check failed", logger.Error(err))
		return 0, "", false
	}
	if !allowed {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_no_permission"))
		return 0, "", false
	}
	return botID, lang, true
}

// replyDM sends a plain text message back to the DM the command arrived
// on — the shared shape every /global* and /superpanel command reply uses.
func (h *Handler) replyDM(ctx context.Context, chatID, botID int64, text string) {
	reply := models.ActionRequest{GroupID: chatID, Action: models.ActionSendMessage, Reason: text, BotID: botID}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)
}

// parseGlobalTargetArgs splits "<user_id> [rest...]" — every /global*
// command's argument shape — into the numeric target and whatever
// follows (a reason, a mute duration, or a title's text; empty when
// nothing follows). ok is false when the first token isn't a positive
// integer at all.
func parseGlobalTargetArgs(args string) (targetID int64, rest string, ok bool) {
	args = strings.TrimSpace(args)
	if args == "" {
		return 0, "", false
	}
	first, tail, _ := strings.Cut(args, " ")
	id, err := commands.ParseInt(first, 10, 64)
	if err != nil || id <= 0 {
		return 0, "", false
	}
	return id, strings.TrimSpace(tail), true
}

// fanOutModerationAction publishes one ActionRequest per group the bot
// manages — the exact same Action/Reason/Duration shape a single-group
// command would publish for its own event.ChatID, just looped. Returns
// how many groups it fanned out to (0 on a listing failure, already
// logged by the caller's use of h.settings.ListAllGroupIDs).
func (h *Handler) fanOutModerationAction(ctx context.Context, action models.ActionType, targetID int64, duration int, reason string) int {
	groupIDs, err := h.settings.ListAllGroupIDs(ctx)
	if err != nil {
		h.log.Warn("global action: failed to list groups", logger.Error(err))
		return 0
	}
	for _, groupID := range groupIDs {
		req := models.ActionRequest{GroupID: groupID, UserID: targetID, Action: action, Reason: reason, Duration: duration}
		h.publishBestEffort(ctx, req.ActionSubject(), req)
	}
	return len(groupIDs)
}

func (h *Handler) handleGlobalBanCommand(ctx context.Context, event models.CommandEvent) {
	botID, lang, ok := h.globalCommandPreamble(ctx, event)
	if !ok {
		return
	}
	targetID, rest, ok := parseGlobalTargetArgs(event.Args)
	if !ok {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_global_usage"))
		return
	}
	reason := rest
	if reason == "" {
		reason = fmt.Sprintf("global ban by super-admin %d", event.UserID)
	}
	n := h.fanOutModerationAction(ctx, models.ActionBan, targetID, 0, reason)
	h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_globalban_done", locale.Mention(targetID, h.userLabel(ctx, 0, targetID)), n))
}

func (h *Handler) handleGlobalUnbanCommand(ctx context.Context, event models.CommandEvent) {
	botID, lang, ok := h.globalCommandPreamble(ctx, event)
	if !ok {
		return
	}
	targetID, _, ok := parseGlobalTargetArgs(event.Args)
	if !ok {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_global_usage"))
		return
	}
	n := h.fanOutModerationAction(ctx, models.ActionUnban, targetID, 0, fmt.Sprintf("global unban by super-admin %d", event.UserID))
	h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_globalunban_done", locale.Mention(targetID, h.userLabel(ctx, 0, targetID)), n))
}

func (h *Handler) handleGlobalMuteCommand(ctx context.Context, event models.CommandEvent) {
	botID, lang, ok := h.globalCommandPreamble(ctx, event)
	if !ok {
		return
	}
	targetID, rest, ok := parseGlobalTargetArgs(event.Args)
	if !ok {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_global_usage"))
		return
	}
	duration := parseDuration(rest)
	if duration == 0 {
		duration = 3600 // same default handler.go's single-group /mute falls back to
	}
	n := h.fanOutModerationAction(ctx, models.ActionMute, targetID, duration, fmt.Sprintf("global mute by super-admin %d", event.UserID))
	h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_globalmute_done", locale.Mention(targetID, h.userLabel(ctx, 0, targetID)), n))
}

func (h *Handler) handleGlobalUnmuteCommand(ctx context.Context, event models.CommandEvent) {
	botID, lang, ok := h.globalCommandPreamble(ctx, event)
	if !ok {
		return
	}
	targetID, _, ok := parseGlobalTargetArgs(event.Args)
	if !ok {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_global_usage"))
		return
	}
	// ActionUnlock is /unmute's own action too (handler.go's
	// mapCommandToAction) — Telegram has no dedicated "unmute" API call,
	// just restoring a chat member's normal permissions.
	n := h.fanOutModerationAction(ctx, models.ActionUnlock, targetID, 0, fmt.Sprintf("global unmute by super-admin %d", event.UserID))
	h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_globalunmute_done", locale.Mention(targetID, h.userLabel(ctx, 0, targetID)), n))
}

func (h *Handler) handleGlobalExemptCommand(ctx context.Context, event models.CommandEvent) {
	botID, lang, ok := h.globalCommandPreamble(ctx, event)
	if !ok {
		return
	}
	targetID, rest, ok := parseGlobalTargetArgs(event.Args)
	if !ok {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_global_usage"))
		return
	}
	groupIDs, err := h.settings.ListAllGroupIDs(ctx)
	if err != nil {
		h.log.Warn("global exempt: failed to list groups", logger.Error(err))
		return
	}
	for _, groupID := range groupIDs {
		if _, err := h.settings.AddExemption(ctx, groupID, targetID, event.UserID, rest); err != nil {
			h.log.Warn("global exempt: failed for group", logger.Int64("group_id", groupID), logger.Error(err))
		}
	}
	h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_globalexempt_done", locale.Mention(targetID, h.userLabel(ctx, 0, targetID)), len(groupIDs)))
}

func (h *Handler) handleGlobalTitleCommand(ctx context.Context, event models.CommandEvent) {
	botID, lang, ok := h.globalCommandPreamble(ctx, event)
	if !ok {
		return
	}
	targetID, title, ok := parseGlobalTargetArgs(event.Args)
	if !ok || title == "" {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_globaltitle_usage"))
		return
	}
	// One row, not a copy per group. See mongostore/globaltitles.go for
	// why the previous fan-out was wrong — chiefly that a group added
	// afterwards never received the title, so "global" silently meant
	// "every group that existed when you typed this".
	if h.mongo == nil {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_error"))
		return
	}
	if err := h.mongo.SetGlobalTitle(ctx, targetID, event.UserID, title); err != nil {
		h.log.Error("global title: failed to save", logger.Error(err), logger.Int64("user_id", targetID))
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_error"))
		return
	}
	h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_globaltitle_done",
		locale.Mention(targetID, h.userLabel(ctx, 0, targetID)), title))
}

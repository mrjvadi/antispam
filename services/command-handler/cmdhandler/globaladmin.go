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
	"sync"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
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

// maxGlobalBulkTargets bounds parseGlobalTargetIDs the same way every
// other bounded array in this project caps itself (see
// groupsettings.MaxAllowedUsernames's identical "سقف تعداد" reasoning) —
// generous for legitimate onboarding-a-team-of-mods use, not a real
// constraint.
const maxGlobalBulkTargets = 50

// parseGlobalTargetIDs is parseGlobalTargetArgs' bulk sibling (2026-08-26,
// "دستورات پنل اصلی میخوام خیلی کامل باشه" build-out, research item #9):
// a comma-separated id list as the first token — "/globalexempt
// 111,222,333 reason text" — exempts every id in one call instead of one
// admin at a time. A single id with no comma still parses identically to
// parseGlobalTargetArgs, so this is a strict superset, not a behavior
// change for existing single-target usage.
func parseGlobalTargetIDs(args string) (targetIDs []int64, rest string, ok bool) {
	args = strings.TrimSpace(args)
	if args == "" {
		return nil, "", false
	}
	first, tail, _ := strings.Cut(args, " ")
	parts := strings.Split(first, ",")
	if len(parts) > maxGlobalBulkTargets {
		return nil, "", false
	}
	ids := make([]int64, 0, len(parts))
	for _, p := range parts {
		id, err := commands.ParseInt(strings.TrimSpace(p), 10, 64)
		if err != nil || id <= 0 {
			return nil, "", false
		}
		ids = append(ids, id)
	}
	return ids, strings.TrimSpace(tail), true
}

// fanOutModerationAction publishes one ActionRequest per group the bot
// manages, through fanOutChecked (immunity.go): a punitive action is
// gated by EACH destination group's own immunity, every request
// carries ActorID/Producer/AuthorID, and the result counts succeeded /
// refused / failed — never attempts. A listing failure is reported as
// all-failed with Total 0 and the error, so the caller cannot reply a
// fake "done in 0 groups".
func (h *Handler) fanOutModerationAction(ctx context.Context, event models.CommandEvent, action models.ActionType, targetID, actorID int64, duration int, reason string, punitive bool) (fanoutResult, error) {
	groupIDs, err := h.settings.ListAllGroupIDs(ctx)
	if err != nil {
		h.log.Warn("global action: failed to list groups", logger.Error(err))
		return fanoutResult{}, err
	}
	decisionID := fmt.Sprintf("cmd:%d:%d:%s", event.ChatID, event.MessageID, event.Command)
	return h.fanOutChecked(ctx, groupIDs, action, targetID, actorID, duration, reason, producerGlobal, decisionID, punitive), nil
}

// replyGlobalFanout sends the honest fan-out reply: the existing
// done-text with the SUCCEEDED count, plus the succeeded/refused/
// failed summary, plus an audit-failure note when the mother audit
// row did not land.
func (h *Handler) replyGlobalFanout(ctx context.Context, event models.CommandEvent, botID int64, lang locale.Lang, doneText string, res fanoutResult, auditErr error) {
	text := doneText + "\n" + fanoutSummaryText(lang, res)
	if auditErr != nil {
		if lang == locale.En {
			text += "\nWarning: the audit record for this action could not be written."
		} else {
			text += "\nهشدار: رکورد حسابرسی این اقدام نوشته نشد."
		}
	}
	h.replyDM(ctx, event.ChatID, botID, text)
}

// refuseIfFleetAccount is /globalban's and /globalmute's own guard against
// targeting one of this fleet's own accounts (pgstore.IsFleetAccount — a
// userbot account or one of this fleet's own Bot-API bots) — same reasoning
// as handler.go's identical check ahead of its own single-group harmful
// actions: refuse before ever publishing anything, not after. Returns true
// (and has already replied) when the command must stop here.
func (h *Handler) refuseIfFleetAccount(ctx context.Context, chatID, botID int64, lang locale.Lang, targetID int64) bool {
	isFleet, err := h.isFleetAccountCached(ctx, targetID)
	if err != nil {
		// Fail-closed: unknown standing never fans out a punishment.
		h.log.Warn("global action: fleet-account target check failed — refusing (fail-closed)", logger.Error(err), logger.Int64("target_id", targetID))
		h.replyDM(ctx, chatID, botID, immunityRefusalText(lang, "", true))
		return true
	}
	if !isFleet {
		return false
	}
	h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.mod_target_protected_fleet"))
	return true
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
	if h.refuseIfFleetAccount(ctx, event.ChatID, botID, lang, targetID) {
		return
	}
	reason := rest
	if reason == "" {
		reason = fmt.Sprintf("global ban by super-admin %d", event.UserID)
	}
	// Fan out FIRST, gated by each destination group's own immunity
	// (fix-COURT.md §1.2: fan-out never crosses destination immunity).
	// The durable blacklist row is written only when at least one
	// group actually accepted the ban: registering a target who was
	// refused everywhere (e.g. VIP/admin in every group) would punish
	// them in future groups where they may hold immunity the fan-out
	// never checked. Future-group enforcement must still gate on that
	// group's immunity at join/message time (dispatcher/events side).
	res, err := h.fanOutModerationAction(ctx, event, models.ActionBan, targetID, event.UserID, 0, reason, true)
	if err != nil {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_error"))
		return
	}
	blacklistNote := ""
	if res.Succeeded > 0 {
		if err := h.pg.AddToBlacklist(ctx, targetID, event.UserID, reason, "", nil); err != nil {
			h.log.Warn("global ban: failed to add to blacklist", logger.Error(err), logger.Int64("user_id", targetID))
			blacklistNote = "blacklist_write_failed"
		}
		if h.redis != nil {
			if err := h.redis.ClearBlacklistCache(ctx, targetID); err != nil {
				h.log.Warn("global ban: failed to invalidate blacklist cache", logger.Error(err), logger.Int64("user_id", targetID))
			}
		}
	}
	auditErr := h.auditFanout(ctx, event.ChatID, event.UserID, targetID, "global_ban", producerGlobal, reason+blacklistNote, res)
	h.replyGlobalFanout(ctx, event, botID, lang,
		locale.T(lang, "cmd.superpanel_globalban_done", locale.Mention(targetID, h.userLabel(ctx, 0, targetID)), res.Succeeded), res, auditErr)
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
	// Remove from the durable global blacklist BEFORE fanning out — mirrors
	// handleGlobalBanCommand's own AddToBlacklist call exactly (register/
	// deregister before fan-out, not gated on fan-out success). Found
	// missing entirely 2026-08-28 (same investigation as global-ban's own
	// blacklist-write fix): this command only ever fanned out a per-group
	// ActionUnban — it never touched pgstore's blacklist table, so a
	// globally-unbanned user kept getting caught by isBlacklisted's
	// join-time (manager.go) and message-time (dispatcher/blacklist.go)
	// checks on their very next join or message, in every group, forever.
	if err := h.pg.RemoveFromBlacklist(ctx, targetID); err != nil {
		h.log.Warn("global unban: failed to remove from blacklist", logger.Error(err), logger.Int64("user_id", targetID))
	}
	// Invalidate the Redis cache-aside result immediately, same reasoning
	// as handleGlobalBanCommand's own ClearBlacklistCache call — without
	// this, a user with a warm "blacklisted" cache entry from just before
	// this unban would keep getting caught for up to 30 more minutes even
	// though the Postgres row is already gone.
	if h.redis != nil {
		if err := h.redis.ClearBlacklistCache(ctx, targetID); err != nil {
			h.log.Warn("global unban: failed to invalidate blacklist cache", logger.Error(err), logger.Int64("user_id", targetID))
		}
	}
	res, err := h.fanOutModerationAction(ctx, event, models.ActionUnban, targetID, event.UserID, 0, fmt.Sprintf("global unban by super-admin %d", event.UserID), false)
	if err != nil {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_error"))
		return
	}
	auditErr := h.auditFanout(ctx, event.ChatID, event.UserID, targetID, "global_unban", producerGlobal, "global unban", res)
	h.replyGlobalFanout(ctx, event, botID, lang,
		locale.T(lang, "cmd.superpanel_globalunban_done", locale.Mention(targetID, h.userLabel(ctx, 0, targetID)), res.Succeeded), res, auditErr)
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
	if h.refuseIfFleetAccount(ctx, event.ChatID, botID, lang, targetID) {
		return
	}
	// Found live 2026-09-06 (same bug as the now-fixed single-group /mute):
	// an explicit "0" or negative duration is indistinguishable from "none
	// given" once parseDuration returns it, and the very next line used to
	// default THAT straight into a real 1-hour mute — fleet-wide, across
	// every group this bot manages, from a typo. Reject it outright instead.
	if explicitNonPositiveDuration(rest) {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.invalid_duration"))
		return
	}
	duration := parseDuration(rest)
	if duration == 0 {
		duration = 3600 // no duration given at all — same default handler.go's single-group /mute used to fall back to
	}
	res, err := h.fanOutModerationAction(ctx, event, models.ActionMute, targetID, event.UserID, duration, fmt.Sprintf("global mute by super-admin %d", event.UserID), true)
	if err != nil {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_error"))
		return
	}
	auditErr := h.auditFanout(ctx, event.ChatID, event.UserID, targetID, "global_mute", producerGlobal, "global mute", res)
	h.replyGlobalFanout(ctx, event, botID, lang,
		locale.T(lang, "cmd.superpanel_globalmute_done", locale.Mention(targetID, h.userLabel(ctx, 0, targetID)), res.Succeeded), res, auditErr)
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
	res, err := h.fanOutModerationAction(ctx, event, models.ActionUnlock, targetID, event.UserID, 0, fmt.Sprintf("global unmute by super-admin %d", event.UserID), false)
	if err != nil {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_error"))
		return
	}
	auditErr := h.auditFanout(ctx, event.ChatID, event.UserID, targetID, "global_unmute", producerGlobal, "global unmute", res)
	h.replyGlobalFanout(ctx, event, botID, lang,
		locale.T(lang, "cmd.superpanel_globalunmute_done", locale.Mention(targetID, h.userLabel(ctx, 0, targetID)), res.Succeeded), res, auditErr)
}

func (h *Handler) handleGlobalExemptCommand(ctx context.Context, event models.CommandEvent) {
	botID, lang, ok := h.globalCommandPreamble(ctx, event)
	if !ok {
		return
	}
	targetIDs, rest, ok := parseGlobalTargetIDs(event.Args)
	if !ok {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_global_usage"))
		return
	}
	groupIDs, err := h.settings.ListAllGroupIDs(ctx)
	if err != nil {
		h.log.Warn("global exempt: failed to list groups", logger.Error(err))
		return
	}
	// Parallel across GROUPS, sequential across targets within each group —
	// and that nesting is load-bearing, not incidental. AddExemption is a
	// groupsettings.UpdateSettings call, i.e. a read-modify-write of that
	// one group's settings document, so two goroutines exempting two
	// different users in the SAME group would race and silently lose one of
	// the two exemptions. Different groups are different documents and
	// never conflict, which is exactly the axis parallelised here. The
	// loops were nested the other way round before (targets outer, groups
	// inner); swapping them changes only the order the writes are issued
	// in, never the final state or the reply below, since every
	// (group, target) write is independent of every other.
	//
	// The win: this used to be up to maxGlobalBulkTargets (50) × every
	// group in the fleet strictly-sequential datastore round trips on one
	// JetStream processing slot, which passes CMD_ACK_WAIT long before it
	// finishes and gets the whole command redelivered mid-fan-out.
	var mu sync.Mutex
	succeeded, failed := 0, 0
	parallelDo(len(groupIDs), storeFanoutConcurrency, func(i int) {
		groupID := groupIDs[i]
		for _, targetID := range targetIDs {
			_, err := h.settings.AddExemption(ctx, groupID, targetID, event.UserID, rest)
			mu.Lock()
			if err != nil {
				failed++
				h.log.Warn("global exempt: failed for group", logger.Int64("group_id", groupID), logger.Error(err))
			} else {
				succeeded++
			}
			mu.Unlock()
		}
	})
	res := fanoutResult{Succeeded: succeeded, Failed: failed, Total: len(groupIDs) * len(targetIDs)}
	auditErr := h.auditFanout(ctx, event.ChatID, event.UserID, targetIDs[0], "global_exempt", producerGlobal, rest, res)
	if len(targetIDs) == 1 {
		h.replyGlobalFanout(ctx, event, botID, lang,
			locale.T(lang, "cmd.superpanel_globalexempt_done", locale.Mention(targetIDs[0], h.userLabel(ctx, 0, targetIDs[0])), succeeded), res, auditErr)
		return
	}
	h.replyGlobalFanout(ctx, event, botID, lang,
		locale.T(lang, "cmd.superpanel_globalexempt_bulk_done", len(targetIDs), succeeded), res, auditErr)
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
	if h.redis != nil {
		// globalTitle (titles.go) caches GetGlobalTitle for up to
		// globalTitleCacheTTL; invalidate here so /info and /id show the
		// new title immediately instead of a stale one for the rest of
		// that window.
		if err := h.redis.ClearGlobalTitleCache(ctx, targetID); err != nil {
			h.log.Warn("global title: clear cache failed", logger.Error(err), logger.Int64("user_id", targetID))
		}
	}
	h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_globaltitle_done",
		locale.Mention(targetID, h.userLabel(ctx, 0, targetID)), title))
}

// handleGlobalUnexemptCommand is /globalexempt's exact inverse: removes a
// user from every group's exemption list rather than adding one. Same
// scope (groupsettings.ListAllGroupIDs, one write per group) and the
// same super-admin gate.
func (h *Handler) handleGlobalUnexemptCommand(ctx context.Context, event models.CommandEvent) {
	botID, lang, ok := h.globalCommandPreamble(ctx, event)
	if !ok {
		return
	}
	targetID, _, ok := parseGlobalTargetArgs(event.Args)
	if !ok {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_global_usage"))
		return
	}
	groupIDs, err := h.settings.ListAllGroupIDs(ctx)
	if err != nil {
		h.log.Warn("global unexempt: failed to list groups", logger.Error(err))
		return
	}
	// One write per group, fanned out concurrently — same reasoning as
	// handleGlobalExemptCommand's own loop above, and safe for the same
	// reason: each iteration read-modify-writes a different group's own
	// settings document, so no two goroutines ever touch the same one.
	var mu sync.Mutex
	succeeded, failed := 0, 0
	parallelDo(len(groupIDs), storeFanoutConcurrency, func(i int) {
		groupID := groupIDs[i]
		_, err := h.settings.RemoveExemption(ctx, groupID, targetID)
		mu.Lock()
		if err != nil {
			failed++
			h.log.Warn("global unexempt: failed for group", logger.Int64("group_id", groupID), logger.Error(err))
		} else {
			succeeded++
		}
		mu.Unlock()
	})
	res := fanoutResult{Succeeded: succeeded, Failed: failed, Total: len(groupIDs)}
	auditErr := h.auditFanout(ctx, event.ChatID, event.UserID, targetID, "global_unexempt", producerGlobal, "global unexempt", res)
	h.replyGlobalFanout(ctx, event, botID, lang,
		locale.T(lang, "cmd.superpanel_globalunexempt_done", locale.Mention(targetID, h.userLabel(ctx, 0, targetID)), succeeded), res, auditErr)
}

// handleGlobalBroadcastCommand posts event.Args verbatim to every group the
// bot manages — the fan-out shape of fanOutModerationAction, but publishing
// models.ActionSendMessage (a plain send) instead of a moderation action.
// Same super-admin gate (root or DB) as the rest of this file.
func (h *Handler) handleGlobalBroadcastCommand(ctx context.Context, event models.CommandEvent) {
	botID, lang, ok := h.globalCommandPreamble(ctx, event)
	if !ok {
		return
	}
	text := strings.TrimSpace(event.Args)
	if text == "" {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_globalbroadcast_usage"))
		return
	}
	groupIDs, err := h.settings.ListAllGroupIDs(ctx)
	if err != nil {
		h.log.Warn("global broadcast: failed to list groups", logger.Error(err))
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_error"))
		return
	}
	for _, groupID := range groupIDs {
		req := models.ActionRequest{GroupID: groupID, Action: models.ActionSendMessage, Reason: text}
		h.publishBestEffort(ctx, req.ActionSubject(), req)
	}
	h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_globalbroadcast_done", len(groupIDs)))
}

// handleGlobalPauseCommand flips the fleet-wide automation pause flag on
// (shared/pgstore/systemflags.go) — action-worker skips every AUTOMATED
// action (RuleName != "") while it's set, but a human admin's own /ban,
// /warn, etc. (RuleName == "") keep working exactly as before. Root tier
// ONLY: deliberately stricter than the DB-granted isSuperAdmin gate every
// other /global* command uses, since this silences moderation fleet-wide.
func (h *Handler) handleGlobalPauseCommand(ctx context.Context, event models.CommandEvent) {
	botID, has := resolveBotIDFromLabel(event.BotLabel)
	if !has {
		return
	}
	lang := locale.DefaultLang
	if !h.isRootSuperAdmin(event.UserID) {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_no_permission"))
		return
	}
	if h.pg == nil {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_error"))
		return
	}
	if err := h.pg.SetSystemFlag(ctx, pgstore.FlagGlobalAutomationPause, true, event.UserID); err != nil {
		h.log.Error("global pause: failed to set flag", logger.Error(err))
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_error"))
		return
	}
	// action-worker's per-instance reads all go through a shared Redis
	// cache-aside (shared/redisstore's System Flag cache) — invalidate it
	// so every instance's very next automated action sees the pause
	// immediately instead of up to systemFlagCacheTTL later.
	if h.redis != nil {
		if err := h.redis.ClearSystemFlagCache(ctx, pgstore.FlagGlobalAutomationPause); err != nil {
			h.log.Warn("global pause: cache invalidation failed", logger.Error(err))
		}
	}
	h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_globalpause_done"))
}

// handleGlobalResumeCommand is /globalpause's exact inverse. Same root-tier
// gate.
func (h *Handler) handleGlobalResumeCommand(ctx context.Context, event models.CommandEvent) {
	botID, has := resolveBotIDFromLabel(event.BotLabel)
	if !has {
		return
	}
	lang := locale.DefaultLang
	if !h.isRootSuperAdmin(event.UserID) {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_no_permission"))
		return
	}
	if h.pg == nil {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_error"))
		return
	}
	if err := h.pg.SetSystemFlag(ctx, pgstore.FlagGlobalAutomationPause, false, event.UserID); err != nil {
		h.log.Error("global resume: failed to clear flag", logger.Error(err))
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_error"))
		return
	}
	// Same reasoning as handleGlobalPauseCommand above: make the resume
	// visible to every action-worker instance's cache immediately.
	if h.redis != nil {
		if err := h.redis.ClearSystemFlagCache(ctx, pgstore.FlagGlobalAutomationPause); err != nil {
			h.log.Warn("global resume: cache invalidation failed", logger.Error(err))
		}
	}
	h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_globalresume_done"))
}

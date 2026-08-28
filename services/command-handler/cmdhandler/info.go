package cmdhandler

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// handleInfoCommand replies with a target user's moderation status in this
// group (admin?, rolling 30-day warn count). Unlike every other command it's
// read-only — no ActionRequest is published against the target — and unlike
// resolveTarget's normal behavior, no reply/@username/id defaults to the
// sender asking about themselves rather than an error, since "what's my own
// status" is the natural zero-argument use.
func (h *Handler) handleInfoCommand(ctx context.Context, event models.CommandEvent) {
	targetID := event.UserID
	if event.TargetID != 0 || strings.TrimSpace(event.Args) != "" {
		resolved, err := h.resolveTarget(ctx, event)
		if err != nil {
			h.log.Warn("info: cannot resolve target", logger.Error(err), logger.Int64("group_id", event.ChatID))
			return
		}
		targetID = resolved
	}

	warnCount, err := h.pg.GetWarnCount(ctx, event.ChatID, targetID)
	if err != nil {
		h.log.Warn("info: warn count lookup failed", logger.Error(err))
	}

	addToday, addTotal, err := h.pg.GetMemberAddCounts(ctx, event.ChatID, targetID)
	if err != nil {
		h.log.Warn("info: member add count lookup failed", logger.Error(err))
	}

	rank := h.lookupRank(ctx, event.ChatID, targetID)

	lang := locale.DefaultLang
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		lang = locale.Lang(snap.Settings.Language)
	}

	// Root standing, then this group's own title, then a global one — see
	// resolveTitle. Reading Titles directly would show a group admin's
	// label over the bot owner's own standing, and would miss global
	// titles entirely now that they live in one place instead of being
	// copied into every group.
	title := locale.T(lang, "cmd.no_title")
	if t, found := h.resolveTitle(ctx, lang, event.ChatID, targetID); found {
		title = t
	}

	reply := models.ActionRequest{
		GroupID: event.ChatID,
		Action:  models.ActionSendMessage,
		Reason:  locale.TSafeHTML(lang, "cmd.info_card", targetID, rank, addToday, addTotal, warnCount, title, locale.Mention(targetID, "")),
	}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)

	cleanup := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}

// handleIdCommand is /id's full profile card — name, username, profile
// photo (sent as the reply itself), custom title, global-ban status, rank,
// and today's message/invite stats. Unlike /info, it hits Telegram's API
// directly (getChatMember + getUserProfilePhotos) rather than sticking to
// this service's own stores, since none of them know a user's name/photo.
func (h *Handler) handleIdCommand(ctx context.Context, event models.CommandEvent) {
	targetID := event.UserID
	if event.TargetID != 0 || strings.TrimSpace(event.Args) != "" {
		resolved, err := h.resolveTarget(ctx, event)
		if err != nil {
			h.log.Warn("id: cannot resolve target", logger.Error(err), logger.Int64("group_id", event.ChatID))
			return
		}
		targetID = resolved
	}

	warnCount, err := h.pg.GetWarnCount(ctx, event.ChatID, targetID)
	if err != nil {
		h.log.Warn("id: warn count lookup failed", logger.Error(err))
	}

	addToday, addTotal, err := h.pg.GetMemberAddCounts(ctx, event.ChatID, targetID)
	if err != nil {
		h.log.Warn("id: member add count lookup failed", logger.Error(err))
	}

	lang := locale.DefaultLang
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		lang = locale.Lang(snap.Settings.Language)
	}

	msgToday, msgRank, msgFound, err := h.redis.GetMessageRank(ctx, event.ChatID, targetID, time.Now().UTC().Format("2006-01-02"))
	if err != nil {
		h.log.Warn("id: message rank lookup failed", logger.Error(err))
	}
	msgRankLabel := locale.T(lang, "cmd.id_no_rank")
	if msgFound {
		msgRankLabel = messageRankLabel(lang, msgRank)
	}

	// Rank/name/username come from a live Telegram lookup (Redis-cached),
	// not this service's own admin registry — the registry only ever
	// learns of a promotion via an event, has no concept of "creator" at
	// all (so it can't distinguish owner from admin the way a direct API
	// call can), and doesn't know the user's name/username at all.
	rank := locale.T(lang, "cmd.id_rank_member")
	displayName := strconv.FormatInt(targetID, 10)
	usernameLabel := locale.T(lang, "cmd.id_username_none")
	if info, err := h.getChatMemberInfo(ctx, event.ChatID, targetID); err != nil {
		h.log.Warn("id: getChatMember failed — falling back to registry admin check", logger.Error(err))
		rank = h.lookupRank(ctx, event.ChatID, targetID)
	} else {
		switch info.Status {
		case "creator":
			rank = locale.T(lang, "cmd.id_rank_owner")
		case "administrator":
			rank = locale.T(lang, "cmd.id_rank_admin")
		}
		if name := strings.TrimSpace(info.FirstName + " " + info.LastName); name != "" {
			displayName = name
		}
		if info.Username != "" {
			usernameLabel = "@" + info.Username
		}
	}

	// Root standing, then this group's own title, then a global one — see
	// resolveTitle. Reading Titles directly would show a group admin's
	// label over the bot owner's own standing, and would miss global
	// titles entirely now that they live in one place instead of being
	// copied into every group.
	title := locale.T(lang, "cmd.id_no_title")
	if t, found := h.resolveTitle(ctx, lang, event.ChatID, targetID); found {
		title = t
	}

	photoFileID, photoCount, err := h.getUserProfilePhoto(ctx, targetID)
	if err != nil {
		h.log.Warn("id: profile photo lookup failed", logger.Error(err))
	}

	caption := locale.T(lang, "cmd.id_card",
		locale.Mention(targetID, displayName), targetID, usernameLabel, photoCount, title, rank,
		msgToday, msgRankLabel, addToday, addTotal, warnCount,
	)

	reply := models.ActionRequest{GroupID: event.ChatID, Reason: caption}
	if photoFileID != "" {
		reply.Action = models.ActionSendPhoto
		reply.PhotoFileID = photoFileID
	} else {
		reply.Action = models.ActionSendMessage
	}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)

	cleanup := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}

// renderChatStatus is handleChatStatusCommand's pure decision core —
// extracted specifically for direct unit testing without a live Mongo round
// trip, same "pure decision function + thin I/O wrapper" shape as
// action-worker's diffAdmins (plan 037) and dispatcher's
// policyOrDeleteActions (plan 032). status nil means action-worker's
// chat_status_sweep hasn't refreshed this group yet (either the sweep is
// disabled — CHAT_STATUS_SWEEP_ENABLED defaults false — or hasn't reached
// this group's rotation yet), distinct from a populated snapshot where
// every field is legitimately false/zero.
func renderChatStatus(lang locale.Lang, status *groupsettings.ChatStatus) string {
	if status == nil {
		return locale.T(lang, "cmd.chatstatus_none")
	}

	yesNo := func(b bool) string {
		if b {
			return locale.T(lang, "cmd.chatstatus_yes")
		}
		return locale.T(lang, "cmd.chatstatus_no")
	}

	slowMode := locale.T(lang, "cmd.chatstatus_off")
	if status.SlowModeDelay > 0 {
		slowMode = fmt.Sprintf(locale.TPlain(lang, "cmd.chatstatus_seconds"), status.SlowModeDelay)
	}

	boostCount := locale.T(lang, "cmd.chatstatus_off")
	if status.UnrestrictBoostCount > 0 {
		boostCount = strconv.Itoa(status.UnrestrictBoostCount)
	}

	updated := locale.T(lang, "cmd.chatstatus_unknown_time")
	if status.UpdatedAt > 0 {
		updated = formatGroupDateTime(lang, time.Unix(status.UpdatedAt, 0))
	}

	return locale.T(lang, "cmd.chatstatus_card",
		yesNo(status.JoinByRequest), yesNo(status.HasVisibleHistory), slowMode,
		yesNo(status.HasAggressiveAntiSpamEnabled), boostCount, updated)
}

// handleChatStatusCommand replies with this group's cached ChatFullInfo
// group-status snapshot (plan 050 / Plan 017 Phase B, sub-step 2) —
// join_by_request/has_visible_history/slow_mode_delay/has_aggressive_anti_
// spam_enabled/unrestrict_boost_count. Unlike /info and /id, this never
// calls Telegram directly: the data comes from groupsettings.Settings.
// ChatStatus, a snapshot action-worker's chat_status_sweep refreshes in the
// background — a live getChat call on every invocation would add an
// avoidable round-trip for data that changes rarely (see
// chatstatussweep.go's own reasoning). Read-only — no ActionRequest mutates
// anything — matching /info's "best-effort, never blocks on failure" shape
// exactly, including the same command-message cleanup.
func (h *Handler) handleChatStatusCommand(ctx context.Context, event models.CommandEvent) {
	lang := locale.DefaultLang
	var status *groupsettings.ChatStatus
	if snap, err := h.settings.Get(ctx, event.ChatID); err != nil {
		h.log.Warn("chatstatus: settings lookup failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
	} else {
		lang = locale.Lang(snap.Settings.Language)
		status = snap.Settings.ChatStatus
	}

	reply := models.ActionRequest{
		GroupID: event.ChatID,
		Action:  models.ActionSendMessage,
		Reason:  renderChatStatus(lang, status),
	}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)

	cleanup := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}

// lookupRank is the registry-only rank fallback (no "مالک"/creator concept,
// no live Telegram call) — used by /info always, and by /id only when its
// own live getChatMember lookup fails.
func (h *Handler) lookupRank(ctx context.Context, groupID, userID int64) string {
	lang := locale.DefaultLang
	if snap, err := h.settings.Get(ctx, groupID); err == nil {
		lang = locale.Lang(snap.Settings.Language)
		for _, a := range snap.Admins {
			if a.UserID == userID {
				return locale.T(lang, "cmd.id_rank_admin")
			}
		}
	}
	return locale.T(lang, "cmd.id_rank_member")
}

// messageRankLabel renders a 1-based daily message-count rank the same way
// DigiAnti does — medals for the top 3, plain ordinal after that.
func messageRankLabel(lang locale.Lang, rank int64) string {
	switch rank {
	case 1:
		return locale.T(lang, "cmd.id_rank_gold")
	case 2:
		return locale.T(lang, "cmd.id_rank_silver")
	case 3:
		return locale.T(lang, "cmd.id_rank_bronze")
	default:
		return locale.T(lang, "cmd.id_rank_nth", rank)
	}
}

// RenderChatStatus exposes renderChatStatus (plan 050) for tests.
func RenderChatStatus(lang locale.Lang, status *groupsettings.ChatStatus) string {
	return renderChatStatus(lang, status)
}

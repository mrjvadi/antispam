// Package cmdhandler's finduser.go: /finduser <user_id> — at the user's
// request ("کسایی که ادمین اصلی ربات هستن اگه روی یک کاربر بزنن پنل، اون
// پنل گروه‌های که داره رو بیاره بالا... برای پشتیبانی خیلی راحت میشه"), a
// support lookup that answers "which groups is this Telegram user relevant
// to" and hands the super admin the exact same superAdminGroupRow picker
// renderSuperAdminPicker uses — pressing a group opens its full panel
// (panelpv.go, isSuperAdmin-authorized) or its super-only settings
// (superToggles), same as browsing the full group list, just pre-filtered.
//
// Telegram never pushes a full member list, so "relevant to" is the union
// of four signals, each real but partial on its own:
//   - pgstore.GetGroupsForUser — the group_members registry (db/
//     migrations/010_group_members.sql), populated opportunistically by
//     dispatcher.recordGroupMember every time it sees a message/join from
//     that user in a group. The primary, most complete signal once a user
//     has been active at least once since this table started being
//     written — unlike the live getChatMember check below, it doesn't
//     depend on the bot being able to look the user up in that specific
//     group right now.
//   - live getChatMember status (currently a member/admin/creator/
//     restricted) — catches someone group_members hasn't recorded yet
//     (e.g. active before this table existed), bounded to
//     ListAllGroupIDs (dozens, not thousands; this is a manual support
//     action, not a hot path)
//   - groupsettings.GroupsForAdmin (registered as an admin somewhere)
//   - pgstore.GetAuditGroupsForUser (an admin action was ever taken
//     against them somewhere — catches someone already banned/kicked, who
//     a live getChatMember would otherwise miss)
package cmdhandler

import (
	"context"
	"slices"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// currentMemberStatuses are the getChatMember statuses that mean "actually
// in this group right now" — "left"/"kicked" are deliberately excluded
// (not a live membership signal; a "kicked" user is still caught via
// GetAuditGroupsForUser instead, since a kick/ban always writes an audit
// row in this project).
var currentMemberStatuses = map[string]bool{
	"creator": true, "administrator": true, "member": true, "restricted": true,
}

func (h *Handler) handleFindUserCommand(ctx context.Context, event models.CommandEvent) {
	botID, lang, ok := h.globalCommandPreamble(ctx, event)
	if !ok {
		return
	}
	targetID, _, ok := parseGlobalTargetArgs(event.Args)
	if !ok {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_global_usage"))
		return
	}

	text, markup := h.renderUserGroupsPicker(ctx, lang, targetID)
	send := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text, ReplyMarkup: markup, BotID: botID}
	h.publishBestEffort(ctx, send.ActionSubject(), send)
}

// renderUserGroupsPicker builds the same superAdminGroupRow picker
// renderSuperAdminPicker does, filtered down to groups where targetID is
// relevant by any of the four signals in this file's doc comment.
func (h *Handler) renderUserGroupsPicker(ctx context.Context, lang locale.Lang, targetID int64) (text, markup string) {
	relevant := map[int64]bool{}

	if h.pg != nil {
		if memberGroups, err := h.pg.GetGroupsForUser(ctx, targetID); err == nil {
			for _, g := range memberGroups {
				relevant[g] = true
			}
		}
		if auditGroups, err := h.pg.GetAuditGroupsForUser(ctx, targetID); err == nil {
			for _, g := range auditGroups {
				relevant[g] = true
			}
		}
	}
	if adminGroups, err := h.settings.GroupsForAdmin(ctx, targetID); err == nil {
		for _, g := range adminGroups {
			relevant[g] = true
		}
	}

	allGroups, err := h.settings.ListAllGroupIDs(ctx)
	if err != nil {
		h.log.Warn("finduser: failed to list groups", logger.Error(err))
	}
	// The live getChatMember fallback runs concurrently (parallelDo,
	// parallel.go) instead of one group after another. This walks every
	// group in the fleet that the three cheap signals above did not already
	// cover, so the old sequential loop cost that many Bot API calls
	// back-to-back on one JetStream processing slot — past CMD_ACK_WAIT
	// (30s) the message gets redelivered mid-scan. getChatMemberInfo is
	// Redis-cached, which softens the warm case but does nothing for the
	// cold one this command is normally run in.
	//
	// Each goroutine writes only its own index of member[], never the
	// shared `relevant` map — a map written from several goroutines is a
	// data race, not merely a fast loop. The map is then updated from this
	// goroutine alone, below.
	member := make([]bool, len(allGroups))
	parallelDo(len(allGroups), telegramFanoutConcurrency, func(i int) {
		if relevant[allGroups[i]] {
			return // already found via a cheaper signal — skip the live call
		}
		info, err := h.getChatMemberInfo(ctx, allGroups[i], targetID)
		member[i] = err == nil && currentMemberStatuses[info.Status]
	})
	for i, groupID := range allGroups {
		if member[i] {
			relevant[groupID] = true
		}
	}

	groupIDs := make([]int64, 0, len(relevant))
	for g := range relevant {
		groupIDs = append(groupIDs, g)
	}
	slices.Sort(groupIDs)

	shown := groupIDs
	if len(shown) > pvGroupPickerLimit {
		shown = shown[:pvGroupPickerLimit]
	}
	rows := make([][]inlineButton, 0, len(shown)+2)
	rows = append(rows, h.superAdminGroupRows(ctx, lang, shown)...)
	rows = append(rows, []inlineButton{{
		Text: locale.TPlain(lang, "cmd.superpanel_back_to_all_groups_btn"), CallbackData: superPanelPickRoute,
	}})
	rows = append(rows, []inlineButton{{
		Text: locale.TPlain(lang, "cmd.panel_close"), CallbackData: superPanelCloseRoute,
		Style: navButtonStyle("close"), IconCustomEmojiID: navButtonIconCustomEmojiID("close"),
	}})

	header := locale.T(lang, "cmd.superpanel_finduser_header", locale.Mention(targetID, h.userLabel(ctx, 0, targetID)))
	if len(groupIDs) == 0 {
		header = locale.T(lang, "cmd.superpanel_finduser_empty")
	}
	if summary := h.behaviorSummary(ctx, lang, targetID); summary != "" {
		header = summary + "\n\n" + header
	}
	return header, marshalKeyboard(rows)
}

// behaviorSummary backs plan 008 §7.4's "در /finduser خروجی یکپارچه ساخته
// شود: پروفایل global کاربر... بدون نمایش متن خام غیرضروری" — aggregate
// numbers only (risk/trust score, message/violation counts, most recent
// incidents), never raw message content. Empty string when the user has
// no behavior data yet (not an error — most users never trip a rule).
func (h *Handler) behaviorSummary(ctx context.Context, lang locale.Lang, userID int64) string {
	if h.pg == nil {
		return ""
	}
	profile, err := h.pg.GetUserBehaviorProfile(ctx, userID)
	if err != nil || profile == nil {
		return ""
	}
	summary := locale.T(lang, "cmd.finduser_behavior_summary",
		profile.GlobalRiskScore, profile.TotalMessages, profile.TotalViolations, profile.TotalGroupsSeen)

	incidents, err := h.pg.GetRecentIncidents(ctx, userID, 5)
	if err == nil && len(incidents) > 0 {
		lines := make([]string, 0, len(incidents))
		for _, inc := range incidents {
			lines = append(lines, locale.T(lang, "cmd.finduser_incident_line", inc.SignalType, inc.GroupID))
		}
		summary += "\n" + locale.T(lang, "cmd.finduser_behavior_incidents", strings.Join(lines, "\n"))
	}
	return summary
}

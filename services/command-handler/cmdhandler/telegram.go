package cmdhandler

import (
	"context"
	"encoding/json"
	"fmt"
	neturl "net/url"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/telegramapi"
)

// chatMemberCacheTTL bounds how stale /info's live-looked-up fields (rank,
// name, username) can be — short enough that a promote/demote or a name
// change shows up quickly, long enough that a burst of /info calls in one
// group doesn't turn into a burst of Telegram calls.
const chatMemberCacheTTL = 5 * time.Minute

// chatMemberInfo is the subset of Telegram's getChatMember response /info
// needs: the member's status in this specific chat, plus their user object
// (name/username don't vary per-chat, but getChatMember is the one call
// command-handler already has a reason to make, so it's fetched for free).
type chatMemberInfo struct {
	Status    string `json:"status"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

// getChatMemberInfo returns a user's live Telegram chat member info
// (status: "creator"/"administrator"/"member"/... plus name/username),
// Redis-cached — used by /info to show a user's real rank and display name
// without trusting this service's own (event-driven, sometimes-stale, and
// creator-blind) admin registry.
func (h *Handler) getChatMemberInfo(ctx context.Context, groupID, userID int64) (chatMemberInfo, error) {
	if h.redis != nil {
		if raw, found, err := h.redis.GetChatMemberRaw(ctx, groupID, userID); err == nil && found {
			var info chatMemberInfo
			if json.Unmarshal(raw, &info) == nil {
				return info, nil
			}
		}
	}

	if h.botToken == "" {
		return chatMemberInfo{}, fmt.Errorf("no bot token configured for getChatMember")
	}

	q := neturl.Values{}
	q.Set("chat_id", fmt.Sprintf("%d", groupID))
	q.Set("user_id", fmt.Sprintf("%d", userID))
	raw, err := telegramapi.FetchJSON(ctx, h.httpClient, h.telegramAPIBase(), h.botToken, "getChatMember", q, 0)
	if err != nil {
		return chatMemberInfo{}, err
	}

	var result struct {
		Status string `json:"status"`
		User   struct {
			FirstName string `json:"first_name"`
			LastName  string `json:"last_name"`
			Username  string `json:"username"`
		} `json:"user"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return chatMemberInfo{}, err
	}

	info := chatMemberInfo{
		Status:    result.Status,
		FirstName: result.User.FirstName,
		LastName:  result.User.LastName,
		Username:  result.User.Username,
	}
	if h.redis != nil {
		if cacheRaw, err := json.Marshal(info); err == nil {
			_ = h.redis.SetChatMemberRaw(ctx, groupID, userID, cacheRaw, chatMemberCacheTTL)
		}
	}
	return info, nil
}

// getUserProfilePhoto returns the file_id of a user's first (most recent)
// profile photo and their total profile-photo count — for /info's "تعداد
// تصاویر پروفایل" and the photo the reply is sent as. fileID is empty and
// count is 0 when the user has no profile photo (not an error).
func (h *Handler) getUserProfilePhoto(ctx context.Context, userID int64) (fileID string, count int, err error) {
	if h.botToken == "" {
		return "", 0, fmt.Errorf("no bot token configured for getUserProfilePhotos")
	}

	q := neturl.Values{}
	q.Set("user_id", fmt.Sprintf("%d", userID))
	q.Set("limit", "1")
	raw, err := telegramapi.FetchJSON(ctx, h.httpClient, h.telegramAPIBase(), h.botToken, "getUserProfilePhotos", q, 0)
	if err != nil {
		return "", 0, err
	}

	var result struct {
		TotalCount int `json:"total_count"`
		Photos     [][]struct {
			FileID string `json:"file_id"`
		} `json:"photos"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", 0, err
	}

	if len(result.Photos) == 0 || len(result.Photos[0]) == 0 {
		return "", result.TotalCount, nil
	}
	// Telegram returns each photo as several sizes, largest last.
	sizes := result.Photos[0]
	return sizes[len(sizes)-1].FileID, result.TotalCount, nil
}

// chatAdmin is one entry from getChatAdministrators — enough to render
// /setup's "مالک گروه" line, detect whether any delegated (non-creator,
// non-bot) admin exists yet, and (via UserID) build a tg://user mention —
// e.g. /report notifying every admin.
type chatAdmin struct {
	UserID int64
	Status string
	IsBot  bool
	Name   string
	// The 6 real Telegram admin rights (plan 081) — present only when
	// Status is "administrator" (see groupsettings.TelegramAdminRights'
	// own doc comment for the exact same fields, mirrored here since
	// command-handler and action-worker are separate Go modules with no
	// shared Telegram-response-parsing type). Used by /reloadadmins to
	// derive real permissions via groupsettings.PermissionsFromTelegramRights,
	// the same mapping plan 074 already built for the live promotion path.
	CanDeleteMessages  bool
	CanRestrictMembers bool
	CanPromoteMembers  bool
	CanChangeInfo      bool
	CanPinMessages     bool
	CanManageChat      bool
}

// getChatAdministrators returns every admin in a group (including the
// creator) — used at /setup time to find the owner's display name and
// whether any human admin besides the owner has been delegated yet, and by
// /reloadadmins (plan 081) to force an immediate permission resync.
func (h *Handler) getChatAdministrators(ctx context.Context, groupID int64) ([]chatAdmin, error) {
	if h.botToken == "" {
		return nil, fmt.Errorf("no bot token configured for getChatAdministrators")
	}

	q := neturl.Values{}
	q.Set("chat_id", fmt.Sprintf("%d", groupID))
	raw, err := telegramapi.FetchJSON(ctx, h.httpClient, h.telegramAPIBase(), h.botToken, "getChatAdministrators", q, 0)
	if err != nil {
		return nil, err
	}

	var result []struct {
		Status string `json:"status"`
		User   struct {
			ID        int64  `json:"id"`
			IsBot     bool   `json:"is_bot"`
			FirstName string `json:"first_name"`
			LastName  string `json:"last_name"`
		} `json:"user"`
		CanDeleteMessages  bool `json:"can_delete_messages"`
		CanRestrictMembers bool `json:"can_restrict_members"`
		CanPromoteMembers  bool `json:"can_promote_members"`
		CanChangeInfo      bool `json:"can_change_info"`
		CanPinMessages     bool `json:"can_pin_messages"`
		CanManageChat      bool `json:"can_manage_chat"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}

	admins := make([]chatAdmin, 0, len(result))
	for _, a := range result {
		name := strings.TrimSpace(a.User.FirstName + " " + a.User.LastName)
		admins = append(admins, chatAdmin{
			UserID: a.User.ID, Status: a.Status, IsBot: a.User.IsBot, Name: name,
			CanDeleteMessages:  a.CanDeleteMessages,
			CanRestrictMembers: a.CanRestrictMembers,
			CanPromoteMembers:  a.CanPromoteMembers,
			CanChangeInfo:      a.CanChangeInfo,
			CanPinMessages:     a.CanPinMessages,
			CanManageChat:      a.CanManageChat,
		})
	}
	return admins, nil
}

// chatPermissionsCacheTTL mirrors chatMemberCacheTTL's reasoning exactly —
// short enough that an admin who just changed the group's default
// permissions from Telegram's own UI sees it reflected soon, long enough
// that repeatedly opening «اختیارات گروه» doesn't turn into repeated
// getChat round trips.
const chatPermissionsCacheTTL = 5 * time.Minute

// getChatPermissions returns a group's live Telegram default chat
// permissions via getChat, Redis-cached — the fix for «اختیارات گروه»
// having no way to populate itself short of action-worker's
// chat_status_sweep (disabled by default) eventually reaching the group.
// Returns nil, nil when Telegram's response omits "permissions" entirely
// (a chat with no admin-configured restrictions) — not an error, callers
// fall back to whatever snapshot is already stored.
func (h *Handler) getChatPermissions(ctx context.Context, groupID int64) (*groupsettings.ChatPermissionsSnapshot, error) {
	// h.redis is nil in this package's zero-value-ish unit tests (see
	// panelredesign_test.go's own doc comment) — guarded the same way
	// h.botToken == "" already guards the no-token case just below.
	if h.redis != nil {
		if raw, found, err := h.redis.GetChatPermissionsRaw(ctx, groupID); err == nil && found {
			var snap groupsettings.ChatPermissionsSnapshot
			if json.Unmarshal(raw, &snap) == nil {
				return &snap, nil
			}
		}
	}

	if h.botToken == "" {
		return nil, fmt.Errorf("no bot token configured for getChat")
	}

	q := neturl.Values{}
	q.Set("chat_id", fmt.Sprintf("%d", groupID))
	raw, err := telegramapi.FetchJSON(ctx, h.httpClient, h.telegramAPIBase(), h.botToken, "getChat", q, 0)
	if err != nil {
		return nil, err
	}

	var result struct {
		Permissions *groupsettings.ChatPermissionsSnapshot `json:"permissions"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	if result.Permissions == nil {
		return nil, nil
	}
	if cacheRaw, err := json.Marshal(result.Permissions); err == nil {
		_ = h.redis.SetChatPermissionsRaw(ctx, groupID, cacheRaw, chatPermissionsCacheTTL)
	}
	return result.Permissions, nil
}

// getChatTitle returns a group's display title via a live getChat call —
// best-effort, used only to make لیست گروه‌ها (the private-chat panel's
// group picker, panelpv.go) readable instead of showing raw numeric ids.
// Any bot that's a member of the group can call this; h.botToken (any
// configured bot) is enough, same precedent as getChatAdministrators.
func (h *Handler) getChatTitle(ctx context.Context, groupID int64) (string, error) {
	if h.botToken == "" {
		return "", fmt.Errorf("no bot token configured for getChat")
	}

	q := neturl.Values{}
	q.Set("chat_id", fmt.Sprintf("%d", groupID))
	raw, err := telegramapi.FetchJSON(ctx, h.httpClient, h.telegramAPIBase(), h.botToken, "getChat", q, 0)
	if err != nil {
		return "", err
	}

	var result struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", err
	}
	return result.Title, nil
}

// getChatUsername returns a group's own public @username via a live
// getChat call ("" when the group has none — a private group, or a public
// one that hasn't set one) — same shape/precedent as getChatTitle just
// above. Used by /installhelper (2026-09-09) to decide whether the
// userbot should join via a plain username (client.JoinPublicUsername,
// services/userbot-pool's "join_username" op) instead of generating an
// invite link — see that op's own doc comment for why a public group's
// own username is preferred over an invite-hash link when one exists.
func (h *Handler) getChatUsername(ctx context.Context, groupID int64) (string, error) {
	if h.botToken == "" {
		return "", fmt.Errorf("no bot token configured for getChat")
	}

	q := neturl.Values{}
	q.Set("chat_id", fmt.Sprintf("%d", groupID))
	raw, err := telegramapi.FetchJSON(ctx, h.httpClient, h.telegramAPIBase(), h.botToken, "getChat", q, 0)
	if err != nil {
		return "", err
	}

	var result struct {
		Username string `json:"username"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", err
	}
	return result.Username, nil
}

// botNumericID returns this bot's own numeric Telegram id, resolved once
// via getMe and cached for the process lifetime — same shape and same
// justification as botUsername just above (a bot's id can never change
// while the process runs). Needed by verifyForcedJoinChannel, which has
// no other way to ask "is *this* bot an admin of that channel."
func (h *Handler) botNumericID(ctx context.Context) int64 {
	h.botIDOnce.Do(func() {
		if h.botToken == "" {
			return
		}
		raw, err := telegramapi.FetchJSON(ctx, h.httpClient, h.telegramAPIBase(), h.botToken, "getMe", nil, 0)
		if err != nil {
			h.log.Warn("getMe failed — /setforcedjoin's channel-access check will be skipped", logger.Error(err))
			return
		}
		var me struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal(raw, &me); err != nil {
			h.log.Warn("getMe response unparsable", logger.Error(err))
			return
		}
		h.botIDCache = me.ID
	})
	return h.botIDCache
}

// verifyForcedJoinChannel is /setforcedjoin's own pre-flight check — found
// live (2026-09-06) that the setter only ever validated the argument's
// FORMAT ("@username" or a numeric id), never that the channel actually
// exists or that this bot can even see it. The forced-join gate itself
// (events-manager's isChannelMember, forcedjoin.go) then has to call
// getChatMember on that same value for every single new group member from
// then on — since getChatMember on a channel requires the calling bot to
// be a member (in practice, an admin) there, a typo'd or inaccessible
// channel silently turned into a gate NO ONE could ever satisfy: every new
// member gets stuck behind "پیوستن به کانال" forever, with nothing in the
// group ever indicating why. Checking once, at set time, turns that into
// an immediate, actionable error instead of a slow-motion lockout
// discovered only when members start complaining.
func (h *Handler) verifyForcedJoinChannel(ctx context.Context, channel string) error {
	if h.botToken == "" {
		return nil // no token configured — nothing this check can do, fail open like every other lookup here
	}

	q := neturl.Values{}
	q.Set("chat_id", channel)
	if _, err := telegramapi.FetchJSON(ctx, h.httpClient, h.telegramAPIBase(), h.botToken, "getChat", q, 0); err != nil {
		return fmt.Errorf("channel not found or not accessible: %w", err)
	}

	botID := h.botNumericID(ctx)
	if botID == 0 {
		return nil // getMe itself failed — already logged, don't compound it with a second false negative
	}

	mq := neturl.Values{}
	mq.Set("chat_id", channel)
	mq.Set("user_id", fmt.Sprintf("%d", botID))
	raw, err := telegramapi.FetchJSON(ctx, h.httpClient, h.telegramAPIBase(), h.botToken, "getChatMember", mq, 0)
	if err != nil {
		return fmt.Errorf("bot is not a member of that channel: %w", err)
	}
	var member struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(raw, &member); err != nil {
		return fmt.Errorf("could not read bot's membership status: %w", err)
	}
	if member.Status != "administrator" && member.Status != "creator" {
		return fmt.Errorf("bot must be an admin of that channel to check membership there (currently: %s)", member.Status)
	}
	return nil
}

// createInviteLink calls Telegram's createChatInviteLink (plan 008 §8.8's
// /newlink) and returns the new link's URL. expireDate is a Unix
// timestamp (0 = never expires); memberLimit 0 means "no limit" (both
// omitted from the request when zero, matching the Bot API's own
// optional-field convention). Unlike every other Telegram-mutating action
// in this project, this one runs directly from command-handler instead of
// through action-worker: action-worker's ActionRequest is a one-way,
// fire-and-forget publish with no result channel, but /newlink must
// return the created link's real URL synchronously so it can be stored
// and shown to the admin in the same reply. getChatAdministrators/
// getChatMember/getUserProfilePhotos already establish the same "read
// straight from command-handler" precedent for informational calls; this
// is the same reasoning extended to the one mutation that structurally
// needs a synchronous result.
func (h *Handler) createInviteLink(ctx context.Context, groupID int64, name string, expireDate int64, memberLimit int, joinRequest bool) (string, error) {
	if h.botToken == "" {
		return "", fmt.Errorf("no bot token configured for createChatInviteLink")
	}

	q := neturl.Values{}
	q.Set("chat_id", fmt.Sprintf("%d", groupID))
	if name != "" {
		q.Set("name", name)
	}
	if expireDate > 0 {
		q.Set("expire_date", fmt.Sprintf("%d", expireDate))
	}
	if memberLimit > 0 {
		q.Set("member_limit", fmt.Sprintf("%d", memberLimit))
	}
	if joinRequest {
		q.Set("creates_join_request", "true")
	}
	raw, err := telegramapi.FetchJSON(ctx, h.httpClient, h.telegramAPIBase(), h.botToken, "createChatInviteLink", q, 0)
	if err != nil {
		return "", err
	}

	var result struct {
		InviteLink string `json:"invite_link"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", err
	}
	return result.InviteLink, nil
}

// revokeInviteLinkAPI calls Telegram's revokeChatInviteLink — see
// createInviteLink's comment for why this runs directly from
// command-handler rather than through action-worker.
func (h *Handler) revokeInviteLinkAPI(ctx context.Context, groupID int64, link string) error {
	if h.botToken == "" {
		return fmt.Errorf("no bot token configured for revokeChatInviteLink")
	}

	q := neturl.Values{}
	q.Set("chat_id", fmt.Sprintf("%d", groupID))
	q.Set("invite_link", link)
	_, err := telegramapi.FetchJSON(ctx, h.httpClient, h.telegramAPIBase(), h.botToken, "revokeChatInviteLink", q, 0)
	return err
}

func (h *Handler) telegramAPIBase() string {
	return telegramapi.DefaultAPIBase()
}

// botUsername returns this bot's @username (without the "@"), resolved once
// via getMe and then cached in-process for the lifetime of the service.
//
// Needed for the /start welcome's "add me to your group" deep link
// (https://t.me/<username>?startgroup=new). Deliberately not hardcoded and
// not read from config: this codebase runs several bots from one image, so
// a fixed username would send every user of every other bot to the wrong
// one. The value cannot change while the process runs — a bot's username
// change requires a new token — so a plain sync.Once is the right cache,
// with no TTL to reason about.
//
// Returns "" on any failure. The caller degrades to a welcome without the
// link rather than shipping a broken one.
func (h *Handler) botUsername(ctx context.Context) string {
	h.botUserOnce.Do(func() {
		if h.botToken == "" {
			return
		}
		raw, err := telegramapi.FetchJSON(ctx, h.httpClient, h.telegramAPIBase(), h.botToken, "getMe", nil, 0)
		if err != nil {
			h.log.Warn("getMe failed — /start welcome will omit the add-to-group link", logger.Error(err))
			return
		}
		var me struct {
			Username string `json:"username"`
		}
		if err := json.Unmarshal(raw, &me); err != nil {
			h.log.Warn("getMe response unparsable", logger.Error(err))
			return
		}
		h.botUser = strings.TrimPrefix(me.Username, "@")
	})
	return h.botUser
}

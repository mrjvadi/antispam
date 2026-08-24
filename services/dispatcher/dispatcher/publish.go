package dispatcher

import (
	"context"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// ── Publish helpers ────────────────────────────────────────────────────────────

func (d *Dispatcher) publishChatAction(ctx context.Context, updateID, chatID, userID int64, action string, date int64) error {
	return d.publishChatActionVia(ctx, updateID, chatID, userID, action, chatActionJoinInfo{}, chatActionAdminInfo{}, date)
}

// chatActionJoinInfo bundles the fields only ever populated for action ==
// "join" via a chat_member update — keeps publishChatActionVia's signature
// from growing one positional param per join-only field.
type chatActionJoinInfo struct {
	InviteLink          string
	InviteLinkCreatorID int64
	Username            string
	FirstName           string
}

// chatActionAdminInfo bundles the fields only ever populated for action ==
// "promoted" (plan 074) — the promoted user's real Telegram admin rights,
// so events-manager can derive their actual permission bitmask instead of
// a hardcoded default. Zero-value for every other action.
type chatActionAdminInfo struct {
	IsCreator          bool
	CanDeleteMessages  bool
	CanRestrictMembers bool
	CanPromoteMembers  bool
	CanChangeInfo      bool
	CanPinMessages     bool
	CanManageChat      bool
}

// publishChatActionVia is publishChatAction plus join-only fields (prog.md
// §34's invite-link attribution, §6.6's profile-pattern data) and
// admin-rights fields (plan 074) — both left zero-value for actions they
// don't apply to.
func (d *Dispatcher) publishChatActionVia(ctx context.Context, updateID, chatID, userID int64, action string, join chatActionJoinInfo, admin chatActionAdminInfo, date int64) error {
	return d.pub.Publish(ctx, models.SubjectChatAction, models.ChatActionEvent{
		UpdateID:            updateID,
		ChatID:              chatID,
		UserID:              userID,
		Action:              action,
		Date:                date,
		InviteLink:          join.InviteLink,
		InviteLinkCreatorID: join.InviteLinkCreatorID,
		Username:            join.Username,
		FirstName:           join.FirstName,
		IsCreator:           admin.IsCreator,
		CanDeleteMessages:   admin.CanDeleteMessages,
		CanRestrictMembers:  admin.CanRestrictMembers,
		CanPromoteMembers:   admin.CanPromoteMembers,
		CanChangeInfo:       admin.CanChangeInfo,
		CanPinMessages:      admin.CanPinMessages,
		CanManageChat:       admin.CanManageChat,
	})
}

// publishJoin is publishChatAction("join") plus the adder's id — Telegram's
// new_chat_members service message's own From field, which is who performed
// the add (equal to userID itself for a self-join via invite link).
func (d *Dispatcher) publishJoin(ctx context.Context, updateID, chatID, userID, addedBy int64, isBot bool, username, firstName string, date int64) error {
	return d.pub.Publish(ctx, models.SubjectChatAction, models.ChatActionEvent{
		UpdateID:  updateID,
		ChatID:    chatID,
		UserID:    userID,
		Action:    "join",
		Date:      date,
		AddedBy:   addedBy,
		IsBot:     isBot,
		Username:  username,
		FirstName: firstName,
	})
}

// publishDelete publishes a Delete action for one message — used by the
// dispatcher-level structural locks (قفل فایل, قفل سرویس تلگرام) that
// decide to delete a message before it ever reaches message-analyzer.
func (d *Dispatcher) publishDelete(ctx context.Context, chatID, messageID int64) error {
	req := models.ActionRequest{
		GroupID:   chatID,
		MessageID: messageID,
		Action:    models.ActionDelete,
		Reason:    "blocked by group lock",
	}
	return d.pub.Publish(ctx, req.ActionSubject(), req)
}

// publishDelayedDelete schedules a not-locked message for deletion after
// delaySeconds (plan 089 Phase 2, رسانه موقت/TempMediaSecs) — reuses
// ActionRequest.DeleteAfterSeconds, the same delay-not-immediate mechanism
// action-worker's scheduleMessageDelete already implements for the bot's
// own sends, applied here to a user's own media instead.
func (d *Dispatcher) publishDelayedDelete(ctx context.Context, chatID, messageID int64, delaySeconds int) error {
	req := models.ActionRequest{
		GroupID:            chatID,
		MessageID:          messageID,
		Action:             models.ActionDelete,
		DeleteAfterSeconds: delaySeconds,
		Reason:             "temporary media",
	}
	return d.pub.Publish(ctx, req.ActionSubject(), req)
}

// publishPolicyOrDelete is plan 019 Phase B's first wiring (plan 032):
// every structural lock used to always call publishDelete unconditionally
// — this checks whether the group has configured a PolicySpec for
// policyKey first, and if so (and Enabled), publishes whatever that
// policy's Action/Delete combination actually calls for (e.g. mute
// instead of/alongside delete) instead of the fixed delete-only behavior.
//
// The "no policy configured" branch is checked BEFORE ever calling
// BuildActionsFromViolations, and falls straight through to publishDelete
// exactly as every lock did before this function existed — deliberately
// NOT routed through BuildActionsFromViolations's own severity-ladder
// fallback, which for severity 1 is delete+WARN (two actions), not the
// delete-only behavior every structural lock has always had. Since no
// group has ever had a PolicySpec configured (nothing writes to
// Settings.Policies yet), this function is behavior-identical to
// publishDelete for every group that exists today — proven by test, not
// just argued.
func (d *Dispatcher) publishPolicyOrDelete(ctx context.Context, chatID, userID, messageID int64, policyKey models.PolicyKey, policies map[models.PolicyKey]models.PolicySpec, lang locale.Lang) error {
	for _, action := range policyOrDeleteActions(chatID, userID, messageID, policyKey, policies, lang) {
		if err := d.pub.Publish(ctx, action.ActionSubject(), action); err != nil {
			return err
		}
	}
	return nil
}

// policyOrDeleteActions is publishPolicyOrDelete's pure decision half,
// split out so it's directly unit-testable without a live publisher — the
// I/O wrapper above does nothing but loop over this function's result and
// publish. No policy configured/enabled -> a single ActionDelete
// byte-identical in shape to publishDelete's own (the behavior-
// preservation guarantee plan 032 exists to prove); otherwise, whatever
// BuildActionsFromViolations' already-tested policy branch (plan 026)
// builds from a single synthetic Violation carrying policyKey.
func policyOrDeleteActions(chatID, userID, messageID int64, policyKey models.PolicyKey, policies map[models.PolicyKey]models.PolicySpec, lang locale.Lang) []models.ActionRequest {
	spec, configured := policies[policyKey]
	if !configured || !spec.Enabled {
		return []models.ActionRequest{{
			GroupID: chatID, MessageID: messageID, Action: models.ActionDelete, Reason: "blocked by group lock",
		}}
	}
	event := models.TextEvent{ChatID: chatID, UserID: userID, MessageID: messageID}
	// Severity must be > 0: BuildActionsFromViolations picks its "worst"
	// violation via a strict `v.Severity > maxSev` scan starting at 0, so
	// a Severity-0 Violation is never selected as worst and its PolicyKey
	// is invisible to the policy lookup — found the hard way, by a
	// failing test, while wiring this. The exact value doesn't matter
	// once spec.Enabled is already confirmed above (the policy branch,
	// not the severity ladder, is what actually runs); 1 is the lowest
	// real severity this codebase uses elsewhere.
	v := models.Violation{Type: models.ViolationType(policyKey), Detail: "blocked by group lock", Severity: 1, PolicyKey: policyKey}
	return models.BuildActionsFromViolations(lang, event, []models.Violation{v}, policies)
}

// mediaTypeToPolicyKey mirrors structuralMediaLocked's own type switch —
// a small, separate translation table rather than reusing
// groupsettings.BlockFieldsToPolicyKeys() directly, since that map is
// keyed by Go field name (e.g. "BlockPhoto"), a different key space than
// detectMedia's own type strings ("photo").
func mediaTypeToPolicyKey(mediaType string) models.PolicyKey {
	switch mediaType {
	case "document":
		return "media.file"
	case "photo":
		return "media.photo"
	case "video":
		return "media.video"
	case "gif":
		return "media.gif"
	case "sticker":
		return "media.sticker"
	case "animated_sticker":
		return "media.animated_sticker"
	case "voice":
		return "media.voice"
	case "audio":
		return "media.audio"
	case "video_note":
		return "media.video_note"
	}
	return ""
}

// groupSettings fetches a group's settings snapshot, nil-safe for callers
// (tests, mainly) that construct a Dispatcher with no groupsettings.Store.
// isRegisteredBot reports whether botID is one of groupID's own registered
// Action Bots (plan 089 Phase 2, backs BlockGuestBot/ربات مهمان) — distinct
// from BlockUnknownBots, which only ever gates a bot *joining*, not an
// already-member bot's ongoing messages. false on any lookup failure or
// when d.pg is unset (fail closed is wrong here — a Postgres hiccup must
// never start deleting a legitimate Action Bot's own messages, e.g. its
// /panel responses).
func (d *Dispatcher) isRegisteredBot(ctx context.Context, groupID, botID int64) bool {
	if d.pg == nil {
		return true
	}
	perms, err := d.pg.GetBotGroupPermissions(ctx, groupID)
	if err != nil {
		return true
	}
	for _, p := range perms {
		if p.BotID == botID {
			return true
		}
	}
	return false
}

func (d *Dispatcher) groupSettings(ctx context.Context, groupID int64) (groupsettings.Settings, bool) {
	if d.settings == nil {
		return groupsettings.Settings{}, false
	}
	snap, err := d.settings.Get(ctx, groupID)
	if err != nil {
		return groupsettings.Settings{}, false
	}
	return snap.Settings, true
}

// commandLanguages returns the only global trigger languages accepted in a
// group: English is the stable fallback/API language, plus that group's chosen
// output language. Empty/unconfigured groups remain Persian-first; persisted
// language values are validated by /setlanguage against the live locale set.
func (d *Dispatcher) commandLanguages(ctx context.Context, groupID int64) []string {
	lang := "fa"
	if settings, ok := d.groupSettings(ctx, groupID); ok {
		if configured := normalizeCommandLanguage(settings.Language); configured != "" {
			lang = configured
		}
	}
	if lang == "en" {
		return []string{"en"}
	}
	return []string{"en", lang}
}

func normalizeCommandLanguage(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if base, _, ok := strings.Cut(lang, "-"); ok {
		return base
	}
	if base, _, ok := strings.Cut(lang, "_"); ok {
		return base
	}
	return lang
}

func (d *Dispatcher) publishProfileScan(ctx context.Context, u rawUser) error {
	return d.pub.Publish(ctx, models.SubjectProfile, models.ProfileScanEvent{
		UserID:    u.ID,
		Username:  u.Username,
		FirstName: u.FirstName,
		LastName:  u.LastName,
	})
}

func (d *Dispatcher) publishMedia(ctx context.Context, updateID int64, m *rawMessage, mediaType string) error {
	fileID := extractFileID(m, mediaType)
	fileUniqueID := extractFileUniqueID(m, mediaType)
	event := models.MediaEvent{
		UpdateID:     updateID,
		MessageID:    m.MessageID,
		ChatID:       m.Chat.ID,
		UserID:       m.From.ID,
		FileID:       fileID,
		FileUniqueID: fileUniqueID,
		MediaType:    mediaType,
		Date:         m.Date,
		IsForwarded:  m.isForwarded(),
		IsInlineBot:  m.isInlineBot(),
	}
	if err := d.pub.Publish(ctx, models.SubjectMedia, event); err != nil {
		return err
	}
	return d.pub.Publish(ctx, models.SubjectMediaFilter, event)
}

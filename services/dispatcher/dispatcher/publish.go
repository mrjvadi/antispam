package dispatcher

import (
	"context"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/tracer"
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
//
// snap is threaded through so this goes via punitiveGate (immunity.go):
// VIP/exempt/admin/anonymous-admin immunity, unknown-immunity fail-closed,
// and dry-run suppression all apply here, at the producer.
func (d *Dispatcher) publishDelete(ctx context.Context, snap *groupsettings.Snapshot, userID int64, anonymous bool, chatID, messageID int64) error {
	req := models.ActionRequest{
		GroupID:   chatID,
		UserID:    userID,
		MessageID: messageID,
		Action:    models.ActionDelete,
		Reason:    "blocked by group lock",
		RuleName:  "structural_lock",
		Producer:  "dispatcher/structural-lock",
		AuthorID:  userID,
	}
	if !d.punitiveGate(ctx, snap, userID, anonymous, req) {
		return nil
	}
	return d.pub.Publish(ctx, req.ActionSubject(), req)
}

// publishDelayedDelete schedules a not-locked message for deletion after
// delaySeconds (plan 089 Phase 2, رسانه موقت/TempMediaSecs) — reuses
// ActionRequest.DeleteAfterSeconds, the same delay-not-immediate mechanism
// action-worker's scheduleMessageDelete already implements for the bot's
// own sends, applied here to a user's own media instead.
func (d *Dispatcher) publishDelayedDelete(ctx context.Context, snap *groupsettings.Snapshot, userID int64, anonymous bool, chatID, messageID int64, delaySeconds int) error {
	req := models.ActionRequest{
		GroupID:            chatID,
		UserID:             userID,
		MessageID:          messageID,
		Action:             models.ActionDelete,
		DeleteAfterSeconds: delaySeconds,
		Reason:             "temporary media",
		RuleName:           "temporary_media",
		Producer:           "dispatcher/temporary-media",
		AuthorID:           userID,
	}
	// Temporary-media delete used to bypass both immunity and dry-run
	// (it published straight to NATS); it now goes through the same
	// producer gate as every other structural lock.
	if !d.punitiveGate(ctx, snap, userID, anonymous, req) {
		return nil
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
func (d *Dispatcher) publishPolicyOrDelete(ctx context.Context, snap *groupsettings.Snapshot, chatID, userID int64, anonymous bool, messageID int64, policyKey models.PolicyKey) error {
	var settings groupsettings.Settings
	if snap != nil {
		settings = snap.Settings
	}
	lang := locale.Lang(settings.Language)
	for _, action := range policyOrDeleteActions(chatID, userID, messageID, policyKey, settings.Policies, lang) {
		if action.Producer == "" {
			action.Producer = "dispatcher/policy-lock"
		}
		if action.Action == models.ActionDelete && action.AuthorID == 0 {
			action.AuthorID = userID
		}
		if !d.punitiveGate(ctx, snap, userID, anonymous, action) {
			continue
		}
		if err := d.pub.Publish(ctx, action.ActionSubject(), action); err != nil {
			return err
		}
	}
	return nil
}

// publishOrDryRun is every structural lock's one exit door to the action
// queue — added 2026-08-26 alongside the DecisionEngine-completion pass
// that also finished PolicyKey coverage for the Rule Engine. Before this,
// publishDelete/publishPolicyOrDelete always published for real regardless
// of Settings.DryRunEnabled, even though message-analyzer's own Rule
// Engine path (see msganalyzer/analyzer.go's `if pctx.DryRun` block) had
// respected it since plan 042's simulation feature — a group running a
// trial deployment with dry-run on would still see its structural locks
// (media types, reply/forward/anonymous-admin locks, poll/contact/...)
// delete or punish for real. That inconsistency is what this closes: every
// call site that used to publish straight to NATS now goes through here.
//
// Mirrors analyzer.go's dry-run branch exactly — same audit-row shape
// (TelegramAPIResult: "dry_run"), same "log it, don't act" contract — so a
// query against audit_log can't tell whether a dry-run record came from
// the Rule Engine or a structural lock.
func (d *Dispatcher) publishOrDryRun(ctx context.Context, settings groupsettings.Settings, action models.ActionRequest) error {
	if !settings.DryRunEnabled {
		return d.pub.Publish(ctx, action.ActionSubject(), action)
	}
	d.log.Info("dry run — structural lock action suppressed",
		logger.Int64("group_id", action.GroupID),
		logger.Int64("user_id", action.UserID),
		logger.Int64("message_id", action.MessageID),
		logger.String("action", string(action.Action)),
	)
	if d.pg != nil {
		if err := d.pg.WriteAuditLog(ctx, dryRunAuditEntry(ctx, action)); err != nil {
			d.log.Warn("dry run audit log write failed", logger.Error(err))
		}
	}
	return nil
}

// dryRunAuditEntry is publishOrDryRun's pure decision half — same split as
// policyOrDeleteActions below, so the audit row's exact shape is directly
// unit-testable without a live Postgres connection. Field-for-field match
// with message-analyzer/msganalyzer/analyzer.go's own dry-run audit write
// (TelegramAPIResult: "dry_run" is otherwise only ever "ok" or an error
// string, by that function's own doc comment) — a query against audit_log
// must not be able to tell whether a dry-run record came from the Rule
// Engine or a structural lock.
func dryRunAuditEntry(ctx context.Context, action models.ActionRequest) pgstore.AuditEntry {
	return pgstore.AuditEntry{
		GroupID:           action.GroupID,
		TargetID:          action.UserID,
		Action:            string(action.Action),
		Reason:            action.Reason,
		TelegramAPIResult: "dry_run",
		TraceID:           tracer.TraceIDFromContext(ctx),
		Metadata:          map[string]any{"message_id": action.MessageID},
	}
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
			GroupID: chatID, UserID: userID, MessageID: messageID, Action: models.ActionDelete,
			Reason: "blocked by group lock", RuleName: string(policyKey),
			Producer: "dispatcher/policy-lock", AuthorID: userID,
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
	// d.botPerms == nil covers every existing test that constructs a bare
	// &Dispatcher{} (or via a helper that doesn't call New()) — the exact
	// same "not every caller goes through New()" gap groupsettings.Store.Get
	// itself was fixed for on 2026-08-16 (see that function's own doc
	// comment). d.pg == nil alone already implies this today (nothing but
	// New() ever sets either), but checking both directly means this stays
	// correct even if that stops being true later.
	if d.pg == nil || d.botPerms == nil {
		return true
	}
	// Plan 091 phase 3 item 3: was a bare d.pg.GetBotGroupPermissions call
	// with no cache at all — under the worker pool (phases 1-2), a burst of
	// guest-bot messages in one group meant N simultaneous uncached
	// Postgres round trips instead of N sequential ones. d.botPerms is
	// never nil (New always constructs one; DISPATCHER_BOT_PERMS_CACHE_TTL=0
	// makes it pass straight through, same behavior as before this cache
	// existed).
	perms, err := d.botPerms.get(ctx, groupID)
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
	snap, ok := d.groupSnapshot(ctx, groupID)
	if !ok {
		return groupsettings.Settings{}, false
	}
	return snap.Settings, true
}

// groupSnapshot is groupSettings' full-Snapshot sibling: the producer
// immunity gate needs Snapshot.Admins plus Settings.VIPs/Exemptions, which
// the Settings-only shape drops. ok == false is the gate's "unknown"
// state — no punitive action may be built from it.
func (d *Dispatcher) groupSnapshot(ctx context.Context, groupID int64) (*groupsettings.Snapshot, bool) {
	if d.settings == nil {
		return nil, false
	}
	snap, err := d.settings.Get(ctx, groupID)
	if err != nil || snap == nil {
		return nil, false
	}
	return snap, true
}

// commandLanguages returns the global trigger languages accepted in a
// group. "en" and "fa" are always both accepted — they're this project's
// only two shipped catalogs (config/locale/{en,fa}.yaml), not just a
// fallback/default pair — so an admin typing a bare Persian trigger word
// like «حذف» keeps working even in a group whose /setlanguage output
// language is set to English, and vice versa. Found live (2026-08-31):
// this used to collapse to English-only the moment a group's configured
// language was "en", silently dropping every Persian trigger word with no
// error and no log trace. A group's configured output language only ever
// adds a third language on top, for whenever one is registered beyond
// these two; it never removes one of these two.
func (d *Dispatcher) commandLanguages(ctx context.Context, groupID int64) []string {
	langs := []string{"en", "fa"}
	if settings, ok := d.groupSettings(ctx, groupID); ok {
		if configured := normalizeCommandLanguage(settings.Language); configured != "" && configured != "en" && configured != "fa" {
			langs = append(langs, configured)
		}
	}
	return langs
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

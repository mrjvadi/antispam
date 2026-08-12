package dispatcher

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func (d *Dispatcher) routeChannelPost(ctx context.Context, updateID int64, m *rawMessage) error {
	return d.pub.Publish(ctx, models.SubjectChannelPost, models.ChannelPostEvent{
		Envelope: models.NewEventEnvelope("dispatcher", updateID, 0),
		UpdateID: updateID, MessageID: m.MessageID, ChatID: m.Chat.ID,
		Text: m.Text, Caption: m.Caption, Date: m.Date,
	})
}

// ── Message routing ───────────────────────────────────────────────────────────

// privateAdminCommands is every command routePrivateAdminCommand
// recognizes when typed directly to the bot in a private chat — anything
// else typed there is silently ignored (no group message to act on).
var privateAdminCommands = map[commands.ID]bool{
	commands.Panel:            true,
	commands.SuperPanel:       true,
	commands.AddSuperAdmin:    true,
	commands.RemoveSuperAdmin: true,
	commands.GlobalBan:        true,
	commands.GlobalUnban:      true,
	commands.GlobalMute:       true,
	commands.GlobalUnmute:     true,
	commands.GlobalExempt:     true,
	commands.GlobalTitle:      true,
	commands.FindUser:         true,
}

// routePrivateAdminCommand recognizes any registered trigger word for one
// of privateAdminCommands typed directly to the bot in a private chat and
// publishes it as a CommandEvent, same subject every other command goes
// through. BotLabel is set here (and only here): a private chat has no
// existing bot-authored message for command-handler to read the bot's
// identity off of the way panel button presses do (cq.Message.From.ID) or
// group commands don't need to (any candidate bot in the group can act),
// so command-handler resolves it from this label instead — see
// services/command-handler/cmdhandler/{panelpv,superpanel}.go.
func (d *Dispatcher) routePrivateAdminCommand(ctx context.Context, updateID int64, m *rawMessage, botLabel string) error {
	if m.Text == "" {
		return nil
	}
	cmd, args := parseCommand(m.Text)
	id, ok := commands.Resolve(cmd)
	if !ok || !privateAdminCommands[id] {
		return nil
	}

	evt := models.CommandEvent{
		TextEvent: models.TextEvent{
			UpdateID:  updateID,
			MessageID: m.MessageID,
			ChatID:    m.Chat.ID,
			UserID:    m.From.ID,
			Username:  m.From.Username,
			Text:      m.Text,
			Date:      m.Date,
			BotLabel:  botLabel,
		},
		Command:      string(id),
		Args:         args,
		LanguageCode: m.From.LanguageCode,
	}
	commandsRouted.WithLabelValues(string(id)).Inc()
	return d.pub.Publish(ctx, models.SubjectCommand, evt)
}

// recordGroupMember opportunistically upserts groups_members.go (010
// migration): the only way this project learns "user X is in group Y"
// without a full-membership push from Telegram, which doesn't exist. Best-
// effort and non-blocking on purpose — unlike the username cache above,
// this writes to a different database (Postgres, not Redis) with its own
// failure modes, and a Postgres hiccup must never stop real anti-spam
// message routing, so every error here is logged and swallowed, never
// returned. Throttled via TryClaimGroupMemberSeen so an active chatter
// costs one write per groupMemberSeenTTL window, not one per message.
func (d *Dispatcher) recordGroupMember(ctx context.Context, chat rawChat, u *rawUser) {
	if d.pg == nil || u == nil {
		return
	}
	claimed, err := d.redis.TryClaimGroupMemberSeen(ctx, chat.ID, u.ID, d.groupMemberSeenTTL)
	if err != nil {
		// Previously silent — a Redis hiccup here meant this sighting was
		// dropped with zero trace anywhere, unlike every upsert failure
		// two lines below it, which do log. Not fatal (best-effort
		// tracking, see this function's own doc comment), but worth
		// seeing when it happens.
		d.log.Warn("group member tracking: seen-claim check failed", logger.Error(err))
		return
	}
	if !claimed {
		return
	}
	// FK-safety: group_members references both groups(id) and users(id) —
	// same "ensure the parent row exists first" convention events-manager
	// already follows before RecordMemberAdd/RecordInviteJoin. Passing the
	// real chat title/username here (not "" like the early version of
	// this method did) is what actually populates groups.title/username
	// now that UpsertGroup no longer blanks a known value with an empty
	// one — this is one of the only places in the codebase that ever has
	// a group's real title in hand at all.
	if err := d.pg.UpsertGroup(ctx, chat.ID, chat.Title, chat.Username); err != nil {
		d.log.Warn("group member tracking: upsert group failed", logger.Error(err))
		return
	}
	if err := d.pg.UpsertUser(ctx, u.ID, u.Username, u.FirstName, u.LastName, u.IsBot); err != nil {
		d.log.Warn("group member tracking: upsert user failed", logger.Error(err))
		return
	}
	if err := d.pg.UpsertGroupMember(ctx, chat.ID, u.ID); err != nil {
		d.log.Warn("group member tracking: upsert membership failed", logger.Error(err))
	}
}

// observationKind values for Plan 011's MessageObservedEvent — see
// routeMessage's own publishMessageObserved call.
const (
	observationKindCreated = "created"
	observationKindEdited  = "edited"
)

func (d *Dispatcher) routeMessage(ctx context.Context, updateID int64, m *rawMessage, botLabel string, observationKind string) error {
	if m.From == nil {
		return nil // channel post, no user — skip
	}

	// Cache username → user_id on every message we see a sender for — the
	// only place this mapping is ever populated. command-handler's
	// resolveTarget (for e.g. "/ban @username") depends on this cache and
	// has no other way to learn a username's numeric id.
	if m.From.Username != "" {
		if err := d.redis.SetUsernameID(ctx, m.From.Username, m.From.ID); err != nil {
			return err
		}
	}

	// Private chats: the only things recognized here are /panel (an admin
	// managing one of their groups from DM instead of inside the group)
	// and /superpanel (a bot-owner/developer surface, see superpanel.go) —
	// everything else (ban/mute/notes/...) has no group message to act on,
	// so stays ignored exactly as before either feature existed.
	if m.Chat.Type == "private" {
		return d.routePrivateAdminCommand(ctx, updateID, m, botLabel)
	}

	// Plan 011 §6.1/§4.1: MessageObservedEvent fires once per message,
	// independent of how it later routes (join/leave/pin/media/text/...),
	// and never for private chats (already excluded by the branch above).
	// Best-effort/non-blocking: a publish failure here must never stop
	// moderation routing below (§6.1's own Class-C classification for this
	// event's first rollout) — d.publishMessageObserved logs and swallows
	// its own error rather than returning one.
	if d.publishObservedEvents {
		d.publishMessageObserved(ctx, updateID, m, observationKind)
	}

	d.recordGroupMember(ctx, m.Chat, m.From)

	// ── Non-text events inside a message ─────────────────────────────────────
	if len(m.NewChatMembers) > 0 {
		for _, u := range m.NewChatMembers {
			// Record the join itself, not just a later message from them —
			// a member who joins and never speaks would otherwise stay
			// completely untracked in group_members forever.
			d.recordGroupMember(ctx, m.Chat, &u)
			if err := d.publishJoin(ctx, updateID, m.Chat.ID, u.ID, m.From.ID, u.IsBot, u.Username, u.FirstName, m.Date); err != nil {
				return err
			}
			// Also trigger profile scan for each new member
			if err := d.publishProfileScan(ctx, u); err != nil {
				return err
			}
		}
		return nil
	}

	if m.LeftChatMember != nil {
		return d.publishChatActionVia(ctx, updateID, m.Chat.ID, m.LeftChatMember.ID, "leave", chatActionJoinInfo{
			Username:  m.LeftChatMember.Username,
			FirstName: m.LeftChatMember.FirstName,
		}, chatActionAdminInfo{}, m.Date)
	}

	if m.PinnedMessage != nil {
		if err := d.publishChatAction(ctx, updateID, m.Chat.ID, m.From.ID, "pin", m.Date); err != nil {
			return err
		}
		// قفل سرویس تلگرام: clean up the "pinned a message" service
		// notification itself when this group has the lock on.
		if settings, ok := d.groupSettings(ctx, m.Chat.ID); ok && settings.BlockTelegramService {
			if err := d.publishDelete(ctx, m.Chat.ID, updateID); err != nil {
				return err
			}
		}
		return nil
	}

	// Poll/contact/location carry no file_id and have no NSFW-scan
	// relevance, so they skip the file-based media pipeline entirely —
	// just a structural lock check, same delete-before-publish treatment.
	if m.Poll != nil {
		if settings, ok := d.groupSettings(ctx, m.Chat.ID); ok && settings.BlockPoll {
			if err := d.publishPolicyOrDelete(ctx, m.Chat.ID, m.From.ID, m.MessageID, "media.poll", settings.Policies); err != nil {
				return err
			}
		}
		return nil
	}
	if m.Contact != nil {
		if settings, ok := d.groupSettings(ctx, m.Chat.ID); ok && settings.BlockContact {
			if err := d.publishPolicyOrDelete(ctx, m.Chat.ID, m.From.ID, m.MessageID, "media.contact", settings.Policies); err != nil {
				return err
			}
		}
		return nil
	}
	if m.Location != nil {
		if settings, ok := d.groupSettings(ctx, m.Chat.ID); ok && settings.BlockLocation {
			if err := d.publishPolicyOrDelete(ctx, m.Chat.ID, m.From.ID, m.MessageID, "media.location", settings.Policies); err != nil {
				return err
			}
		}
		return nil
	}
	if m.Dice != nil {
		if settings, ok := d.groupSettings(ctx, m.Chat.ID); ok && settings.BlockDice {
			if err := d.publishPolicyOrDelete(ctx, m.Chat.ID, m.From.ID, m.MessageID, "media.dice", settings.Policies); err != nil {
				return err
			}
		}
		return nil
	}
	if m.Venue != nil {
		if settings, ok := d.groupSettings(ctx, m.Chat.ID); ok && settings.BlockVenue {
			if err := d.publishPolicyOrDelete(ctx, m.Chat.ID, m.From.ID, m.MessageID, "media.venue", settings.Policies); err != nil {
				return err
			}
		}
		return nil
	}
	if m.Game != nil {
		if settings, ok := d.groupSettings(ctx, m.Chat.ID); ok && settings.BlockGame {
			if err := d.publishPolicyOrDelete(ctx, m.Chat.ID, m.From.ID, m.MessageID, "media.game", settings.Policies); err != nil {
				return err
			}
		}
		return nil
	}
	if m.Story != nil {
		if settings, ok := d.groupSettings(ctx, m.Chat.ID); ok && settings.BlockStory {
			if err := d.publishPolicyOrDelete(ctx, m.Chat.ID, m.From.ID, m.MessageID, "content.story", settings.Policies); err != nil {
				return err
			}
		}
		return nil
	}
	// Giveaway is one logical content type spread across 4 JSON keys: the
	// scheduled giveaway message itself, plus its own service-message
	// variants (created/winners/completed) — all gated on the same lock.
	if m.Giveaway != nil || m.GiveawayCreated != nil || m.GiveawayWinners != nil || m.GiveawayCompleted != nil {
		if settings, ok := d.groupSettings(ctx, m.Chat.ID); ok && settings.BlockGiveaway {
			if err := d.publishPolicyOrDelete(ctx, m.Chat.ID, m.From.ID, m.MessageID, "content.giveaway", settings.Policies); err != nil {
				return err
			}
		}
		return nil
	}
	// Checklist is one logical content type spread across 3 JSON keys:
	// the checklist message itself, plus its own task-update service
	// messages — all gated on the same lock.
	if m.Checklist != nil || m.ChecklistTasksDone != nil || m.ChecklistTasksAdded != nil {
		if settings, ok := d.groupSettings(ctx, m.Chat.ID); ok && settings.BlockChecklist {
			if err := d.publishPolicyOrDelete(ctx, m.Chat.ID, m.From.ID, m.MessageID, "content.checklist", settings.Policies); err != nil {
				return err
			}
		}
		return nil
	}

	// ── Media ─────────────────────────────────────────────────────────────────
	mediaType := d.detectMedia(m)
	if mediaType != "" {
		// Locked media types are deleted outright, never even reach
		// nsfw-scanner — there's nothing to scan in a deleted message.
		if settings, ok := d.groupSettings(ctx, m.Chat.ID); ok && structuralMediaLocked(mediaType, settings) {
			if err := d.publishPolicyOrDelete(ctx, m.Chat.ID, m.From.ID, m.MessageID, mediaTypeToPolicyKey(mediaType), settings.Policies); err != nil {
				return err
			}
			return nil
		}
		if err := d.publishMedia(ctx, updateID, m, mediaType); err != nil {
			return err
		}
		// Media with caption might also need text analysis
		if m.Caption != "" {
			if err := d.routeText(ctx, updateID, m, m.Caption); err != nil {
				return err
			}
		}
		return nil
	}

	// ── Text ──────────────────────────────────────────────────────────────────
	if m.Text != "" {
		return d.routeText(ctx, updateID, m, m.Text)
	}
	return nil
}

func (d *Dispatcher) routeText(ctx context.Context, updateID int64, m *rawMessage, text string) error {
	// Daily message count, for /info's "پیام‌های امروز" / "رتبه در تعداد
	// پیام" — keyed by the message's own date so a burst of late-arriving
	// updates still lands on the right day.
	day := time.Unix(m.Date, 0).UTC().Format("2006-01-02")
	_ = d.redis.IncrMessageCount(ctx, m.Chat.ID, m.From.ID, day, 48*time.Hour)

	entities := toSharedEntities(m.Entities)

	base := models.TextEvent{
		UpdateID:    updateID,
		MessageID:   m.MessageID,
		ChatID:      m.Chat.ID,
		UserID:      m.From.ID,
		Username:    m.From.Username,
		Text:        text,
		Date:        m.Date,
		Entities:    entities,
		IsForwarded: m.isForwarded(),
		IsInlineBot: m.isInlineBot(),
	}

	cmd, args := parseCommand(text)

	if id, ok := commands.ResolveForGroup(ctx, d.redis, m.Chat.ID, cmd); ok {
		commandsRouted.WithLabelValues(string(id)).Inc()
		spec, _ := commands.Get(id)

		if spec.Route == commands.RouteUtility {
			evt := models.UtilityEvent{TextEvent: base, Command: string(id), Args: args}
			return d.pub.Publish(ctx, models.SubjectUtility, evt)
		}

		var targetID, replyToID int64
		var replyPhotoFileID, replyCaption, replyText string
		if m.ReplyToMessage != nil {
			if m.ReplyToMessage.From != nil {
				targetID = m.ReplyToMessage.From.ID
			}
			replyToID = m.ReplyToMessage.MessageID
			replyPhotoFileID = largestPhotoFileID(m.ReplyToMessage.Photo)
			replyCaption = m.ReplyToMessage.Caption
			replyText = m.ReplyToMessage.Text
		}
		evt := models.CommandEvent{
			TextEvent:        base,
			Command:          string(id),
			Args:             args,
			TargetID:         targetID,
			ReplyToID:        replyToID,
			ReplyPhotoFileID: replyPhotoFileID,
			ReplyCaption:     replyCaption,
			ReplyText:        replyText,
			LanguageCode:     m.From.LanguageCode,
		}
		return d.pub.Publish(ctx, models.SubjectCommand, evt)
	}

	return d.pub.Publish(ctx, models.SubjectText, base)
}

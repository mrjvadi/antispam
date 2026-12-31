package dispatcher

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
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
	commands.Start:            true,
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
	commands.Ping:             true,
	commands.Bot:              true,
	commands.BotStatus:        true,
	// Userbotlogin (Plan 090, 2026-08-30): relays a super admin's answer
	// during a services/userbot-pool account's interactive MTProto login
	// — DM-only by nature (no group context at all), so it belongs here
	// exactly like /global* above. Found live on the first real login
	// attempt: without this entry, routePrivateAdminCommand silently
	// dropped the message before it ever became a CommandEvent — no
	// error anywhere in the pipeline, just nothing happening.
	commands.Userbotlogin: true,
	// JoinToLink (2026-08-31, root-admin-only, "works anywhere" — see
	// commands.JoinToLink's own doc comment) is typed at the bot directly
	// with no group context at all, exactly like Userbotlogin above —
	// same "silently dropped without this entry" risk.
	commands.JoinToLink: true,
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
			UpdateID:       updateID,
			MessageID:      m.MessageID,
			ChatID:         m.Chat.ID,
			UserID:         m.From.ID,
			Username:       m.From.Username,
			FirstName:      m.From.FirstName,
			Text:           m.Text,
			Date:           m.Date,
			BotLabel:       botLabel,
			DispatchedAtUS: time.Now().UnixMicro(),
		},
		Command:      string(id),
		Args:         args,
		LanguageCode: m.From.LanguageCode,
	}
	commandsRouted.WithLabelValues(string(id)).Inc()
	return d.pub.Publish(ctx, models.SubjectCommand, evt)
}

// recordGroupMember opportunistically records groups_members.go (010
// migration): the only way this project learns "user X is in group Y"
// without a full-membership push from Telegram, which doesn't exist. Best-
// effort and non-blocking on purpose — unlike the username cache above,
// this ultimately writes to a different database (Postgres, not Redis)
// with its own failure modes, and a Postgres hiccup must never stop real
// anti-spam message routing, so every error here is logged and swallowed,
// never returned. Throttled via TryClaimGroupMemberSeen so an active
// chatter costs one publish per groupMemberSeenTTL window, not one per
// message.
//
// Plan 091 phase 3 item 4 ("Lever 2" true cross-message batching, the
// pattern explicitly requested: "instead of sending 10 update requests to
// the database per second, send one batched request"): this used to call
// d.pg.UpsertGroupMemberBatch synchronously, inline, right here — one
// Postgres transaction per claimed sighting, still one round trip per
// (group, user) pair even after phase 3 item 1's earlier 3-statement
// collapse. It now just publishes a models.GroupMemberSeenEvent and
// returns; a dedicated NATS pull consumer
// (services/dispatcher/dispatcher/groupmemberbatch.go) accumulates many
// of these across possibly many different messages/groups and writes them
// as one Postgres transaction via UpsertGroupMemberBatchMulti. The claim
// check below is unchanged — it is still the right gate for "is this
// worth writing at all", now applied to "is this worth publishing at all"
// instead.
//
// Staleness trade-off (documented explicitly, per this task's own
// requirement): a group/user's very first-ever sighting can now take up
// to the batch consumer's max-wait (or however long it takes N sightings
// to accumulate fleet-wide) longer to land in group_members than before.
// message-analyzer's Tabchi-ban fan-out (enforceTabchi, via
// pgstore.GetGroupsForUser) could in theory miss a just-joined group
// during that short window. This is the same class of accepted trade-off
// this whole plan already establishes elsewhere (e.g. the in-process
// cache TTLs in Lever 2 items 2-3) — not a new kind of risk, called out
// here rather than silently accepted.
func (d *Dispatcher) recordGroupMember(ctx context.Context, updateID int64, botID int64, chat rawChat, u *rawUser) {
	if d.redis == nil || d.pub == nil || u == nil {
		return
	}
	claimed, err := d.redis.TryClaimGroupMemberSeen(ctx, chat.ID, u.ID, d.groupMemberSeenTTL)
	if err != nil {
		// Previously silent — a Redis hiccup here meant this sighting was
		// dropped with zero trace anywhere, unlike every publish failure
		// two lines below it, which do log. Not fatal (best-effort
		// tracking, see this function's own doc comment), but worth
		// seeing when it happens.
		d.log.Warn("group member tracking: seen-claim check failed", logger.Error(err))
		return
	}
	if !claimed {
		return
	}
	// Passing the real chat title/username here (not "" like the early
	// version of this method did) is what actually populates
	// groups.title/username, since this is one of the only places in the
	// codebase that ever has a group's real title in hand at all — the
	// batch consumer's own UpsertGroupMemberBatchMulti call still applies
	// the FK-safety group-then-user-then-membership order per row.
	evt := models.GroupMemberSeenEvent{
		Envelope:      models.NewEventEnvelope("dispatcher", updateID, botID),
		GroupID:       chat.ID,
		GroupTitle:    chat.Title,
		GroupUsername: chat.Username,
		UserID:        u.ID,
		Username:      u.Username,
		FirstName:     u.FirstName,
		LastName:      u.LastName,
		IsBot:         u.IsBot,
	}
	if err := d.pub.Publish(ctx, models.SubjectGroupMemberSeen, evt); err != nil {
		// Best-effort, matching this function's own pre-existing
		// log-and-swallow philosophy for Postgres errors above: a NATS
		// publish hiccup here must never block message routing either.
		// The sighting is simply lost for this claim window — retried
		// automatically the next time TryClaimGroupMemberSeen's TTL
		// window reopens for this (group, user) pair.
		d.log.Warn("group member tracking: publish failed", logger.Error(err))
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

	// getGroupSettings memoizes d.groupSettings for the rest of this call —
	// found 2026-08-17 via a load-test latency profile that a message
	// matching more than one of the checks below (e.g. a media message
	// with TempMediaSecs configured hits both the structural-lock check
	// and the temp-media check, a few lines apart) paid for the same
	// Redis/Mongo round trip twice, sometimes three times. A message that
	// matches none of these checks (the common case — plain text) still
	// costs zero fetches, exactly as before this change.
	var (
		settingsFetched bool
		cachedSnap      *groupsettings.Snapshot
		cachedOK        bool
	)
	getSnapshot := func() (*groupsettings.Snapshot, bool) {
		if !settingsFetched {
			cachedSnap, cachedOK = d.groupSnapshot(ctx, m.Chat.ID)
			settingsFetched = true
		}
		return cachedSnap, cachedOK
	}
	getGroupSettings := func() (groupsettings.Settings, bool) {
		snap, ok := getSnapshot()
		if !ok {
			return groupsettings.Settings{}, false
		}
		return snap.Settings, true
	}
	// snapOrNil is the producer gate's snapshot argument: nil when the
	// immunity read is unknown, which suppresses the punitive action.
	snapOrNil := func() *groupsettings.Snapshot {
		snap, _ := getSnapshot()
		return snap
	}
	anonymous := m.SenderChat != nil
	// topicID (2026-08-18, explicit user request): every structural lock
	// check below resolves through settings.EffectiveLock(topicID, ...)
	// instead of reading a Block* field directly, so a forum topic can
	// override specific locks — see groupsettings.Settings.TopicOverrides.
	topicID := m.MessageThreadID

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

	// Global blacklist check (blacklist.go) — found missing entirely
	// 2026-08-28 (live user report): a member already sitting in a group
	// before being globally banned, or one whose per-group ActionBan
	// fan-out (actionworker.executeGlobalBan) hasn't reached this specific
	// group yet, could keep posting indefinitely — the only existing
	// enforcement point was events-manager's join-time check. Checked as
	// early as practical (right after the private-chat branch, before any
	// heavier per-message work) and as broadly as practical (every message
	// type reaching this point, commands included — a blacklisted user
	// typing a command is exactly as much a bypass risk as one posting
	// plain text). The ban/delete still go through the producer gate
	// (immunity.go): a user who is VIP/exempt/admin in THIS group, an
	// anonymous admin, a dry-run group, or an unknown immunity read
	// suppresses both — group immunity outranks the blacklist at the
	// producer (fix-court category 1; the old "no admin bypass" comment
	// here was exactly the owner complaint this closes). When suppressed
	// the message keeps routing normally instead of being swallowed.
	if banned, err := d.isBlacklisted(ctx, m.From.ID); err != nil {
		d.log.Warn("blacklist check failed", logger.Error(err), logger.Int64("user_id", m.From.ID))
	} else if banned {
		req := models.ActionRequest{
			GroupID:   m.Chat.ID,
			UserID:    m.From.ID,
			MessageID: m.MessageID,
			Action:    models.ActionBan,
			Reason:    "globally blacklisted user",
			RuleName:  "global_blacklist",
			Producer:  "dispatcher/global-blacklist",
		}
		if d.punitiveGate(ctx, snapOrNil(), m.From.ID, anonymous, req) {
			d.log.Warn("blacklisted user posted — banning",
				logger.Int64("user_id", m.From.ID),
				logger.Int64("group_id", m.Chat.ID),
			)
			if err := d.pub.Publish(ctx, req.ActionSubject(), req); err != nil {
				d.log.Warn("publish ban for blacklisted user failed", logger.Error(err))
			}
			if err := d.publishDelete(ctx, snapOrNil(), m.From.ID, anonymous, m.Chat.ID, m.MessageID); err != nil {
				return err
			}
			return nil
		}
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

	// ویرایش پیام / ویرایش رسانه (plan 089 Phase 1): an edited_message
	// update previously received no special handling at all — it ran
	// through the exact same routing as a brand-new message, so there was
	// no way to block an edit specifically. Checked first, before every
	// other branch below, since an edit can carry any content type.
	if observationKind == observationKindEdited {
		if settings, ok := getGroupSettings(); ok {
			edited := settings.EffectiveLock(topicID, "edited_message", settings.BlockEditedMessage)
			policyKey := models.PolicyKey("content.edited_message")
			if d.detectMedia(m) != "" || m.Caption != "" {
				edited = settings.EffectiveLock(topicID, "edited_media", settings.BlockEditedMedia)
				policyKey = "content.edited_media"
			}
			if edited {
				// 2026-08-29: was a hardcoded publishDelete — found (per
				// docs-generation audit) among the two locks with no
				// policy_key, so a panel-set warn/mute/ban mode for
				// «ویرایش پیام»/«ویرایش رسانه» silently did nothing.
				// publishPolicyOrDelete falls back to a plain delete when
				// no PolicySpec is configured, so this is a strict
				// superset of the old behavior, not a change for anyone
				// who never touched the mode picker.
				if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, policyKey); err != nil {
					return err
				}
				return nil
			}
		}
	}

	d.recordGroupMember(ctx, updateID, resolveBotID(botLabel), m.Chat, m.From)

	// ریپلای / ریپلای خارجی (plan 089 Phase 1): checked ahead of every
	// content-specific branch below so a reply is caught regardless of
	// what it contains (text, media, or otherwise).
	if m.ReplyToMessage != nil || m.ExternalReply != nil {
		if settings, ok := getGroupSettings(); ok {
			locked := (m.ReplyToMessage != nil && settings.EffectiveLock(topicID, "reply", settings.BlockReply)) ||
				(m.ExternalReply != nil && settings.EffectiveLock(topicID, "external_reply", settings.BlockExternalReply))
			if locked {
				if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, "content.reply"); err != nil {
					return err
				}
				return nil
			}
		}
	}

	// هویت مخفی (plan 089 Phase 2): sender_chat present means this message
	// was sent "as the group" via Telegram's anonymous-admin feature —
	// checked regardless of content type, same as reply above.
	if m.SenderChat != nil {
		if settings, ok := getGroupSettings(); ok && settings.EffectiveLock(topicID, "anonymous_admin", settings.BlockAnonymousAdmin) {
			if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, "content.anonymous_admin"); err != nil {
				return err
			}
			return nil
		}
	}

	// ربات مهمان (plan 089 Phase 2): a message from a bot that isn't one
	// of this group's own registered Action Bots — distinct from
	// BlockUnknownBots, which only gates a bot joining, not an
	// already-member bot's ongoing messages.
	if m.From.IsBot {
		if settings, ok := getGroupSettings(); ok && settings.EffectiveLock(topicID, "guest_bot", settings.BlockGuestBot) && !d.isRegisteredBot(ctx, m.Chat.ID, m.From.ID) {
			if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, "content.guest_bot"); err != nil {
				return err
			}
			return nil
		}
	}

	// A forwarded message is a moderation-relevant fact even when it has no
	// text. Previously only text and caption-bearing forwards reached
	// message-analyzer; photo/video/sticker/file forwards without a caption,
	// plus structural types such as polls and contacts, returned from one of
	// the branches below first and silently bypassed ForwardedRule. Publish a
	// metadata-only TextEvent for that missing shape. Dispatcher still makes
	// no moderation decision here: it only normalizes Telegram's
	// forward_origin/legacy forward_date fields into TextEvent.IsForwarded,
	// and analyzer remains the component that applies the group policy.
	if needsForwardMetadataAnalysis(m) {
		if err := d.routeText(ctx, updateID, m, "", botLabel); err != nil {
			return err
		}
	}

	// ── Non-text events inside a message ─────────────────────────────────────
	if len(m.NewChatMembers) > 0 {
		for _, u := range m.NewChatMembers {
			// Record the join itself, not just a later message from them —
			// a member who joins and never speaks would otherwise stay
			// completely untracked in group_members forever.
			d.recordGroupMember(ctx, updateID, resolveBotID(botLabel), m.Chat, &u)
			if err := d.publishJoin(ctx, updateID, m.Chat.ID, u.ID, m.From.ID, u.IsBot, u.Username, u.FirstName, m.Date); err != nil {
				return err
			}
			// Also trigger profile scan for each new member
			if err := d.publishProfileScan(ctx, u); err != nil {
				return err
			}
		}
		// قفل سرویس تلگرام: "X added Y to the group" is a Telegram service
		// message like any other — found 2026-08-19 on a real deployment
		// that BlockTelegramService had never actually been wired to this
		// event at all (only the pin service message had a delete check).
		// A join is still fully processed above (join tracking/welcome/
		// join-gate must never depend on whether the notification itself
		// gets hidden) — this only cleans up the visible chat message.
		//
		// BlockJoinViaLink/BlockMemberAdded (2026-08-18) split this same
		// message the way DigiAnti's panel does. Telegram gives only one
		// signal to tell the two cases apart: whether the message's own
		// sender is the (single) joining user — a self-join, typically via
		// invite link — versus anyone else, who must have added them.
		selfJoin := len(m.NewChatMembers) == 1 && m.From != nil && m.From.ID == m.NewChatMembers[0].ID
		if settings, ok := getGroupSettings(); ok &&
			(settings.EffectiveLock(topicID, "tgservice", settings.BlockTelegramService) ||
				(selfJoin && settings.EffectiveLock(topicID, "join_via_link", settings.BlockJoinViaLink)) ||
				(!selfJoin && settings.EffectiveLock(topicID, "member_added", settings.BlockMemberAdded))) {
			if err := d.publishDelete(ctx, snapOrNil(), m.From.ID, anonymous, m.Chat.ID, m.MessageID); err != nil {
				return err
			}
		}
		return nil
	}

	if m.LeftChatMember != nil {
		if err := d.publishChatActionVia(ctx, updateID, m.Chat.ID, m.LeftChatMember.ID, "leave", chatActionJoinInfo{
			Username:  m.LeftChatMember.Username,
			FirstName: m.LeftChatMember.FirstName,
		}, chatActionAdminInfo{}, m.Date); err != nil {
			return err
		}
		// Same service-message cleanup as the join case above ("X left" /
		// "X was removed").
		if settings, ok := getGroupSettings(); ok && settings.EffectiveLock(topicID, "tgservice", settings.BlockTelegramService) {
			if err := d.publishDelete(ctx, snapOrNil(), m.From.ID, anonymous, m.Chat.ID, m.MessageID); err != nil {
				return err
			}
		}
		return nil
	}

	if m.PinnedMessage != nil {
		if err := d.publishChatAction(ctx, updateID, m.Chat.ID, m.From.ID, "pin", m.Date); err != nil {
			return err
		}
		// قفل سرویس تلگرام / سنجاق: clean up the "pinned a message" service
		// notification itself when either the general service-message lock
		// or the new dedicated pin lock (plan 089 Phase 1) is on.
		//
		// Found 2026-08-16 while adding BlockPin: this delete call passed
		// updateID (the NATS/Bot-API update sequence number) where
		// publishDelete's own signature wants messageID — an unrelated
		// number, so this has never actually deleted the intended service
		// notification. Fixed to m.MessageID, the pin service message's own
		// id, alongside adding the new toggle.
		if settings, ok := getGroupSettings(); ok && (settings.EffectiveLock(topicID, "tgservice", settings.BlockTelegramService) || settings.EffectiveLock(topicID, "pin", settings.BlockPin)) {
			if err := d.publishDelete(ctx, snapOrNil(), m.From.ID, anonymous, m.Chat.ID, m.MessageID); err != nil {
				return err
			}
		}
		return nil
	}

	// ویدیو چت: any of the four video-chat service-message fields marks
	// this whole message as a video-chat notification — same structural
	// check-and-delete shape as pin above, no other content to route.
	if m.VideoChatStarted != nil || m.VideoChatEnded != nil || m.VideoChatScheduled != nil || m.VideoChatParticipantsInvited != nil {
		if settings, ok := getGroupSettings(); ok && (settings.EffectiveLock(topicID, "tgservice", settings.BlockTelegramService) || settings.EffectiveLock(topicID, "video_chat", settings.BlockVideoChat)) {
			if err := d.publishDelete(ctx, snapOrNil(), m.From.ID, anonymous, m.Chat.ID, m.MessageID); err != nil {
				return err
			}
		}
		return nil
	}

	// کامیونیتی (Bot API 10.2): this chat was added to or removed from a
	// Community. Identical structural check-and-delete shape as video
	// chat above — presence of either field is the whole signal, and
	// there is nothing else in the message to route.
	if m.CommunityChatAdded != nil || m.CommunityChatRemoved != nil {
		if settings, ok := getGroupSettings(); ok && (settings.EffectiveLock(topicID, "tgservice", settings.BlockTelegramService) || settings.EffectiveLock(topicID, "community", settings.BlockCommunity)) {
			if err := d.publishDelete(ctx, snapOrNil(), m.From.ID, anonymous, m.Chat.ID, m.MessageID); err != nil {
				return err
			}
		}
		return nil
	}

	// Poll/contact/location carry no file_id and have no NSFW-scan
	// relevance, so they skip the file-based media pipeline entirely —
	// just a structural lock check, same delete-before-publish treatment.
	if m.Poll != nil {
		if settings, ok := getGroupSettings(); ok && settings.EffectiveLock(topicID, "poll", settings.BlockPoll) {
			if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, "media.poll"); err != nil {
				return err
			}
		}
		return nil
	}
	if m.Contact != nil {
		if settings, ok := getGroupSettings(); ok && settings.EffectiveLock(topicID, "contact", settings.BlockContact) {
			if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, "media.contact"); err != nil {
				return err
			}
		}
		return nil
	}
	if m.Location != nil {
		if settings, ok := getGroupSettings(); ok && settings.EffectiveLock(topicID, "location", settings.BlockLocation) {
			if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, "media.location"); err != nil {
				return err
			}
		}
		return nil
	}
	if m.Dice != nil {
		if settings, ok := getGroupSettings(); ok && settings.EffectiveLock(topicID, "dice", settings.BlockDice) {
			if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, "media.dice"); err != nil {
				return err
			}
		}
		return nil
	}
	if m.Venue != nil {
		if settings, ok := getGroupSettings(); ok && settings.EffectiveLock(topicID, "venue", settings.BlockVenue) {
			if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, "media.venue"); err != nil {
				return err
			}
		}
		return nil
	}
	if m.Game != nil {
		if settings, ok := getGroupSettings(); ok && settings.EffectiveLock(topicID, "game", settings.BlockGame) {
			if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, "media.game"); err != nil {
				return err
			}
		}
		return nil
	}
	if m.Story != nil {
		if settings, ok := getGroupSettings(); ok && settings.EffectiveLock(topicID, "story", settings.BlockStory) {
			if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, "content.story"); err != nil {
				return err
			}
		}
		return nil
	}
	// Giveaway is one logical content type spread across 4 JSON keys: the
	// scheduled giveaway message itself, plus its own service-message
	// variants (created/winners/completed) — all gated on the same lock.
	if m.Giveaway != nil || m.GiveawayCreated != nil || m.GiveawayWinners != nil || m.GiveawayCompleted != nil {
		if settings, ok := getGroupSettings(); ok && settings.EffectiveLock(topicID, "giveaway", settings.BlockGiveaway) {
			if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, "content.giveaway"); err != nil {
				return err
			}
		}
		return nil
	}
	// Checklist is one logical content type spread across 3 JSON keys:
	// the checklist message itself, plus its own task-update service
	// messages — all gated on the same lock.
	if m.Checklist != nil || m.ChecklistTasksDone != nil || m.ChecklistTasksAdded != nil {
		if settings, ok := getGroupSettings(); ok && settings.EffectiveLock(topicID, "checklist", settings.BlockChecklist) {
			if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, "content.checklist"); err != nil {
				return err
			}
		}
		return nil
	}

	// ── Media ─────────────────────────────────────────────────────────────────
	mediaType := d.detectMedia(m)
	if mediaType != "" {
		// اسپویلر (plan 089 Phase 1): has_media_spoiler applies to photo/
		// video/gif regardless of which specific media-type lock is set,
		// so it's checked ahead of structuralMediaLocked rather than folded
		// into it.
		if m.HasMediaSpoiler {
			if settings, ok := getGroupSettings(); ok && settings.EffectiveLock(topicID, "spoiler", settings.BlockSpoiler) {
				if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, "content.spoiler"); err != nil {
					return err
				}
				return nil
			}
		}
		// Locked media types are deleted outright, never even reach
		// nsfw-scanner — there's nothing to scan in a deleted message.
		if settings, ok := getGroupSettings(); ok && structuralMediaLocked(mediaType, settings, topicID) {
			if err := d.publishPolicyOrDelete(ctx, snapOrNil(), m.Chat.ID, m.From.ID, anonymous, m.MessageID, mediaTypeToPolicyKey(mediaType)); err != nil {
				return err
			}
			return nil
		}
		if err := d.publishMedia(ctx, updateID, m, mediaType); err != nil {
			return err
		}
		// رسانه موقت (plan 089 Phase 2): a not-otherwise-locked media
		// message still gets auto-deleted after TempMediaSecs when the
		// group has opted in — Telegram's Bot API has no native
		// "this user's media self-destructs" primitive, so this
		// reimplements the same end-user-visible effect via the existing
		// delay-delete mechanism instead.
		if settings, ok := getGroupSettings(); ok && settings.TempMediaSecs != nil && *settings.TempMediaSecs > 0 {
			if err := d.publishDelayedDelete(ctx, snapOrNil(), m.From.ID, anonymous, m.Chat.ID, m.MessageID, *settings.TempMediaSecs); err != nil {
				return err
			}
		}
		// Media with caption might also need text analysis
		if m.Caption != "" {
			if err := d.routeText(ctx, updateID, m, m.Caption, botLabel); err != nil {
				return err
			}
		}
		return nil
	}

	// ── Text ──────────────────────────────────────────────────────────────────
	if m.Text != "" {
		return d.routeText(ctx, updateID, m, m.Text, botLabel)
	}
	return nil
}

// needsForwardMetadataAnalysis identifies forwarded messages that will not
// naturally reach routeText later. Text forwards and captioned media already
// take the ordinary route and must not be published twice.
func needsForwardMetadataAnalysis(m *rawMessage) bool {
	return m != nil && m.isForwarded() && m.Text == "" && m.Caption == ""
}

// entitiesForText picks the entity list matching which of m.Text/m.Caption
// the caller is routing. Found 2026-08-16 while wiring plan 089 Phase 2's
// entity-based content locks: every entity-based rule (MentionRule, and
// now numbers/code/bold/italic/plain-text) always used m.Entities, even
// when text is m.Caption — a captioned media message's own formatting
// lives in caption_entities, a completely separate list Telegram sends,
// silently leaving those rules blind (or wrong) for any captioned media
// until this fix.
func entitiesForText(m *rawMessage, text string) []rawEntity {
	if m.Caption != "" && text == m.Caption {
		return m.CaptionEntities
	}
	return m.Entities
}

func (d *Dispatcher) routeText(ctx context.Context, updateID int64, m *rawMessage, text, botLabel string) error {
	// Daily message count, for /info's "پیام‌های امروز" / "رتبه در تعداد
	// پیام" — keyed by the message's own date so a burst of late-arriving
	// updates still lands on the right day.
	day := time.Unix(m.Date, 0).UTC().Format("2006-01-02")
	_ = d.redis.IncrMessageCount(ctx, m.Chat.ID, m.From.ID, day, 48*time.Hour)

	entities := toSharedEntities(entitiesForText(m, text))

	base := models.TextEvent{
		UpdateID:          updateID,
		MessageID:         m.MessageID,
		ChatID:            m.Chat.ID,
		UserID:            m.From.ID,
		Username:          m.From.Username,
		Text:              text,
		Date:              m.Date,
		Entities:          entities,
		IsForwarded:       m.isForwarded(),
		ForwardSource:     forwardSourceIdentity(m.ForwardOrigin),
		ForwardOriginType: forwardOriginType(m.ForwardOrigin),
		IsInlineBot:       m.isInlineBot(),
		MessageThreadID:   m.MessageThreadID,
		DispatchedAtUS:    time.Now().UnixMicro(),
		// See models.TextEvent.IsAnonymousAdmin's own doc comment — this is
		// the permission-recognition fix; BlockAnonymousAdmin's own
		// m.SenderChat != nil check just above (line ~298) is unrelated and
		// left untouched.
		IsAnonymousAdmin: m.isAnonymousAdminSender(),
		// Which bot received this message. Previously set only on the
		// private-chat path, so every group command arrived with it empty —
		// and any handler that needed to know which bot it was speaking as
		// resolved bot id 0. That is what made «ربات» report "no admin
		// rights" in a group where the bot is plainly an administrator: the
		// getChatMember lookup ran for user 0.
		BotLabel: botLabel,
	}

	var cmd, args string
	var languages []string
	if isCommandCandidate(text) {
		languages = d.commandLanguages(ctx, m.Chat.ID)
		cmd, args = parseCommandForLanguages(text, languages...)
	} else if first, rest := splitFirstToken(text); first != "" && d.redis != nil {
		// Not a recognized global trigger and no "/"-style prefix — but a
		// per-group custom alias (/setcommandword, «کلمه دستور») is always a
		// single bare word by construction, and isCommandCandidate has no
		// way to know about it (it only knows the global catalog). Found
		// live 2026-09-05: an admin sets «کلمه دستور پینگ تست‌پینگ», gets a
		// success confirmation with no mention of any prefix requirement,
		// then typing bare «تست‌پینگ» silently does nothing while
		// «/تست‌پینگ» works — because this whole block used to never run
		// for the bare form. One extra Redis HGET (not a full settings
		// fetch) against the raw first token, same cost class as the
		// IncrMessageCount call already made unconditionally above.
		if id, found, err := d.redis.ResolveGroupCommandTrigger(ctx, m.Chat.ID, first); err == nil && found {
			cmd, args = id, rest
			languages = []string{"en", "fa"}
		}
	}

	// Forwarded text that happens to begin with /command is still forwarded
	// content, not an instruction from the local sender. Executing it as a
	// command both bypassed ForwardedRule and could trigger an operation the
	// sender never typed. Keep it on SubjectText so analyzer applies the
	// forwarded-message policy instead.
	if cmd != "" && commandMayExecute(m) {
		if id, ok := commands.ResolveForGroupLanguages(ctx, d.redis, m.Chat.ID, cmd, languages...); ok {
			commandsRouted.WithLabelValues(string(id)).Inc()
			spec, _ := commands.Get(id)

			if spec.Route == commands.RouteUtility {
				evt := models.UtilityEvent{TextEvent: base, Command: string(id), Args: args}
				return d.pub.Publish(ctx, models.SubjectUtility, evt)
			}

			var targetID, replyToID int64
			var replyPhotoFileID, replyCaption, replyText, replyMediaType, replyMediaUniqueID string
			if m.ReplyToMessage != nil {
				if m.ReplyToMessage.From != nil {
					targetID = m.ReplyToMessage.From.ID
				}
				replyToID = m.ReplyToMessage.MessageID
				replyPhotoFileID = largestPhotoFileID(m.ReplyToMessage.Photo)
				replyCaption = m.ReplyToMessage.Caption
				replyText = m.ReplyToMessage.Text
				replyMediaType, replyMediaUniqueID = replyMediaIdentity(m.ReplyToMessage)
			}
			evt := models.CommandEvent{
				TextEvent:          base,
				Command:            string(id),
				Args:               args,
				TargetID:           targetID,
				ReplyToID:          replyToID,
				ReplyPhotoFileID:   replyPhotoFileID,
				ReplyCaption:       replyCaption,
				ReplyText:          replyText,
				ReplyMediaType:     replyMediaType,
				ReplyMediaUniqueID: replyMediaUniqueID,
				LanguageCode:       m.From.LanguageCode,
			}
			return d.pub.Publish(ctx, models.SubjectCommand, evt)
		}
	}

	return d.pub.Publish(ctx, models.SubjectText, base)
}

func commandMayExecute(m *rawMessage) bool {
	return m != nil && !m.isForwarded()
}

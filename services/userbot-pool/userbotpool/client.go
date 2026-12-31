package userbotpool

import (
	"context"
	"strings"
	"sync"

	"github.com/go-faster/errors"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/deeplink"
	"github.com/gotd/td/telegram/message"
	"github.com/gotd/td/telegram/message/html"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// maxFloodWaitRetries caps withFloodWait's retry loop — 2026-08-30 explicit
// user request: "سیستم هوشمند برای flood wait ... وقتی بهش میرسی منتظر
// بمونی تا تموم بشه" (don't just fail on FLOOD_WAIT, wait it out). A cap
// still exists so a persistently misbehaving call can't block a caller
// forever; five real Telegram-dictated waits in a row would already be an
// unusual amount of throttling.
const maxFloodWaitRetries = 5

// withFloodWait runs fn, and on a FLOOD_WAIT error sleeps exactly the
// duration Telegram asked for (gotd/td's own tgerr.FloodWait — the
// project's chosen library already ships this, no need to hand-parse the
// RPC error) before retrying, instead of surfacing the error immediately.
// Every raw MTProto call in this file goes through this, not just
// SendMessage: found live that messages.getDialogs floods just as easily
// under rapid successive ops as messages.sendMessage does.
func withFloodWait(ctx context.Context, fn func() error) error {
	var err error
	for range maxFloodWaitRetries {
		err = fn()
		if err == nil {
			return nil
		}
		isFlood, waitErr := tgerr.FloodWait(ctx, err)
		if !isFlood {
			return waitErr
		}
	}
	return errors.Wrap(err, "gave up after repeated FLOOD_WAIT retries")
}

// Client wraps a connected, authenticated telegram.Client with the small
// set of operations Phase 0 needs: join a group by invite link, check
// whether this account is an admin of a channel/supergroup, and send a
// plain text message into it. Everything else gotd/td exposes (media,
// polls, ...) is deliberately not wrapped here — add it when a real phase
// needs it, not speculatively.
type Client struct {
	raw      *tg.Client
	sender   *message.Sender
	selfID   int64
	username string

	channelMu    sync.Mutex
	channelCache map[int64]*tg.InputChannel
}

// newClient wraps an already-connected *telegram.Client (must be called
// from inside client.Run, same as every gotd/td example) and resolves the
// account's own numeric Telegram user ID — needed for
// shared/botregistry.RecordGroupMembership's botID argument and for the
// admin self-check.
func newClient(ctx context.Context, tgClient *telegram.Client) (*Client, error) {
	raw := tgClient.API()
	self, err := tgClient.Self(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "resolve self")
	}
	return &Client{
		raw:          raw,
		sender:       message.NewSender(raw),
		selfID:       self.ID,
		username:     self.Username,
		channelCache: make(map[int64]*tg.InputChannel),
	}, nil
}

func (c *Client) cacheChannel(ch *tg.InputChannel) {
	c.channelMu.Lock()
	c.channelCache[ch.ChannelID] = ch
	c.channelMu.Unlock()
}

// SelfID is this account's own numeric Telegram user ID.
func (c *Client) SelfID() int64 { return c.selfID }

// Username is this account's public @username, or "" if it doesn't have
// one — used only for the shared/pgstore.bots row (UpsertBotRegistry),
// purely informational there.
func (c *Client) Username() string { return c.username }

// JoinByInvite follows a t.me invite link (t.me/+hash, t.me/joinchat/hash,
// or a bare hash) and returns the resulting group's numeric chat ID —
// something only a real user account can do; a Bot-API bot can never
// self-join, it must always be added by a human admin.
func (c *Client) JoinByInvite(ctx context.Context, invite string) (groupID int64, title string, channel *tg.InputChannel, err error) {
	var updates tg.UpdatesClass
	err = withFloodWait(ctx, func() error {
		var innerErr error
		updates, innerErr = c.sender.JoinLink(ctx, invite)
		return innerErr
	})
	if err != nil {
		return 0, "", nil, errors.Wrap(err, "join by invite")
	}
	ch, ok := extractChannel(updates)
	if !ok {
		return 0, "", nil, errors.New("join succeeded but no channel found in the resulting updates")
	}
	channel = &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}
	c.cacheChannel(channel)
	return ch.ID, ch.Title, channel, nil
}

// extractChannel pulls the first *tg.Channel out of an Updates payload's
// Chats list — JoinLink's own return type (tg.UpdatesClass) doesn't give a
// typed accessor for this, so every caller that needs the joined group's
// identity has to do this same unwrap.
func extractChannel(u tg.UpdatesClass) (*tg.Channel, bool) {
	var chats []tg.ChatClass
	switch v := u.(type) {
	case *tg.Updates:
		chats = v.Chats
	case *tg.UpdatesCombined:
		chats = v.Chats
	default:
		return nil, false
	}
	for _, c := range chats {
		if ch, ok := c.(*tg.Channel); ok {
			return ch, true
		}
	}
	return nil, false
}

// JoinOrResolve is JoinByInvite, falling back to a plain resolve when this
// account is already a participant (an earlier attempt, or added some
// other way) — the join itself fails in that case, but the group's
// identity can still be resolved from the invite without joining again.
// Extracted 2026-08-31 from two independent copies of this exact fallback
// (agent.go's "join_invite" op, service.go's startup joinAndRegister) that
// had drifted — only one of the two converted the returned bare channel ID
// to this project's -100-prefixed chat_id convention before persisting it,
// which is what caused the stray duplicate group rows found live that
// day. One implementation now, used by both.
func (c *Client) JoinOrResolve(ctx context.Context, invite string) (groupID int64, title string, channel *tg.InputChannel, err error) {
	groupID, title, channel, err = c.JoinByInvite(ctx, invite)
	if err == nil {
		return groupID, title, channel, nil
	}
	if !strings.Contains(err.Error(), "USER_ALREADY_PARTICIPANT") {
		return 0, "", nil, err
	}
	return c.ResolveInvite(ctx, invite)
}

// JoinPublicUsername resolves a public group's own @username (no leading
// "@") and joins it via channels.joinChannel — the correct MTProto
// mechanism for a group that already has a public username, as opposed
// to JoinByInvite's private-invite-hash path (messages.importChatInvite).
//
// Added 2026-09-09: /installhelper always created a fresh
// createChatInviteLink and joined via that hash, even for a group that
// already has a public username — found live, this self-hosted Bot API
// server's invite-hash links for an already-public group came back
// INVITE_HASH_EXPIRED on the very first join attempt, every single time,
// even brand-new links (not a "the link went stale" problem — the
// mechanism itself doesn't work reliably for this case on this server).
// A public group's own username is a simpler, always-available join path
// that sidesteps invite-link generation — and any quirk in it — entirely.
// installhelper.go now prefers this path whenever the target group has a
// username, falling back to the invite-link path only when it doesn't.
func (c *Client) JoinPublicUsername(ctx context.Context, username string) (groupID int64, title string, channel *tg.InputChannel, err error) {
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	if username == "" {
		return 0, "", nil, errors.New("join public username: empty username")
	}
	var result tg.MessagesChatInviteJoinResultClass
	err = withFloodWait(ctx, func() error {
		resolved, resolveErr := c.raw.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: username})
		if resolveErr != nil {
			return resolveErr
		}
		peerChannel, ok := resolved.Peer.(*tg.PeerChannel)
		if !ok {
			return errors.New("resolved username is not a channel/supergroup")
		}
		var ch *tg.Channel
		for _, resolvedChat := range resolved.Chats {
			if channelVal, ok := resolvedChat.(*tg.Channel); ok && channelVal.ID == peerChannel.ChannelID {
				ch = channelVal
				break
			}
		}
		if ch == nil {
			return errors.New("resolved username has no matching channel with an access hash")
		}
		input := &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}
		joinResult, joinErr := c.raw.ChannelsJoinChannel(ctx, input)
		if joinErr != nil {
			return joinErr
		}
		result = joinResult
		return nil
	})
	if err != nil {
		return 0, "", nil, errors.Wrap(err, "join public username")
	}
	joinedOk, isOk := result.(*tg.MessagesChatInviteJoinResultOk)
	if !isOk {
		// *tg.MessagesChatInviteJoinResultWebView (a join gated behind a
		// webview flow this account can't complete headlessly) or an
		// unrecognized future variant — surfaced as a clear error rather
		// than silently treated as success.
		return 0, "", nil, errors.Errorf("join did not complete immediately (got %T) — this group's join flow needs manual handling", result)
	}
	ch, ok := extractChannel(joinedOk.Updates)
	if !ok {
		return 0, "", nil, errors.New("join succeeded but no channel found in the resulting updates")
	}
	channel = &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}
	c.cacheChannel(channel)
	return ch.ID, ch.Title, channel, nil
}

// InviteUserByUsername resolves username (a bare @handle, no leading "@")
// to a real Telegram user and adds them to channel via
// channels.inviteToChannel — the one MTProto call this project has a real
// use for that a Bot-API bot could never make itself (a bot can't add
// itself, or anyone else, to a chat; only a real account can). Used
// 2026-08-31 to bring the fleet's own Bot-API bot into the support group
// every userbot account now always joins on startup (explicit user
// request: "user bot ها همیشه باید اینجا جوین باشن و api bot رو هم اضافه
// کن بهش"). Treats USER_ALREADY_PARTICIPANT as success, not an error —
// this runs on every startup, and the bot being there already from a
// previous run is the expected steady state, not a failure.
func (c *Client) InviteUserByUsername(ctx context.Context, channel *tg.InputChannel, username string) error {
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	if username == "" {
		return errors.New("invite user: empty username")
	}
	err := withFloodWait(ctx, func() error {
		resolved, resolveErr := c.raw.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: username})
		if resolveErr != nil {
			return resolveErr
		}
		peerUser, ok := resolved.Peer.(*tg.PeerUser)
		if !ok {
			return errors.New("resolved username is not a user")
		}
		var inputUser *tg.InputUser
		for _, u := range resolved.Users {
			if user, ok := u.(*tg.User); ok && user.ID == peerUser.UserID {
				inputUser = &tg.InputUser{UserID: user.ID, AccessHash: user.AccessHash}
				break
			}
		}
		if inputUser == nil {
			return errors.New("resolved username has no matching user with an access hash")
		}
		_, inviteErr := c.raw.ChannelsInviteToChannel(ctx, &tg.ChannelsInviteToChannelRequest{
			Channel: channel,
			Users:   []tg.InputUserClass{inputUser},
		})
		return inviteErr
	})
	if err != nil && !strings.Contains(err.Error(), "USER_ALREADY_PARTICIPANT") {
		return errors.Wrap(err, "invite user")
	}
	return nil
}

// IsAdmin reports whether this account currently holds admin (or creator)
// rights in channel — checked via channels.getParticipant on self, the
// same call Telegram's own clients use to render a member's role.
func (c *Client) IsAdmin(ctx context.Context, channel *tg.InputChannel) (bool, error) {
	var resp *tg.ChannelsChannelParticipant
	err := withFloodWait(ctx, func() error {
		var innerErr error
		resp, innerErr = c.raw.ChannelsGetParticipant(ctx, &tg.ChannelsGetParticipantRequest{
			Channel:     channel,
			Participant: &tg.InputPeerSelf{},
		})
		return innerErr
	})
	if err != nil {
		return false, errors.Wrap(err, "get participant")
	}
	switch resp.Participant.(type) {
	case *tg.ChannelParticipantAdmin, *tg.ChannelParticipantCreator:
		return true, nil
	default:
		return false, nil
	}
}

// LeaveChannel leaves channel/supergroup — added 2026-09-04 for the
// "leave_chat" agent op, itself added so a live forced-join test could
// exercise the real join-time gate end to end: strip an account's own
// group membership, confirm the gate fires when it re-triggers a join
// event, join the required channel, rejoin, confirm it's now let through.
// No prior caller in this codebase needed to leave a chat on purpose —
// every other flow only ever joins.
func (c *Client) LeaveChannel(ctx context.Context, channel *tg.InputChannel) error {
	err := withFloodWait(ctx, func() error {
		_, innerErr := c.raw.ChannelsLeaveChannel(ctx, channel)
		return innerErr
	})
	if err != nil {
		return errors.Wrap(err, "leave channel")
	}
	return nil
}

// SendMessage posts text into channel, parsed as HTML the same way every
// Bot-API send in this project already renders it (STYLE.md's <b>/<code>/
// <i> convention) — found live (2026-08-31): this used to call .Text
// (literal, unparsed) instead of .StyledText(html.String(...)), so every
// locale-driven message this account posted (its own /ping reply
// included) showed raw "<b>...</b>" tags instead of bold text. nil
// resolver: this project's own locale strings never contain an
// <a href="tg://user?id=...">-style mention link, the only HTML this
// parser needs a resolver for.
func (c *Client) SendMessage(ctx context.Context, channel *tg.InputChannel, text string) error {
	return c.SendMessageReply(ctx, channel, text, 0)
}

// SendMessageReply is SendMessage with an optional reply-to-message-id
// (0 means no reply, identical to SendMessage's own behavior) — added
// 2026-09-04 for the "send_message" agent op's new optional
// "reply_to_message_id" field, needed by cmd/simulate's fleet-immunity
// battery: every real ban/kick/mute/warn trigger word in this codebase
// resolves its target off a reply-to (see handler.go's ReplyToMessageID
// handling), so a userbot account issuing one of those commands against
// another account has no other way to name its target.
func (c *Client) SendMessageReply(ctx context.Context, channel *tg.InputChannel, text string, replyToMessageID int) error {
	peer := &tg.InputPeerChannel{ChannelID: channel.ChannelID, AccessHash: channel.AccessHash}
	err := withFloodWait(ctx, func() error {
		// RequestBuilder.Reply (promoted from the embedded Builder) returns a
		// plain *Builder, not *RequestBuilder, so this branches instead of
		// reassigning a single typed variable across both paths.
		if replyToMessageID != 0 {
			_, innerErr := c.sender.To(peer).Reply(replyToMessageID).StyledText(ctx, html.String(nil, text))
			return innerErr
		}
		_, innerErr := c.sender.To(peer).StyledText(ctx, html.String(nil, text))
		return innerErr
	})
	// go-faster/errors.Wrap always returns non-nil, even wrapping a nil err
	// (matching fmt.Errorf with a nil %w) — found live (2026-08-31): every
	// send_message call was reporting failure back to its caller even when
	// the message sent fine, because this used to wrap err unconditionally
	// instead of only on the non-nil path every other method in this file
	// already guards for (see JoinByInvite/ResolveInvite/ReadRecent/etc.
	// just above and below).
	if err != nil {
		return errors.Wrap(err, "send message")
	}
	return nil
}

// extractMessageID pulls the freshly-sent message's own ID out of an
// Updates payload — needed by SendMessageGetID because message.Sender's
// StyledText (like JoinLink) hands back only the raw tg.UpdatesClass union,
// no typed accessor. Unlike extractChannel (which scans .Chats), a sent
// message shows up in the .Updates list as a *tg.UpdateNewChannelMessage
// (this account only ever sends into channels/supergroups, never a plain
// chat) wrapping a *tg.Message — the same "type-switch the union, then
// range and type-assert its slice" shape extractChannel already uses.
func extractMessageID(u tg.UpdatesClass) (int, bool) {
	var updates []tg.UpdateClass
	switch v := u.(type) {
	case *tg.Updates:
		updates = v.Updates
	case *tg.UpdatesCombined:
		updates = v.Updates
	default:
		return 0, false
	}
	for _, upd := range updates {
		newMsg, ok := upd.(*tg.UpdateNewChannelMessage)
		if !ok {
			continue
		}
		msg, ok := newMsg.Message.(*tg.Message)
		if !ok {
			continue
		}
		return msg.ID, true
	}
	return 0, false
}

// SendMessageGetID is SendMessage plus the sent message's own ID — needed
// by the "ping_reply" agent op so it can EditMessage the exact same
// placeholder in place with the final measured-latency text, instead of
// (as this used to) sending a second, separate message (2026-08-31,
// explicit user correction: "اون پیام دوم باید به صورت edit بده" — that
// second message should be an edit). Plain SendMessage still exists
// unchanged for every caller that has no reason to know the sent message's
// ID.
func (c *Client) SendMessageGetID(ctx context.Context, channel *tg.InputChannel, text string) (messageID int, err error) {
	peer := &tg.InputPeerChannel{ChannelID: channel.ChannelID, AccessHash: channel.AccessHash}
	var updates tg.UpdatesClass
	err = withFloodWait(ctx, func() error {
		var innerErr error
		updates, innerErr = c.sender.To(peer).StyledText(ctx, html.String(nil, text))
		return innerErr
	})
	// go-faster/errors.Wrap always returns non-nil even wrapping a nil err —
	// see SendMessage's own doc comment for the live incident this guards
	// against. Only wrap on the actual failure path.
	if err != nil {
		return 0, errors.Wrap(err, "send message")
	}
	id, ok := extractMessageID(updates)
	if !ok {
		return 0, errors.New("send succeeded but no message found in the resulting updates")
	}
	return id, nil
}

// EditMessage rewrites an already-sent message's text in place — the real
// MTProto equivalent of the Bot-API's editMessageText, which
// action-worker's own ActionPing case already uses for exactly this
// placeholder-then-reveal pattern (see worker.go). Same StyledText HTML
// parsing as SendMessage, for the same reason (STYLE.md's <b>/<code>/<i>
// convention).
func (c *Client) EditMessage(ctx context.Context, channel *tg.InputChannel, messageID int, text string) error {
	peer := &tg.InputPeerChannel{ChannelID: channel.ChannelID, AccessHash: channel.AccessHash}
	err := withFloodWait(ctx, func() error {
		_, innerErr := c.sender.To(peer).Edit(messageID).StyledText(ctx, html.String(nil, text))
		return innerErr
	})
	// Only wrap on the non-nil path — go-faster/errors.Wrap always returns
	// non-nil even given a nil err, the same gotcha SendMessage's own doc
	// comment already flags; do not reintroduce it here.
	if err != nil {
		return errors.Wrap(err, "edit message")
	}
	return nil
}

// inviteHash extracts the raw invite hash from a t.me/+..., t.me/joinchat/...,
// or tg://join?invite=... link — the same extraction telegram/message's own
// JoinLink uses internally (unexported there), needed again here because
// messages.checkChatInvite takes just the hash, not the full link.
func inviteHash(link string) string {
	hash := link
	if deeplink.IsDeeplinkLike(link) {
		if l, err := deeplink.Expect(link, deeplink.Join); err == nil {
			hash = l.Args.Get("invite")
		}
	}
	return hash
}

// ResolveInvite looks up the group an invite link points to without
// joining it — needed when JoinByInvite comes back USER_ALREADY_PARTICIPANT
// (this account already joined it, e.g. from an earlier attempt), since
// that error carries no group identity of its own.
func (c *Client) ResolveInvite(ctx context.Context, invite string) (groupID int64, title string, channel *tg.InputChannel, err error) {
	var resp tg.ChatInviteClass
	err = withFloodWait(ctx, func() error {
		var innerErr error
		resp, innerErr = c.raw.MessagesCheckChatInvite(ctx, inviteHash(invite))
		return innerErr
	})
	if err != nil {
		return 0, "", nil, errors.Wrap(err, "check chat invite")
	}
	already, ok := resp.(*tg.ChatInviteAlready)
	if !ok {
		return 0, "", nil, errors.Errorf("invite did not resolve to an already-joined chat (got %T) — join it first", resp)
	}
	ch, ok := already.Chat.(*tg.Channel)
	if !ok {
		return 0, "", nil, errors.Errorf("resolved chat is not a channel/supergroup (got %T)", already.Chat)
	}
	channel = &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}
	c.cacheChannel(channel)
	return ch.ID, ch.Title, channel, nil
}

// ResolveChannel looks up the InputChannel (numeric ID + access hash) for a
// channel/supergroup this account already belongs to, given only its bare
// numeric ID (agent.go's ops receive a Bot-API-style chat_id, not a hash —
// MTProto has no "get channel by ID" call without one). Checks channelCache
// first — found live on the first real test batch: calling
// messages.getDialogs on every single send_message/read_recent op (the
// original, cache-less version of this method) hit Telegram's own
// FLOOD_WAIT within seconds of back-to-back ops, silently failing most of
// a rapid test sequence. A cache hit needs zero MTProto calls; only a
// cache miss (a channel never seen via JoinByInvite/ResolveInvite/an
// earlier ResolveChannel) falls back to scanning the first page of
// dialogs.
func (c *Client) ResolveChannel(ctx context.Context, channelID int64) (*tg.InputChannel, error) {
	c.channelMu.Lock()
	cached, ok := c.channelCache[channelID]
	c.channelMu.Unlock()
	if ok {
		return cached, nil
	}

	var resp tg.MessagesDialogsClass
	err := withFloodWait(ctx, func() error {
		var innerErr error
		resp, innerErr = c.raw.MessagesGetDialogs(ctx, &tg.MessagesGetDialogsRequest{
			OffsetPeer: &tg.InputPeerEmpty{},
			Limit:      100,
		})
		return innerErr
	})
	if err != nil {
		return nil, errors.Wrap(err, "get dialogs")
	}
	var chats []tg.ChatClass
	switch v := resp.(type) {
	case *tg.MessagesDialogs:
		chats = v.Chats
	case *tg.MessagesDialogsSlice:
		chats = v.Chats
	default:
		return nil, errors.New("unexpected dialogs response type")
	}
	for _, ch := range chats {
		if channel, ok := ch.(*tg.Channel); ok && channel.ID == channelID {
			input := &tg.InputChannel{ChannelID: channel.ID, AccessHash: channel.AccessHash}
			c.cacheChannel(input)
			return input, nil
		}
	}
	return nil, errors.Errorf("channel %d not found among this account's first 100 dialogs — is it a member? (try join_invite first)", channelID)
}

// RecentMessage is agent.go's "read_recent" op's simplified view of a
// Telegram message — just enough to see what actually happened in the
// group (including a Bot-API bot's own reply), not a full MTProto mirror.
// Buttons (2026-08-31, explicit user request: "دکمه‌های موجود /panel رو
// زنده تست کن" — live-test /panel's actual buttons) lets a caller see
// what's clickable on a message without a second round trip, and gives
// "click_button" (agent.go) the exact Data bytes it needs — Telegram's
// own callback_data is opaque, not something a caller could otherwise
// reconstruct correctly.
type RecentMessage struct {
	ID      int            `json:"id"`
	FromID  int64          `json:"from_id,omitempty"`
	Text    string         `json:"text"`
	Date    int            `json:"date"`
	Buttons [][]ButtonInfo `json:"buttons,omitempty"`
}

// ButtonInfo is one inline keyboard button — only the callback kind
// (KeyboardButtonCallback) is surfaced, since that's the only kind
// click_button can actually press; a URL button has nothing to "click"
// via MTProto in the same sense.
type ButtonInfo struct {
	Text string `json:"text"`
	Data string `json:"data"`
}

// ReadRecent fetches the most recent messages (newest first) posted in
// channel — how a test command sent via SendMessage gets checked: read
// what the group looked like right after sending it.
func (c *Client) ReadRecent(ctx context.Context, channel *tg.InputChannel, limit int) ([]RecentMessage, error) {
	peer := &tg.InputPeerChannel{ChannelID: channel.ChannelID, AccessHash: channel.AccessHash}
	var resp tg.MessagesMessagesClass
	err := withFloodWait(ctx, func() error {
		var innerErr error
		resp, innerErr = c.raw.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{
			Peer:  peer,
			Limit: limit,
		})
		return innerErr
	})
	if err != nil {
		return nil, errors.Wrap(err, "get history")
	}

	var raw []tg.MessageClass
	switch v := resp.(type) {
	case *tg.MessagesMessages:
		raw = v.Messages
	case *tg.MessagesMessagesSlice:
		raw = v.Messages
	case *tg.MessagesChannelMessages:
		raw = v.Messages
	default:
		return nil, errors.New("unexpected history response type")
	}

	out := make([]RecentMessage, 0, len(raw))
	for _, m := range raw {
		msg, ok := m.(*tg.Message)
		if !ok {
			continue
		}
		var fromID int64
		if p, ok := msg.FromID.(*tg.PeerUser); ok {
			fromID = p.UserID
		}
		out = append(out, RecentMessage{
			ID: msg.ID, FromID: fromID, Text: msg.Message, Date: msg.Date,
			Buttons: extractButtons(msg.ReplyMarkup),
		})
	}
	return out, nil
}

// extractButtons pulls every KeyboardButtonCallback out of markup, row by
// row — nil (not an error) if the message has no inline keyboard at all,
// or if every button on it is some other kind (URL, login, etc.) with no
// callback_data to click.
func extractButtons(markup tg.ReplyMarkupClass) [][]ButtonInfo {
	inline, ok := markup.(*tg.ReplyInlineMarkup)
	if !ok {
		return nil
	}
	rows := make([][]ButtonInfo, 0, len(inline.Rows))
	for _, row := range inline.Rows {
		var buttons []ButtonInfo
		for _, btn := range row.Buttons {
			cb, ok := btn.(*tg.KeyboardButtonCallback)
			if !ok {
				continue
			}
			buttons = append(buttons, ButtonInfo{Text: cb.Text, Data: string(cb.Data)})
		}
		if len(buttons) > 0 {
			rows = append(rows, buttons)
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return rows
}

// maxDeleteMessagesPerCall is the Bot API's own deleteMessages batch
// limit (100/call) — MTProto's channels.deleteMessages isn't documented
// as sharing that exact number, but chunking to it is a safe, proven
// size regardless, so DeleteMessages reuses it rather than guessing a
// larger one.
const maxDeleteMessagesPerCall = 100

// DeleteMessages bulk-deletes ids from channel, chunked into batches of
// maxDeleteMessagesPerCall — this is the real-account path
// cmdhandler/purge.go delegates to when an admin's /purge count exceeds
// the Bot API's own 100-per-call cap (2026-08-31 explicit user request:
// a real MTProto account has no equivalent single-call limit forcing a
// truncation the way the Bot API does). Returns however many ids were
// included in successfully-sent batches — MTProto's own response
// (MessagesAffectedMessages) reports pts/event counts, not which
// specific ids landed, so "sent" is the practical count this project's
// purge confirmations report, same assumption the existing Bot-API path
// already makes.
// resolveParticipantUser looks up a channel member's full *tg.User (most
// importantly its AccessHash) via channels.getParticipant. Needed because
// SearchUserMessageIDs' own messages.search call requires a real
// InputPeerUser with a valid access hash for its FromID filter, and a bare
// numeric user id alone (access_hash 0) is not a valid InputPeer for that
// call the way it can be for a channel-scoped lookup like this one —
// channels.getParticipant accepts a bare id specifically because it's
// asking "is this id a member of THIS channel", which Telegram can answer
// without the caller already knowing the hash.
func (c *Client) resolveParticipantUser(ctx context.Context, channel *tg.InputChannel, userID int64) (*tg.User, error) {
	var full *tg.ChannelsChannelParticipant
	err := withFloodWait(ctx, func() error {
		resp, innerErr := c.raw.ChannelsGetParticipant(ctx, &tg.ChannelsGetParticipantRequest{
			Channel:     channel,
			Participant: &tg.InputPeerUser{UserID: userID},
		})
		if innerErr != nil {
			return innerErr
		}
		full = resp
		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "get participant")
	}
	for _, u := range full.Users {
		if user, ok := u.(*tg.User); ok && user.ID == userID {
			return user, nil
		}
	}
	return nil, errors.New("participant lookup returned no matching user")
}

// SearchUserMessageIDs returns up to limit message ids sent by userID in
// channel, most recent first, via messages.search with a FromID filter —
// the only MTProto mechanism (real account, not Bot API — no Bot API call
// can filter a chat's message history by sender at all) capable of
// answering "which of this group's messages came from this specific
// user". Added 2026-09-09 (explicit user request: replying to a user and
// giving /del or /purge a count should delete that many of THEIR
// messages, not an arbitrary range). limit is also the hard cap on how
// many ids this returns — a caller wanting "all of this user's messages"
// still passes an explicit, bounded number, matching maxDeleteMessagesPerRequest's
// own "no request this large by accident" reasoning in agentpolicy.go.
func (c *Client) SearchUserMessageIDs(ctx context.Context, channel *tg.InputChannel, userID int64, limit int) ([]int, error) {
	user, err := c.resolveParticipantUser(ctx, channel, userID)
	if err != nil {
		return nil, errors.Wrap(err, "resolve target user")
	}
	peer := &tg.InputPeerChannel{ChannelID: channel.ChannelID, AccessHash: channel.AccessHash}
	fromPeer := &tg.InputPeerUser{UserID: user.ID, AccessHash: user.AccessHash}

	var ids []int
	err = withFloodWait(ctx, func() error {
		result, searchErr := c.raw.MessagesSearch(ctx, &tg.MessagesSearchRequest{
			Peer:   peer,
			FromID: fromPeer,
			Filter: &tg.InputMessagesFilterEmpty{},
			Limit:  limit,
		})
		if searchErr != nil {
			return searchErr
		}
		var msgs []tg.MessageClass
		switch v := result.(type) {
		case *tg.MessagesMessages:
			msgs = v.Messages
		case *tg.MessagesMessagesSlice:
			msgs = v.Messages
		case *tg.MessagesChannelMessages:
			msgs = v.Messages
		}
		ids = make([]int, 0, len(msgs))
		for _, m := range msgs {
			if msg, ok := m.(*tg.Message); ok {
				ids = append(ids, msg.ID)
			}
			if len(ids) >= limit {
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "search user messages")
	}
	return ids, nil
}

// MessageAuthors resolves the author of each message id in channel via
// channels.getMessages, chunked like DeleteMessages. It is the data the
// agent's final immunity gate (agentgate.go) filters a bulk delete by:
// the caller supplies only ids, never authors, so a caller cannot claim
// an immune author's message belongs to someone else. A message with no
// resolvable author (already deleted, a service message, a missing id)
// is simply absent from the result — the gate treats absence as
// author-unknown and holds that message back, never deletes it blind.
// An anonymous-admin message (sent as the group itself) reports the
// group id as its author, which the shared immunity decision already
// treats as immune.
func (c *Client) MessageAuthors(ctx context.Context, channel *tg.InputChannel, chatID int64, ids []int) (map[int]int64, error) {
	authors := make(map[int]int64, len(ids))
	for start := 0; start < len(ids); start += maxDeleteMessagesPerCall {
		end := min(start+maxDeleteMessagesPerCall, len(ids))
		input := make([]tg.InputMessageClass, 0, end-start)
		for _, id := range ids[start:end] {
			input = append(input, &tg.InputMessageID{ID: id})
		}
		var resp tg.MessagesMessagesClass
		err := withFloodWait(ctx, func() error {
			var innerErr error
			resp, innerErr = c.raw.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{
				Channel: channel,
				ID:      input,
			})
			return innerErr
		})
		if err != nil {
			return nil, errors.Wrap(err, "get messages for author resolution")
		}
		var msgs []tg.MessageClass
		switch v := resp.(type) {
		case *tg.MessagesMessages:
			msgs = v.Messages
		case *tg.MessagesMessagesSlice:
			msgs = v.Messages
		case *tg.MessagesChannelMessages:
			msgs = v.Messages
		default:
			return nil, errors.New("unexpected getMessages response type")
		}
		for _, m := range msgs {
			msg, ok := m.(*tg.Message)
			if !ok {
				continue // service/empty message: author stays unknown
			}
			switch from := msg.FromID.(type) {
			case *tg.PeerUser:
				authors[msg.ID] = from.UserID
			case *tg.PeerChannel:
				// Sent as the group (anonymous admin) or as a channel:
				// the group id as author reads immune in the shared
				// decision, and any other channel id is not a user the
				// immunity lists can clear — either way it is held.
				authors[msg.ID] = chatID
			}
		}
	}
	return authors, nil
}

// ParticipantStanding reports userID's live standing in channel —
// "creator", "administrator", "member", "left", "kicked" or
// "not_participant" — via channels.getParticipant. The agent gate uses
// it as the supplement the settings snapshot cannot provide: the
// snapshot's admin list is event-driven and creator-blind, so a creator
// or admin missing from it must still read immune at delete time. A
// USER_NOT_PARTICIPANT answer is a standing, not an error: someone who
// is not in the group cannot be its admin or creator (their VIP/exempt
// standing is still checked against the snapshot separately).
func (c *Client) ParticipantStanding(ctx context.Context, channel *tg.InputChannel, userID int64) (string, error) {
	var resp *tg.ChannelsChannelParticipant
	err := withFloodWait(ctx, func() error {
		var innerErr error
		resp, innerErr = c.raw.ChannelsGetParticipant(ctx, &tg.ChannelsGetParticipantRequest{
			Channel:     channel,
			Participant: &tg.InputPeerUser{UserID: userID},
		})
		return innerErr
	})
	if err != nil {
		if strings.Contains(err.Error(), "USER_NOT_PARTICIPANT") {
			return "not_participant", nil
		}
		return "", errors.Wrap(err, "get participant standing")
	}
	switch resp.Participant.(type) {
	case *tg.ChannelParticipantCreator:
		return "creator", nil
	case *tg.ChannelParticipantAdmin:
		return "administrator", nil
	case *tg.ChannelParticipantBanned:
		return "kicked", nil
	case *tg.ChannelParticipantLeft:
		return "left", nil
	default:
		return "member", nil
	}
}

func (c *Client) DeleteMessages(ctx context.Context, channel *tg.InputChannel, ids []int) (deleted int, err error) {
	for start := 0; start < len(ids); start += maxDeleteMessagesPerCall {
		end := min(start+maxDeleteMessagesPerCall, len(ids))
		batch := ids[start:end]
		// channels.deleteMessages' own response (tg.MessagesAffectedMessages)
		// carries PtsCount — Telegram's own count of how many messages this
		// call actually removed, one PTS event per message genuinely
		// deleted; an id that was already gone (already deleted, or never
		// existed) generates none. Found live 2026-08-31 (explicit user
		// request: "بیاییم واقعا ببینیم چندتا پاک کرده" — let's actually
		// see how many it really deleted): this used to just add
		// len(batch) — the REQUESTED count — regardless of how many of
		// those ids Telegram could actually find and remove, so a purge
		// asking for message ids that partly no longer existed reported a
		// higher "deleted" number than what really happened.
		var resp *tg.MessagesAffectedMessages
		err = withFloodWait(ctx, func() error {
			var innerErr error
			resp, innerErr = c.raw.ChannelsDeleteMessages(ctx, &tg.ChannelsDeleteMessagesRequest{
				Channel: channel,
				ID:      batch,
			})
			return innerErr
		})
		if err != nil {
			return deleted, errors.Wrap(err, "delete messages")
		}
		if resp != nil {
			deleted += resp.PtsCount
		}
	}
	return deleted, nil
}

// ClickButton simulates pressing an inline keyboard button — the exact
// MTProto call a real Telegram client makes on tap, which dispatches the
// same callback_query update to command-handler that a genuine button
// press would. alertText is whatever the bot's answerCallbackQuery text
// was (a toast, or a real alert if the bot requested one) — the same
// signal a human would see pop up on screen.
func (c *Client) ClickButton(ctx context.Context, channel *tg.InputChannel, messageID int, data string) (alertText string, err error) {
	peer := &tg.InputPeerChannel{ChannelID: channel.ChannelID, AccessHash: channel.AccessHash}
	var resp *tg.MessagesBotCallbackAnswer
	err = withFloodWait(ctx, func() error {
		var innerErr error
		resp, innerErr = c.raw.MessagesGetBotCallbackAnswer(ctx, &tg.MessagesGetBotCallbackAnswerRequest{
			Peer:  peer,
			MsgID: messageID,
			Data:  []byte(data),
		})
		return innerErr
	})
	if err != nil {
		return "", errors.Wrap(err, "get bot callback answer")
	}
	return resp.Message, nil
}

// MemberInfo is ListMembers' per-member view — just enough to populate
// shared/pgstore's users/group_members rows (UpsertUser/UpsertGroupMember),
// not a full MTProto tg.User mirror.
type MemberInfo struct {
	UserID    int64
	Username  string
	FirstName string
	LastName  string
	IsBot     bool
}

// channelsGetParticipantsPageSize is Telegram's own practical per-call cap
// for channels.getParticipants — larger values are silently truncated
// server-side, so paginating in chunks of this size is what every real
// client (and gotd/td's own examples) does.
const channelsGetParticipantsPageSize = 200

// maxListMembersDefault bounds ListMembers' total pagination when the
// caller doesn't ask for a smaller limit — 5000, matching this account's
// own realistic scale (a userbot account joins a handful of moderated
// groups, not public channels with millions of members), so a single huge
// group can't make this loop run unbounded and hammer Telegram's own rate
// limits.
const maxListMembersDefault = 5000

// extractParticipantUserID pulls the underlying user ID out of a
// ChannelParticipantClass — mirrors extractChannel/extractMessageID's own
// "type-switch the union" shape. Every variant channels.getParticipants
// with ChannelParticipantsRecent realistically returns carries a plain
// UserID field except ChannelParticipantBanned, whose participant can be a
// banned channel as well as a banned user, so that one is only counted
// when its Peer is actually a user. ChannelParticipantLeft (no UserID
// field at all — Recent doesn't return former members anyway) is
// deliberately not handled here.
func extractParticipantUserID(p tg.ChannelParticipantClass) (int64, bool) {
	switch v := p.(type) {
	case *tg.ChannelParticipant:
		return v.UserID, true
	case *tg.ChannelParticipantSelf:
		return v.UserID, true
	case *tg.ChannelParticipantCreator:
		return v.UserID, true
	case *tg.ChannelParticipantAdmin:
		return v.UserID, true
	case *tg.ChannelParticipantBanned:
		if peerUser, ok := v.Peer.(*tg.PeerUser); ok {
			return peerUser.UserID, true
		}
		return 0, false
	default:
		return 0, false
	}
}

// ListMembers enumerates channel's member roster via channels.getParticipants
// — something only a real MTProto account can do; the Bot API has no call
// that hands over a full member list, only individual sightings via
// messages/joins (see shared/pgstore/store.go's own doc comment above
// UpsertGroupMember). Used to pre-populate group_members/users on join so
// message-analyzer's MentionRule has real membership data to eventually
// consult, instead of only its manually-curated AllowedUsernames list
// (2026-08-31 explicit user request — wiring MentionRule itself is a
// separate, later change; this only populates the data).
//
// Filter is ChannelParticipantsRecent — the plain "current members, most
// recently active first" view, not ChannelParticipantsSearch (an empty
// search query behaves the same on paper, but Recent is the more direct,
// standard call for "give me the roster" and is what every mainstream
// MTProto client uses for a group's member list). Paginates in
// channelsGetParticipantsPageSize chunks — increasing Offset by however
// many participants the previous page actually returned, stopping either
// when a page comes back short (fewer than requested — the roster is
// exhausted) or once limit total members have been scanned. limit <= 0
// means maxListMembersDefault.
func (c *Client) ListMembers(ctx context.Context, channel *tg.InputChannel, limit int) ([]MemberInfo, error) {
	if limit <= 0 || limit > maxListMembersDefault {
		limit = maxListMembersDefault
	}
	var out []MemberInfo
	for offset := 0; offset < limit; {
		pageLimit := channelsGetParticipantsPageSize
		if remaining := limit - offset; remaining < pageLimit {
			pageLimit = remaining
		}
		var resp tg.ChannelsChannelParticipantsClass
		err := withFloodWait(ctx, func() error {
			var innerErr error
			resp, innerErr = c.raw.ChannelsGetParticipants(ctx, &tg.ChannelsGetParticipantsRequest{
				Channel: channel,
				Filter:  &tg.ChannelParticipantsRecent{},
				Offset:  offset,
				Limit:   pageLimit,
			})
			return innerErr
		})
		if err != nil {
			return out, errors.Wrap(err, "get participants")
		}
		page, ok := resp.(*tg.ChannelsChannelParticipants)
		if !ok {
			// ChannelsChannelParticipantsNotModified — Hash is always sent
			// as 0 above, so Telegram should never actually answer this way,
			// but treat it as "nothing more to page through" rather than an
			// error if it ever does.
			break
		}
		usersByID := make(map[int64]*tg.User, len(page.Users))
		for _, u := range page.Users {
			if user, ok := u.(*tg.User); ok {
				usersByID[user.GetID()] = user
			}
		}
		for _, participant := range page.Participants {
			userID, ok := extractParticipantUserID(participant)
			if !ok {
				continue
			}
			user, ok := usersByID[userID]
			if !ok {
				continue
			}
			username, _ := user.GetUsername()
			firstName, _ := user.GetFirstName()
			lastName, _ := user.GetLastName()
			out = append(out, MemberInfo{
				UserID:    user.GetID(),
				Username:  username,
				FirstName: firstName,
				LastName:  lastName,
				IsBot:     user.GetBot(),
			})
		}
		if len(page.Participants) < pageLimit {
			break
		}
		offset += len(page.Participants)
	}
	return out, nil
}

// Package simulator is a fully fake, local Telegram world for exercising
// antispam's main path without Docker, NATS, Redis, Postgres, Mongo, a real
// Telegram connection, a real token, or any customer data.
//
// What is REAL product code here: message-analyzer's
// AnalyzeWithSnapshot (detection + models.BuildActionsFromViolations,
// including the shared three-state producer immunity gate over VIP /
// exempt / admin / creator and degraded snapshots) and the ActionRequest
// shapes it emits. What is FAKE: the Telegram update producer, the Bot API
// endpoint (every outbound call is recorded, nothing leaves the process),
// the audit log sink and the log-channel sink.
//
// The executor mirrors action-worker's post-fix final gate
// (gate.go/logchannel.go): a punitive request with no Producer is a
// recorded missing_producer rejection, dry-run at execution time stops
// the action, immune/unknown targets are blocked, only exact named
// service producers exempt a delete, and every punitive disposition
// gets a visible group notice PLUS the log channel when configured
// (delete/purge/decline included; ConfirmText is the one visible
// notice, never a second message). That mirroring is documented, not
// hidden: it proves the producer side and the recording side, it does
// not prove action-worker's own code — action-worker's gate_test.go
// does that. See the court sheet for that boundary.
package simulator

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// Role of a fake user inside one fake group.
type Role string

const (
	RoleMember  Role = "member"
	RoleVIP     Role = "vip"
	RoleExempt  Role = "exempt"
	RoleAdmin   Role = "admin"
	RoleCreator Role = "creator"
	RoleSpammer Role = "spammer"
)

type User struct {
	ID       int64
	Username string
	Name     string
}

type Group struct {
	ID       int64
	Title    string
	Roles    map[int64]Role
	Settings groupsettings.Settings
	Admins   []groupsettings.Admin
	// Degraded marks a snapshot assembled from a failed durable read:
	// defaults with empty immunity lists. The shared producer gate
	// reads it as immunity-unknown and produces no punitive action.
	Degraded bool
	// LogChannelID 0 = no log channel configured.
	LogChannelID int64
}

// Snapshot is the groupsettings snapshot the real analyzer gate reads.
func (g *Group) Snapshot() *groupsettings.Snapshot {
	return &groupsettings.Snapshot{
		GroupID: g.ID, Settings: g.Settings, Admins: g.Admins, Degraded: g.Degraded,
	}
}

// Update is a Telegram Bot API update in its real wire shape. Only the
// fields the main path needs are populated, with real field names/types.
type Update struct {
	UpdateID      int64           `json:"update_id"`
	Message       *Message        `json:"message,omitempty"`
	EditedMessage *Message        `json:"edited_message,omitempty"`
	CallbackQuery *CallbackQuery  `json:"callback_query,omitempty"`
	ChatMember    *ChatMemberUpd  `json:"chat_member,omitempty"`
	JoinRequest   *JoinRequestUpd `json:"chat_join_request,omitempty"`
}

type Chat struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"` // supergroup | private | channel
	Title string `json:"title,omitempty"`
}

type TGUser struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username,omitempty"`
}

type Message struct {
	MessageID      int64     `json:"message_id"`
	From           *TGUser   `json:"from,omitempty"`
	Chat           Chat      `json:"chat"`
	Date           int64     `json:"date"`
	Text           string    `json:"text,omitempty"`
	ReplyToMessage *Message  `json:"reply_to_message,omitempty"`
	NewChatMembers []TGUser  `json:"new_chat_members,omitempty"`
	LeftChatMember *TGUser   `json:"left_chat_member,omitempty"`
	Entities       []Entity  `json:"entities,omitempty"`
	ForwardOrigin  *struct{} `json:"forward_origin,omitempty"`
}

type Entity struct {
	Type   string `json:"type"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
}

type CallbackQuery struct {
	ID      string   `json:"id"`
	From    TGUser   `json:"from"`
	Message *Message `json:"message,omitempty"`
	Data    string   `json:"data,omitempty"`
}

type ChatMemberUpd struct {
	Chat          Chat   `json:"chat"`
	From          TGUser `json:"from"`
	Date          int64  `json:"date"`
	OldChatMember struct {
		Status string `json:"status"`
		User   TGUser `json:"user"`
	} `json:"old_chat_member"`
	NewChatMember struct {
		Status string `json:"status"`
		User   TGUser `json:"user"`
	} `json:"new_chat_member"`
}

type JoinRequestUpd struct {
	Chat Chat   `json:"chat"`
	From TGUser `json:"from"`
	Date int64  `json:"date"`
}

// APICall is one recorded outbound Bot API call (the fake Telegram side).
type APICall struct {
	Method    string // banChatMember, restrictChatMember, deleteMessage, sendMessage, ...
	ChatID    int64
	UserID    int64
	MessageID int64
	Text      string
}

// AuditRow mirrors pgstore.AuditEntry's relevant fields.
type AuditRow struct {
	GroupID  int64
	TargetID int64
	ActorID  int64
	Action   string
	Reason   string
	RuleName string
	Result   string
}

// Outcome is the full reaction record for one scenario step.
type Outcome struct {
	Detected   []string // violation types
	Actions    []models.ActionRequest
	APICalls   []APICall
	Audit      []AuditRow
	Notified   []APICall // sendMessage to group/log channel
	OriginOK   bool      // every punitive action carries reason or rule or actor
	ImmuneHit  bool      // a punitive action hit a VIP/exempt/admin/creator
	CrossGroup bool      // an action landed outside its own group
}

// fakeStore is the analyzer's Redis-backed store, in memory. Flood and
// cross-group counters are real counters keyed like production.
type fakeStore struct {
	mu     sync.Mutex
	flood  map[string]int64
	cross  map[string]int64
	dup    map[string]int64
	groups map[int64][]string
}

func newFakeStore() *fakeStore {
	return &fakeStore{flood: map[string]int64{}, cross: map[string]int64{}, dup: map[string]int64{}, groups: map[int64][]string{}}
}
func (s *fakeStore) IsDuplicate(_ context.Context, _, _ int64, _ time.Duration) (bool, error) {
	return false, nil
}
func (s *fakeStore) IncrFlood(_ context.Context, chatID, userID int64, _ time.Duration) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := fmt.Sprintf("%d:%d", chatID, userID)
	s.flood[k]++
	return s.flood[k], nil
}
func (s *fakeStore) RecordCrossGroup(_ context.Context, userID int64, _ string, chatID int64, _ time.Duration) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := strconv.FormatInt(userID, 10)
	seen := false
	for _, g := range s.groups[userID] {
		if g == strconv.FormatInt(chatID, 10) {
			seen = true
		}
	}
	if !seen {
		s.groups[userID] = append(s.groups[userID], strconv.FormatInt(chatID, 10))
	}
	s.cross[k] = int64(len(s.groups[userID]))
	return s.cross[k], nil
}
func (s *fakeStore) GetCrossGroupMembers(_ context.Context, userID int64, _ string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.groups[userID]...), nil
}
func (s *fakeStore) RecordUserGroupHash(_ context.Context, chatID, userID int64, _ string, _ time.Duration) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := fmt.Sprintf("%d:%d", chatID, userID)
	s.dup[k]++
	return s.dup[k], nil
}

// World is the fake Telegram + fake infra.
type World struct {
	Users  map[int64]User
	Groups map[int64]*Group

	analyzer *msganalyzer.Analyzer
	store    *fakeStore

	mu       sync.Mutex
	updates  []Update
	apiCalls []APICall
	audit    []AuditRow
	nextUpd  int64
	nextMsg  map[int64]int64
	seenUpd  map[int64]bool // dispatcher dedup mirror (bot_label, update_id)
}

func NewWorld() *World {
	st := newFakeStore()
	return &World{
		Users: map[int64]User{}, Groups: map[int64]*Group{},
		analyzer: msganalyzer.NewWithStore(st), store: st,
		nextUpd: 1000, nextMsg: map[int64]int64{}, seenUpd: map[int64]bool{},
	}
}

func (w *World) AddUser(u User) { w.Users[u.ID] = u }

func (w *World) AddGroup(id int64, title string, logChannelID int64) *Group {
	s := groupsettings.DefaultSettings()
	s.Language = "fa"
	s.LogChannelID = logChannelID
	g := &Group{ID: id, Title: title, Roles: map[int64]Role{}, Settings: s, LogChannelID: logChannelID}
	w.Groups[id] = g
	return g
}

// SetRole also writes VIP/exempt into the real Settings maps the analyzer
// reads, exactly where production keeps them.
func (w *World) SetRole(groupID, userID int64, r Role) {
	g := w.Groups[groupID]
	g.Roles[userID] = r
	key := strconv.FormatInt(userID, 10)
	switch r {
	case RoleVIP:
		if g.Settings.VIPs == nil {
			g.Settings.VIPs = map[string]groupsettings.VIPEntry{}
		}
		g.Settings.VIPs[key] = groupsettings.VIPEntry{AddedBy: 1, Reason: "sim"}
	case RoleExempt:
		if g.Settings.Exemptions == nil {
			g.Settings.Exemptions = map[string]groupsettings.ExemptionEntry{}
		}
		g.Settings.Exemptions[key] = groupsettings.ExemptionEntry{AddedBy: 1, Reason: "sim"}
	case RoleAdmin:
		g.Admins = append(g.Admins, groupsettings.Admin{UserID: userID, Permissions: 1, Source: "telegram_promotion"})
	case RoleCreator:
		g.Admins = append(g.Admins, groupsettings.Admin{UserID: userID, Permissions: groupsettings.FullPermissions, Source: "creator"})
	}
}

func (w *World) tgUser(id int64) TGUser {
	u := w.Users[id]
	return TGUser{ID: id, FirstName: u.Name, Username: u.Username}
}

// MessageUpdate builds a real-shaped message update and records it.
func (w *World) MessageUpdate(groupID, userID int64, text string) Update {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.nextUpd++
	w.nextMsg[groupID]++
	u := Update{UpdateID: w.nextUpd, Message: &Message{
		MessageID: w.nextMsg[groupID], From: ptr(w.tgUser(userID)),
		Chat: Chat{ID: groupID, Type: "supergroup", Title: w.Groups[groupID].Title},
		Date: time.Now().Unix(), Text: text,
	}}
	w.updates = append(w.updates, u)
	return u
}

func (w *World) JoinUpdate(groupID, userID int64) Update {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.nextUpd++
	u := Update{UpdateID: w.nextUpd, ChatMember: &ChatMemberUpd{
		Chat: Chat{ID: groupID, Type: "supergroup"}, From: w.tgUser(userID), Date: time.Now().Unix(),
	}}
	u.ChatMember.OldChatMember.Status = "left"
	u.ChatMember.OldChatMember.User = w.tgUser(userID)
	u.ChatMember.NewChatMember.Status = "member"
	u.ChatMember.NewChatMember.User = w.tgUser(userID)
	w.updates = append(w.updates, u)
	return u
}

func (w *World) CallbackUpdate(groupID, userID int64, data string) Update {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.nextUpd++
	u := Update{UpdateID: w.nextUpd, CallbackQuery: &CallbackQuery{
		ID: strconv.FormatInt(w.nextUpd, 10), From: w.tgUser(userID), Data: data,
		Message: &Message{MessageID: 1, Chat: Chat{ID: groupID, Type: "supergroup"}, Date: time.Now().Unix()},
	}}
	w.updates = append(w.updates, u)
	return u
}

func ptr[T any](v T) *T { return &v }

// JSON renders an update in wire shape (evidence it is a real update shape).
func (u Update) JSON() string { b, _ := json.Marshal(u); return string(b) }

// DeliverMessage runs one message update through the main path:
// dispatcher dedup mirror -> REAL AnalyzeWithSnapshot (shared
// three-state producer gate: VIP/exempt/admin/creator immune, degraded
// snapshot unknown) -> fake executor. Duplicate update_id is dropped
// like dispatcher dedup.
func (w *World) DeliverMessage(ctx context.Context, u Update) Outcome {
	var out Outcome
	out.OriginOK = true
	if u.Message == nil {
		return out
	}
	w.mu.Lock()
	if w.seenUpd[u.UpdateID] {
		w.mu.Unlock()
		return out
	}
	w.seenUpd[u.UpdateID] = true
	w.mu.Unlock()

	g := w.Groups[u.Message.Chat.ID]
	userID := u.Message.From.ID

	ev := models.TextEvent{
		UpdateID: u.UpdateID, MessageID: u.Message.MessageID,
		ChatID: u.Message.Chat.ID, UserID: userID,
		Username: u.Message.From.Username, Text: u.Message.Text, Date: u.Message.Date,
	}
	res, err := w.analyzer.AnalyzeWithSnapshot(ctx, ev, g.Snapshot())
	if err != nil {
		out.Detected = append(out.Detected, "error:"+err.Error())
		return out
	}
	for _, v := range res.Violations {
		out.Detected = append(out.Detected, string(v.Type))
	}
	out.Actions = res.Actions
	// Mirror analyzer.go handle()'s origin stamp before publishing.
	for i := range out.Actions {
		if out.Actions[i].Producer == "" {
			out.Actions[i].Producer = "message-analyzer/rule"
		}
		if out.Actions[i].Action == models.ActionDelete && out.Actions[i].AuthorID == 0 {
			out.Actions[i].AuthorID = userID
		}
	}
	if g.Settings.DryRunEnabled {
		// Dry-run: audit only, no Telegram effect (analyzer/dispatcher contract).
		for _, a := range res.Actions {
			row := AuditRow{GroupID: a.GroupID, TargetID: a.UserID, Action: string(a.Action), Reason: a.Reason, RuleName: a.RuleName, Result: "dry_run"}
			w.recordAudit(row)
			out.Audit = append(out.Audit, row)
		}
		return out
	}
	for _, a := range res.Actions {
		w.execute(&out, g, a)
	}
	return out
}

// ExecuteAction runs one producer-built ActionRequest through the fake
// executor (command/federation/global/gate scenarios build requests the
// way their producer files do; the request shape is the real contract).
func (w *World) ExecuteAction(a models.ActionRequest) Outcome {
	out := Outcome{OriginOK: true, Actions: []models.ActionRequest{a}}
	g := w.Groups[a.GroupID]
	if g == nil {
		g = &Group{ID: a.GroupID, Roles: map[int64]Role{}}
	}
	w.execute(&out, g, a)
	return out
}

var logChannelRelevant = map[models.ActionType]bool{ // logchannel.go mirror
	models.ActionBan: true, models.ActionUnban: true, models.ActionKick: true,
	models.ActionMute: true, models.ActionUnlock: true, models.ActionWarn: true,
	models.ActionGlobalBan: true, models.ActionPromote: true, models.ActionDemote: true,
	models.ActionLockGroup: true, models.ActionReopenGroup: true,
	models.ActionDelete: true, models.ActionPurge: true,
	models.ActionDeclineJoinRequest: true,
}

// JoinRequestOutcome mirrors events-manager's join-request blacklist
// branch after the fail-open fix: a blacklist read error holds the
// request for retry (never approves), a blacklisted user whose decline
// is suppressed by the producer gate (immune/unknown/dry-run) is held
// (never approved), a blacklisted user with a clear gate is declined,
// and only a checked-clean user is approved. Mirror only — the real
// code is proven by events-manager's own tests.
func JoinRequestOutcome(blacklistErr error, banned bool, gateOutcome string) string {
	if blacklistErr != nil {
		return "hold_retry"
	}
	if banned {
		if gateOutcome == "" {
			return "decline"
		}
		return "hold_suppressed"
	}
	return "approve"
}

func punitive(a models.ActionType) bool {
	switch a {
	case models.ActionBan, models.ActionKick, models.ActionMute, models.ActionWarn,
		models.ActionDelete, models.ActionPurge, models.ActionGlobalBan, models.ActionDemote,
		models.ActionDeclineJoinRequest, models.ActionLockGroup:
		return true
	}
	return false
}

// execute mirrors action-worker's final gate + execute()+finish():
// missing Producer, dry-run at execution time, and immune/unknown
// targets are recorded rejections with a visible group notice plus the
// log channel and zero punitive Bot API calls; an executed punitive
// action gets its Bot API call, an audit row, the log-channel mirror
// (delete/purge/decline included, exact named service deletes
// excluded), and a visible group notice unless ConfirmText already is
// that notice.
func (w *World) execute(out *Outcome, g *Group, a models.ActionRequest) {
	if a.IsPunitive() && a.Producer == "" {
		out.OriginOK = false
	}
	if blocked := w.finalGateOutcome(g, a); blocked != "" {
		row := AuditRow{GroupID: a.GroupID, TargetID: a.PunitiveTargetID(), ActorID: a.ActorID,
			Action: string(a.Action), Reason: a.Reason, RuleName: a.RuleName, Result: blocked}
		w.recordAudit(row)
		out.Audit = append(out.Audit, row)
		w.notify(out, g, a, blocked)
		return
	}
	method := map[models.ActionType]string{
		models.ActionDelete: "deleteMessage", models.ActionPurge: "deleteMessages",
		models.ActionBan: "banChatMember", models.ActionKick: "banChatMember+unbanChatMember(only_if_banned)",
		models.ActionUnban: "unbanChatMember", models.ActionMute: "restrictChatMember",
		models.ActionUnlock: "restrictChatMember(unmute)", models.ActionWarn: "sendMessage(warn)",
		models.ActionSendMessage: "sendMessage", models.ActionLockGroup: "setChatPermissions(lock)",
		models.ActionReopenGroup: "setChatPermissions(reopen)", models.ActionPromote: "promoteChatMember",
		models.ActionDemote: "promoteChatMember(demote)", models.ActionGlobalBan: "global_ban(fanout)",
		models.ActionApproveJoinRequest: "approveChatJoinRequest",
		models.ActionDeclineJoinRequest: "declineChatJoinRequest",
	}[a.Action]
	if method == "" {
		method = string(a.Action)
	}
	call := APICall{Method: method, ChatID: a.GroupID, UserID: a.UserID, MessageID: a.MessageID, Text: a.Reason}
	w.mu.Lock()
	w.apiCalls = append(w.apiCalls, call)
	w.mu.Unlock()
	out.APICalls = append(out.APICalls, call)
	if a.Action == models.ActionSendMessage || a.Action == models.ActionWarn {
		out.Notified = append(out.Notified, call)
	}
	row := AuditRow{GroupID: a.GroupID, TargetID: a.UserID, ActorID: a.ActorID,
		Action: string(a.Action), Reason: a.Reason, RuleName: a.RuleName, Result: "ok"}
	w.recordAudit(row)
	out.Audit = append(out.Audit, row)

	w.notify(out, g, a, "succeeded")
	if punitive(a.Action) && a.PunitiveTargetID() != 0 && a.IsPunitive() {
		if r := g.Roles[a.PunitiveTargetID()]; r == RoleVIP || r == RoleExempt || r == RoleAdmin || r == RoleCreator {
			out.ImmuneHit = true
		}
	}
}

// finalGateOutcome is the mirrored execution-boundary verdict: "" allows
// execution; anything else is the recorded rejection outcome.
func (w *World) finalGateOutcome(g *Group, a models.ActionRequest) string {
	if !a.IsPunitive() && a.Action != models.ActionDemote {
		return ""
	}
	if a.Producer == "" {
		return "missing_producer"
	}
	if a.Action == models.ActionGlobalBan {
		return ""
	}
	if g.Settings.DryRunEnabled {
		return "dry_run"
	}
	res := groupsettings.ProducerImmunityInSnapshot(g.Snapshot(), a.GroupID, a.PunitiveTargetID(), time.Now())
	switch res.State {
	case groupsettings.ImmunityImmune:
		if a.Action == models.ActionDemote && !res.Creator {
			return ""
		}
		return "immune_blocked"
	case groupsettings.ImmunityUnknown:
		return "unknown_blocked"
	}
	return ""
}

// notify sends the log-channel mirror (when configured) plus exactly
// one visible group notice for ban/kick/mute/delete/purge/decline —
// ConfirmText on success is that notice, never a second message. The
// internal reason reaches only the log channel.
func (w *World) notify(out *Outcome, g *Group, a models.ActionRequest, outcome string) {
	if logChannelRelevant[a.Action] && g.LogChannelID != 0 && !a.IsNamedServiceDelete() {
		lc := APICall{Method: "sendMessage(log_channel)", ChatID: g.LogChannelID, UserID: a.UserID,
			Text: fmt.Sprintf("%s group=%d user=%d reason=%s outcome=%s", a.Action, a.GroupID, a.UserID, a.Reason, outcome)}
		w.mu.Lock()
		w.apiCalls = append(w.apiCalls, lc)
		w.mu.Unlock()
		out.APICalls = append(out.APICalls, lc)
		out.Notified = append(out.Notified, lc)
	}
	if outcome == "succeeded" && a.ConfirmText != "" {
		c := APICall{Method: "sendMessage(confirm)", ChatID: a.GroupID, UserID: a.UserID, Text: a.ConfirmText}
		w.mu.Lock()
		w.apiCalls = append(w.apiCalls, c)
		w.mu.Unlock()
		out.APICalls = append(out.APICalls, c)
		out.Notified = append(out.Notified, c)
		return
	}
	switch a.Action {
	case models.ActionBan, models.ActionKick, models.ActionMute,
		models.ActionDelete, models.ActionPurge, models.ActionDeclineJoinRequest:
	default:
		return
	}
	if a.IsNamedServiceDelete() {
		return
	}
	text := fmt.Sprintf("notice: %s user=%d outcome=%s", a.Action, a.PunitiveTargetID(), outcome)
	c := APICall{Method: "sendMessage(notice)", ChatID: a.GroupID, UserID: a.UserID, Text: text}
	w.mu.Lock()
	w.apiCalls = append(w.apiCalls, c)
	w.mu.Unlock()
	out.APICalls = append(out.APICalls, c)
	out.Notified = append(out.Notified, c)
}

func (w *World) recordAudit(r AuditRow) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.audit = append(w.audit, r)
}

func (w *World) APICalls() []APICall {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]APICall{}, w.apiCalls...)
}
func (w *World) Audit() []AuditRow {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]AuditRow{}, w.audit...)
}
func (w *World) Updates() []Update {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Update{}, w.updates...)
}

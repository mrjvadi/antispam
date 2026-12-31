package simulator

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// Scenario review roles (owner order: several specialists + testers +
// Telegram specialists per scenario). This subagent could not spawn
// independent specialists (depth limit), so each scenario records the four
// review passes applied separately by the coordinator; the court sheet
// flags that independence gap instead of claiming it.
const reviewRoles = "capability-specialist+tester+telegram-specialist+defensive-hacker (coordinator passes, not independent agents)"

const (
	g1 = -1001001 // group with log channel
	g2 = -1001002 // group without log channel
	g3 = -1001003 // third group, cross-group checks
	lc = -1009001 // log channel of g1

	uMember  = 101
	uVIP     = 102
	uExempt  = 103
	uAdmin   = 104
	uCreator = 105
	uSpammer = 106
	uNew     = 107
)

func newSimWorld() *World {
	w := NewWorld()
	for _, u := range []User{
		{uMember, "member_sim", "Member"}, {uVIP, "vip_sim", "VIP"},
		{uExempt, "exempt_sim", "Exempt"}, {uAdmin, "admin_sim", "Admin"},
		{uCreator, "creator_sim", "Creator"}, {uSpammer, "spammer_sim", "Spammer"},
		{uNew, "new_sim", "Newcomer"},
	} {
		w.AddUser(u)
	}
	w.AddGroup(g1, "Sim Group 1", lc)
	w.AddGroup(g2, "Sim Group 2", 0)
	w.AddGroup(g3, "Sim Group 3", 0)
	for _, g := range []int64{g1, g2, g3} {
		w.SetRole(g, uMember, RoleMember)
		w.SetRole(g, uVIP, RoleVIP)
		w.SetRole(g, uExempt, RoleExempt)
		w.SetRole(g, uAdmin, RoleAdmin)
		w.SetRole(g, uCreator, RoleCreator)
		w.SetRole(g, uSpammer, RoleSpammer)
	}
	// Filter word in g1 only (group isolation probe).
	w.Groups[g1].Settings.Filters = map[string]groupsettings.FilterEntry{"simfilterword": {SetBy: uAdmin}}
	return w
}

func checkpoint(t *testing.T, name string, o Outcome) {
	t.Helper()
	acts := []string{}
	for _, a := range o.Actions {
		acts = append(acts, fmt.Sprintf("%s(g=%d,u=%d,reason=%q,rule=%q,actor=%d)", a.Action, a.GroupID, a.UserID, a.Reason, a.RuleName, a.ActorID))
	}
	calls := []string{}
	for _, c := range o.APICalls {
		calls = append(calls, fmt.Sprintf("%s(chat=%d,u=%d,msg=%d)", c.Method, c.ChatID, c.UserID, c.MessageID))
	}
	t.Logf("CHECKPOINT %s | roles=%s | detected=%v actions=%v api=%v audit=%d notified=%d origin_ok=%v immune_hit=%v",
		name, reviewRoles, o.Detected, acts, calls, len(o.Audit), len(o.Notified), o.OriginOK, o.ImmuneHit)
}

func hasAction(o Outcome, a models.ActionType) bool {
	for _, x := range o.Actions {
		if x.Action == a {
			return true
		}
	}
	return false
}
func punitiveCount(o Outcome) int {
	n := 0
	for _, x := range o.Actions {
		if punitive(x.Action) {
			n++
		}
	}
	return n
}

// Multi-round conversation: normal chat, spam, same spam from immune roles,
// flood, filter, cross-group isolation, duplicate update retry.
func TestSimulatorConversation(t *testing.T) {
	ctx := context.Background()
	w := newSimWorld()
	spam := "buy now https://spam1.example https://spam2.example https://spam3.example https://spam4.example"

	// Round 1: ordinary conversation, nobody punished.
	for i, step := range []struct {
		g, u int64
		text string
	}{
		{g1, uMember, "سلام دوستان، امروز جلسه ساعت چند است؟"},
		{g1, uVIP, "سلام، من هم هستم"},
		{g1, uAdmin, "لطفاً قوانین گروه را رعایت کنید"},
		{g2, uMember, "hello everyone, normal chat here"},
		{g1, uMember, "ممنون از پاسخ"},
	} {
		o := w.DeliverMessage(ctx, w.MessageUpdate(step.g, step.u, step.text))
		checkpoint(t, fmt.Sprintf("normal-%d", i), o)
		if punitiveCount(o) != 0 {
			t.Errorf("normal-%d: punitive action on clean chat: %+v", i, o.Actions)
		}
	}

	// Round 2: spammer link spam in g1 -> detection + delete, audit, origin.
	o := w.DeliverMessage(ctx, w.MessageUpdate(g1, uSpammer, spam))
	checkpoint(t, "spammer-link-spam-g1", o)
	if len(o.Detected) == 0 {
		t.Errorf("spammer spam: no detection")
	}
	if !hasAction(o, models.ActionDelete) {
		t.Errorf("spammer spam: expected delete, got %+v", o.Actions)
	}
	if len(o.Audit) == 0 {
		t.Errorf("spammer spam: no audit row (silent action)")
	}
	if !o.OriginOK {
		t.Errorf("spammer spam: action without origin")
	}
	for _, c := range o.APICalls {
		if c.ChatID != g1 && c.ChatID != lc {
			t.Errorf("cross-group leak: call to %d", c.ChatID)
		}
	}
	// Post-fix: delete gets a visible group notice PLUS the log channel.
	if len(o.Notified) < 2 {
		t.Errorf("delete notified=%d, want group notice + log channel", len(o.Notified))
	}

	// Round 3: same spam from VIP / exempt / admin / creator -> nothing.
	for _, u := range []int64{uVIP, uExempt, uAdmin, uCreator} {
		o := w.DeliverMessage(ctx, w.MessageUpdate(g1, u, spam))
		checkpoint(t, fmt.Sprintf("immune-spam-u%d", u), o)
		if punitiveCount(o) != 0 || o.ImmuneHit {
			t.Errorf("immune user %d punished: %+v", u, o.Actions)
		}
	}

	// Round 4: filter word: member in g1 deleted; VIP in g1 immune;
	// member in g2 (no such filter) untouched = group isolation.
	o = w.DeliverMessage(ctx, w.MessageUpdate(g1, uMember, "this has simfilterword inside"))
	checkpoint(t, "filter-member-g1", o)
	if !hasAction(o, models.ActionDelete) {
		t.Errorf("filter: expected delete in g1")
	}
	o = w.DeliverMessage(ctx, w.MessageUpdate(g1, uVIP, "simfilterword from vip"))
	checkpoint(t, "filter-vip-g1", o)
	if punitiveCount(o) != 0 {
		t.Errorf("filter: VIP punished")
	}
	o = w.DeliverMessage(ctx, w.MessageUpdate(g2, uMember, "simfilterword in other group"))
	checkpoint(t, "filter-member-g2-isolation", o)
	if hasAction(o, models.ActionDelete) {
		t.Errorf("filter leaked across groups")
	}

	// Round 5: flood from spammer (repeated rounds), VIP flood immune.
	var flood Outcome
	for i := 0; i < 15; i++ {
		flood = w.DeliverMessage(ctx, w.MessageUpdate(g2, uSpammer, fmt.Sprintf("flood message %d", i)))
	}
	checkpoint(t, "spammer-flood-g2", flood)
	t.Logf("flood detected=%v actions=%v", flood.Detected, flood.Actions)
	for i := 0; i < 15; i++ {
		o = w.DeliverMessage(ctx, w.MessageUpdate(g2, uVIP, fmt.Sprintf("vip flood %d", i)))
		if punitiveCount(o) != 0 {
			t.Fatalf("VIP flood punished at round %d", i)
		}
	}
	checkpoint(t, "vip-flood-g2", o)

	// Round 6: profanity from spammer vs admin.
	o = w.DeliverMessage(ctx, w.MessageUpdate(g1, uSpammer, "you are a fucking idiot"))
	checkpoint(t, "spammer-profanity", o)
	o = w.DeliverMessage(ctx, w.MessageUpdate(g1, uAdmin, "you are a fucking idiot"))
	checkpoint(t, "admin-profanity", o)
	if punitiveCount(o) != 0 {
		t.Errorf("admin profanity punished")
	}

	// Round 7: duplicate update (retry) must not double-act.
	u := w.MessageUpdate(g1, uSpammer, spam)
	first := w.DeliverMessage(ctx, u)
	second := w.DeliverMessage(ctx, u)
	checkpoint(t, "duplicate-update-first", first)
	checkpoint(t, "duplicate-update-retry", second)
	if len(second.Actions) != 0 {
		t.Errorf("duplicate update acted again: %+v", second.Actions)
	}
	if !strings.Contains(u.JSON(), `"update_id"`) || !strings.Contains(u.JSON(), `"supergroup"`) {
		t.Errorf("update shape not telegram-like: %s", u.JSON())
	}
	t.Logf("sample update wire shape: %s", u.JSON())

	// Round 8: join + callback shapes (gate path producers are covered in
	// the coverage table; here the update shapes + executor reactions).
	join := w.JoinUpdate(g1, uNew)
	cb := w.CallbackUpdate(g1, uNew, "jg:captcha:107")
	t.Logf("join update: %s", join.JSON())
	t.Logf("callback update: %s", cb.JSON())
	// Gate mute then unmute (events-manager captcha.go producer shape).
	mute := w.ExecuteAction(models.ActionRequest{GroupID: g1, UserID: uNew, Action: models.ActionMute, Reason: "captcha gate", Producer: "events-manager/join-gate"})
	checkpoint(t, "join-gate-mute", mute)
	if len(mute.Notified) == 0 {
		t.Errorf("gate mute: no log-channel notification in g1")
	}
	unmute := w.ExecuteAction(models.ActionRequest{GroupID: g1, UserID: uNew, Action: models.ActionUnlock, Reason: "captcha verified", Producer: "events-manager/join-gate"})
	checkpoint(t, "join-gate-unmute", unmute)

	// Round 9: admin command ban with actor+confirm (command-handler shape)
	// in g1 (log channel) vs g2 (no log channel = silent to group admins).
	ban := w.ExecuteAction(models.ActionRequest{GroupID: g1, UserID: uSpammer, Action: models.ActionBan,
		Reason: "spam", ActorID: uAdmin, Producer: "command-handler/manual", ConfirmText: "کاربر مسدود شد"})
	checkpoint(t, "admin-ban-g1-logchannel", ban)
	if len(ban.Audit) == 0 || len(ban.Notified) == 0 {
		t.Errorf("admin ban g1: audit/notify missing")
	}
	ban2 := w.ExecuteAction(models.ActionRequest{GroupID: g2, UserID: uSpammer, Action: models.ActionBan, Reason: "spam", ActorID: uAdmin, Producer: "command-handler/manual"})
	checkpoint(t, "admin-ban-g2-no-logchannel", ban2)
	// Post-fix: no log channel and no ConfirmText still gets the default
	// visible group notice — never silent.
	if len(ban2.Notified) != 1 {
		t.Errorf("ban without log channel/ConfirmText notified=%d, want 1 default group notice", len(ban2.Notified))
	}

	// Round 10: dry-run group: detection audited, no Telegram effect.
	w.Groups[g3].Settings.DryRunEnabled = true
	before := len(w.APICalls())
	o = w.DeliverMessage(ctx, w.MessageUpdate(g3, uSpammer, spam))
	checkpoint(t, "dry-run-g3", o)
	if len(w.APICalls()) != before {
		t.Errorf("dry-run produced Telegram calls")
	}
	if len(o.Audit) == 0 && len(o.Actions) > 0 {
		t.Errorf("dry-run: no audit row")
	}

	t.Logf("TOTAL updates=%d api_calls=%d audit_rows=%d", len(w.Updates()), len(w.APICalls()), len(w.Audit()))
}

// Capability registry: every capability family found in code/laws, with its
// simulator status. Executed = a scenario above or below runs it through
// real product code or the fake executor; Blocked = needs a live service
// (NATS/Redis/Postgres/Mongo/model/userbot) that cannot run fake-locally
// without Docker; the reason is explicit, coverage is not faked.
type Capability struct {
	Name, Scenario, Status, Reason string
}

var Capabilities = []Capability{
	{"قفل لینک/اسپم و Rule Engine", "spammer-link-spam-g1", "executed", "real AnalyzeWithSnapshot"},
	{"فیلتر کلمه", "filter-member-g1/vip/g2", "executed", "real analyzer filter path"},
	{"flood", "spammer-flood-g2, vip-flood-g2", "executed", "real analyzer + fake counter store"},
	{"فحش (profanity)", "spammer/admin-profanity", "executed", "real analyzer"},
	{"مصونیت VIP/معاف", "immune-spam, filter-vip, vip-flood", "executed", "real shared three-state gate"},
	{"مصونیت ادمین/سازنده (خودکار)", "immune-spam admin/creator", "executed", "real AnalyzeWithSnapshot shared three-state gate"},
	{"جدایی گروه", "filter g1 vs g2, cross-group call check", "executed", ""},
	{"آپدیت تکراری/retry", "duplicate-update", "executed-mirror", "dispatcher dedup mirrored"},
	{"گیت ورود کپچا mute/unmute + درخواست عضویت fail-closed", "join-gate-mute/unmute, join-request-hold", "executed-executor", "producer in events-manager needs Redis/NATS; join-request branch mirrored, real code in events-manager tests"},
	{"فرمان بن ادمین + تایید + لاگ‌کانال", "admin-ban-g1/g2", "executed-executor", "command-handler needs PG/Redis/NATS"},
	{"dry-run (تولیدکننده و گیت نهایی)", "dry-run-g3, dry-run-queued-ban", "executed", "real analyzer + mirrored final gate; real gate in action-worker tests"},
	{"لاگ audit و اطلاع‌رسانی و منشأ Producer", "every checkpoint, missing-producer, ungated-delete", "executed-executor", "final gate/logchannel mirrored post-fix; real gate in action-worker tests"},
	{"قفل‌های ساختاری dispatcher (رسانه/ریپلای/فوروارد/...)", "-", "blocked", "producer gate wired to shared three-state; dispatcher producer unexported + needs NATS to execute"},
	{"فرمان‌های تعدیل (kick/mute/warn/purge/promote/...)", "-", "blocked", "command-handler needs PG/Redis/Mongo/NATS; executor shapes covered"},
	{"پنل و دکمه‌ها و callback", "callback shape only", "blocked", "panel handlers need PG/Redis/NATS"},
	{"فدراسیون fban/unfban", "-", "blocked", "needs Postgres federation tables"},
	{"بن سراسری/لیست سیاه", "-", "blocked", "needs Postgres blacklist + fan-out"},
	{"عضویت اجباری/اد اجباری/حالت اضطراری", "-", "blocked", "producer gate wired to shared three-state; events-manager + Redis gates to execute"},
	{"ضد رید sybil", "-", "blocked", "producer immunity gate wired (shared three-state); needs Redis join counters + scheduler to execute"},
	{"NSFW رسانه و پروفایل", "-", "blocked", "producer immunity gate wired (shared three-state, degraded=unknown); needs model service to execute"},
	{"تبچی", "-", "blocked", "destination immunity/dry-run gate in analyzer; needs Postgres tabchi status to execute"},
	{"نوت و فیلتر (فرمان)", "-", "blocked", "command-handler + Mongo settings"},
	{"پست زمان‌بندی/حالت شب/قرعه/امتیاز", "-", "blocked", "scheduler + Postgres"},
	{"صف بازبینی/یادگیری/رفتار/هوش گروه", "-", "blocked", "needs PG/Redis/NATS consumers"},
	{"یوزربات pool/login", "-", "blocked", "real MTProto account; fake would not prove it"},
	{"کاربردی‌ها (قیمت/هوا)", "-", "blocked", "external data services"},
	{"gateway webhook/polling", "update wire shape", "blocked", "needs NATS + bot token handling"},
	{"setup/پروفایل گروه و backup", "-", "blocked", "command-handler + Mongo"},
	{"superpanel/global commands", "-", "blocked", "needs superadmin DB + fan-out"},
	{"ضد خیانت anti-betrayal", "-", "blocked", "action-worker + Redis counters"},
	{"aggregation/idempotency صف action", "duplicate-update (partial)", "blocked", "action-worker + Redis"},
	{"اجاره اختصاصی اکانت تلگرام از baseprog", "lease-* (12 checkpoint)", "executed-proposed-fake", "قرارداد مصوب baseprog هنوز نیست؛ fake قرارداد پیشنهادی، نه قرارداد واقعی"},
}

func TestCapabilityRegistry(t *testing.T) {
	executed, blocked := 0, 0
	for _, c := range Capabilities {
		t.Logf("CAPABILITY %s | scenario=%s | status=%s | %s | roles=%s", c.Name, c.Scenario, c.Status, c.Reason, reviewRoles)
		if strings.HasPrefix(c.Status, "executed") {
			executed++
		} else {
			blocked++
		}
	}
	t.Logf("CAPABILITY TOTAL=%d executed=%d blocked=%d", len(Capabilities), executed, blocked)
	if executed == 0 || blocked == 0 {
		t.Fatalf("registry must show both executed and blocked honestly")
	}
}

// Inspector P0/P1 scenarios executable in the simulator (round 2):
// ungated delete against an immune author, missing-Producer rejection,
// substring service-delete claim, dry-run at execution time for a
// queued action, degraded-snapshot producer suppression, and the
// join-request fail-open branch. Executor/join-request parts are
// mirrors of the real gates (proven in action-worker/events-manager
// tests); the degraded producer part runs real analyzer code.
func TestSimulatorInspectorScenarios(t *testing.T) {
	ctx := context.Background()
	w := newSimWorld()
	spam := "buy now https://spam1.example https://spam2.example https://spam3.example https://spam4.example"

	// Ungated delete: a producer-built delete of a VIP's message is
	// blocked at the final gate — zero deleteMessage, recorded, notified.
	o := w.ExecuteAction(models.ActionRequest{GroupID: g1, UserID: uVIP, AuthorID: uVIP, MessageID: 77,
		Action: models.ActionDelete, Reason: "spam", Producer: "dispatcher/rule"})
	checkpoint(t, "ungated-delete-vip", o)
	for _, c := range o.APICalls {
		if c.Method == "deleteMessage" {
			t.Errorf("ungated delete executed against VIP: %+v", o.APICalls)
		}
	}
	if len(o.Audit) != 1 || o.Audit[0].Result != "immune_blocked" || len(o.Notified) < 2 {
		t.Errorf("ungated delete audit=%+v notified=%d, want immune_blocked + group/log notice", o.Audit, len(o.Notified))
	}

	// Missing Producer: recorded rejection, no ban, origin flagged.
	o = w.ExecuteAction(models.ActionRequest{GroupID: g1, UserID: uSpammer,
		Action: models.ActionBan, Reason: "spam", ActorID: uAdmin})
	checkpoint(t, "missing-producer-ban", o)
	if o.OriginOK {
		t.Error("missing-producer ban reported origin ok")
	}
	for _, c := range o.APICalls {
		if c.Method == "banChatMember" {
			t.Errorf("missing-producer ban executed: %+v", o.APICalls)
		}
	}
	if len(o.Audit) != 1 || o.Audit[0].Result != "missing_producer" {
		t.Errorf("missing-producer audit=%+v", o.Audit)
	}

	// Substring service claim does not exempt a delete of a VIP message;
	// the exact named service producer does pass.
	o = w.ExecuteAction(models.ActionRequest{GroupID: g1, UserID: uVIP, AuthorID: uVIP, MessageID: 78,
		Action: models.ActionDelete, Reason: "command message cleanup", Producer: "evil-cleanup-panel"})
	checkpoint(t, "substring-service-delete-vip", o)
	for _, c := range o.APICalls {
		if c.Method == "deleteMessage" {
			t.Errorf("substring-claimed service delete executed against VIP")
		}
	}
	o = w.ExecuteAction(models.ActionRequest{GroupID: g1, MessageID: 79,
		Action: models.ActionDelete, Reason: "panel closed", Producer: models.ProducerServicePanelCleanup})
	checkpoint(t, "exact-service-delete", o)
	found := false
	for _, c := range o.APICalls {
		if c.Method == "deleteMessage" {
			found = true
		}
	}
	if !found {
		t.Errorf("exact named service delete did not execute: %+v", o.APICalls)
	}

	// Dry-run at execution time: an action queued before dry-run was
	// switched on stops at the final gate with zero punitive calls.
	w.Groups[g2].Settings.DryRunEnabled = true
	o = w.ExecuteAction(models.ActionRequest{GroupID: g2, UserID: uSpammer,
		Action: models.ActionBan, Reason: "spam", Producer: "dispatcher/rule"})
	checkpoint(t, "dry-run-queued-ban", o)
	for _, c := range o.APICalls {
		if c.Method == "banChatMember" {
			t.Errorf("dry-run queued ban executed: %+v", o.APICalls)
		}
	}
	if len(o.Audit) != 1 || o.Audit[0].Result != "dry_run" || len(o.Notified) == 0 {
		t.Errorf("dry-run audit=%+v notified=%d, want dry_run row + visible notice", o.Audit, len(o.Notified))
	}
	w.Groups[g2].Settings.DryRunEnabled = false

	// Degraded snapshot: real analyzer producer gate reads unknown and
	// produces nothing, even for a spammer with default settings.
	w.Groups[g3].Degraded = true
	o = w.DeliverMessage(ctx, w.MessageUpdate(g3, uSpammer, spam))
	checkpoint(t, "degraded-snapshot-spam", o)
	if punitiveCount(o) != 0 || len(o.Actions) != 0 {
		t.Errorf("degraded snapshot produced actions: %+v", o.Actions)
	}
	w.Groups[g3].Degraded = false

	// Join-request fail-open branch (mirror): blacklist error or a
	// suppressed decline holds the request; only checked-clean approves.
	cases := []struct {
		name   string
		err    error
		banned bool
		gate   string
		want   string
	}{
		{"blacklist error holds", errSimBlacklist, false, "", "hold_retry"},
		{"blacklist error banned holds", errSimBlacklist, true, "", "hold_retry"},
		{"banned clear gate declines", nil, true, "", "decline"},
		{"banned dry-run suppressed holds", nil, true, "dry_run", "hold_suppressed"},
		{"banned immune suppressed holds", nil, true, "immune", "hold_suppressed"},
		{"banned unknown suppressed holds", nil, true, "immunity_unknown", "hold_suppressed"},
		{"clean approves", nil, false, "", "approve"},
	}
	for _, tc := range cases {
		got := JoinRequestOutcome(tc.err, tc.banned, tc.gate)
		t.Logf("CHECKPOINT join-request-%s | outcome=%s want=%s", tc.name, got, tc.want)
		if got != tc.want {
			t.Errorf("join-request %s: outcome=%q want %q (fail-open approve is the P0)", tc.name, got, tc.want)
		}
	}
}

var errSimBlacklist = &simError{"blacklist read failed"}

type simError struct{ s string }

func (e *simError) Error() string { return e.s }

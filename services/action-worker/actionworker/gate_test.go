package actionworker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// fakeTelegram records every Bot API call (method + chat_id) and answers ok.
type fakeTelegram struct {
	mu    sync.Mutex
	calls []string
	chats []int64
	texts []string
}

func (f *fakeTelegram) client(t *testing.T) *telegramClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		vals, _ := url.ParseQuery(string(body))
		chatID, _ := strconv.ParseInt(vals.Get("chat_id"), 10, 64)
		payload := struct{ ChatID int64 }{ChatID: chatID}
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		f.mu.Lock()
		f.calls = append(f.calls, method)
		f.chats = append(f.chats, payload.ChatID)
		f.texts = append(f.texts, vals.Get("text"))
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":7}}`))
	}))
	t.Cleanup(srv.Close)
	return &telegramClient{token: "fake", apiBase: srv.URL, httpClient: srv.Client(), log: logger.Nop(), cachedID: 999}
}

func (f *fakeTelegram) count(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == method {
			n++
		}
	}
	return n
}

func (f *fakeTelegram) sendsTo(chatID int64) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for i, c := range f.calls {
		if c == "sendMessage" && f.chats[i] == chatID {
			n++
		}
	}
	return n
}

func (f *fakeTelegram) textsTo(chatID int64) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for i, c := range f.calls {
		if c == "sendMessage" && f.chats[i] == chatID {
			out = append(out, f.texts[i])
		}
	}
	return out
}

type fakeMsg struct {
	data   []byte
	acked  bool
	naked  bool
	termed bool
}

func (m *fakeMsg) Metadata() (*jetstream.MsgMetadata, error) { return &jetstream.MsgMetadata{}, nil }
func (m *fakeMsg) Data() []byte                              { return m.data }
func (m *fakeMsg) Headers() nats.Header                      { return nats.Header{} }
func (m *fakeMsg) Subject() string                           { return "action" }
func (m *fakeMsg) Reply() string                             { return "" }
func (m *fakeMsg) Ack() error                                { m.acked = true; return nil }
func (m *fakeMsg) DoubleAck(context.Context) error           { m.acked = true; return nil }
func (m *fakeMsg) Nak() error                                { m.naked = true; return nil }
func (m *fakeMsg) NakWithDelay(time.Duration) error          { m.naked = true; return nil }
func (m *fakeMsg) Term() error                               { m.termed = true; return nil }
func (m *fakeMsg) TermWithReason(string) error               { m.termed = true; return nil }
func (m *fakeMsg) InProgress() error                         { return nil }

func gateWorker(t *testing.T, state groupsettings.ImmunityState, reason string) (*Worker, *fakeTelegram, *[]pgstore.AuditEntry) {
	t.Helper()
	ft := &fakeTelegram{}
	client := ft.client(t)
	audits := &[]pgstore.AuditEntry{}
	w := &Worker{
		log:     logger.Nop(),
		bots:    map[int64]*telegramClient{999: client},
		pending: map[int64]*atomic.Int64{999: {}},
		immunityCheck: func(ctx context.Context, groupID, userID int64) (groupsettings.ImmunityResult, error) {
			if state == groupsettings.ImmunityUnknown {
				return groupsettings.ImmunityResult{State: state, Reason: reason}, errors.New("settings read failed")
			}
			return groupsettings.ImmunityResult{State: state, Reason: reason}, nil
		},
		dryRunCheck: func(ctx context.Context, groupID int64) (bool, error) {
			return false, nil
		},
		auditWrite: func(ctx context.Context, e pgstore.AuditEntry) error {
			*audits = append(*audits, e)
			return nil
		},
	}
	return w, ft, audits
}

func handleReq(t *testing.T, w *Worker, req models.ActionRequest) *fakeMsg {
	t.Helper()
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	msg := &fakeMsg{data: data}
	w.handle(t.Context(), msg)
	return msg
}

// Manual ban (ActorID set) against a VIP must be blocked by the final
// gate, recorded with origin, and never reach Telegram.
func TestGate_ManualBanAgainstVIPBlocked(t *testing.T) {
	w, ft, audits := gateWorker(t, groupsettings.ImmunityImmune, groupsettings.ImmunityReasonVIP)
	msg := handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 42, Action: models.ActionBan, ActorID: 7,
		Producer: "command-handler/manual", DecisionID: "d1", Reason: "manual ban",
	})
	if !msg.acked || msg.naked {
		t.Fatalf("msg acked=%v naked=%v, want ack only", msg.acked, msg.naked)
	}
	if ft.count("banChatMember") != 0 {
		t.Fatalf("banChatMember called for immune target")
	}
	if len(*audits) != 1 {
		t.Fatalf("audits=%d want 1", len(*audits))
	}
	e := (*audits)[0]
	if e.ActorID != 7 || e.Metadata["producer"] != "command-handler/manual" ||
		e.Metadata["decision_id"] != "d1" || e.Metadata["outcome"] != "immune_blocked" {
		t.Fatalf("audit origin/outcome wrong: %+v meta=%v", e, e.Metadata)
	}
	// Visible notice: no log channel configured, so a short group notice.
	if ft.sendsTo(-1001) == 0 {
		t.Fatalf("blocked ban produced no visible notice")
	}
}

func TestGate_UnknownImmunityBlocksAndAudits(t *testing.T) {
	w, ft, audits := gateWorker(t, groupsettings.ImmunityUnknown, groupsettings.ImmunityReasonUnknown)
	msg := handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 42, Action: models.ActionMute, Duration: 600,
		Producer: "dispatcher/rule", DecisionID: "d2", Reason: "flood", RuleName: "flood",
	})
	if !msg.acked {
		t.Fatalf("unknown-blocked msg not acked")
	}
	if ft.count("restrictChatMember") != 0 {
		t.Fatalf("mute executed with unknown immunity")
	}
	if len(*audits) != 1 || (*audits)[0].Metadata["outcome"] != "unknown_blocked" {
		t.Fatalf("audits=%+v", *audits)
	}
}

func TestGate_DeleteWithoutAuthorBlockedServiceDeletePasses(t *testing.T) {
	w, ft, _ := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	// Punitive delete with unknown author: fail-closed.
	handleReq(t, w, models.ActionRequest{
		GroupID: -1001, MessageID: 55, Action: models.ActionDelete,
		Producer: "dispatcher/rule", DecisionID: "d3", Reason: "link spam", RuleName: "link",
	})
	if ft.count("deleteMessage") != 0 {
		t.Fatalf("delete with unknown author executed")
	}
	// Named service cleanup passes the gate.
	msg := handleReq(t, w, models.ActionRequest{
		GroupID: -1001, MessageID: 56, Action: models.ActionDelete,
		Producer: "service:panel-cleanup", DecisionID: "d4", Reason: "panel closed",
	})
	if !msg.acked || ft.count("deleteMessage") != 1 {
		t.Fatalf("service delete acked=%v deletes=%d", msg.acked, ft.count("deleteMessage"))
	}
}

func TestGate_DemoteCreatorBlockedAdminPasses(t *testing.T) {
	w, ft, _ := gateWorker(t, groupsettings.ImmunityImmune, groupsettings.ImmunityReasonCreator)
	w.immunityCheck = func(ctx context.Context, groupID, userID int64) (groupsettings.ImmunityResult, error) {
		return groupsettings.ImmunityResult{State: groupsettings.ImmunityImmune, Reason: groupsettings.ImmunityReasonCreator, Creator: true}, nil
	}
	handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 42, Action: models.ActionDemote, ActorID: 7,
		Producer: "command-handler/manual", DecisionID: "d5", Reason: "demote",
	})
	if ft.count("promoteChatMember") != 0 {
		t.Fatalf("creator demoted")
	}
	// Ordinary admin demote is the legitimate first step and passes.
	w.immunityCheck = func(ctx context.Context, groupID, userID int64) (groupsettings.ImmunityResult, error) {
		return groupsettings.ImmunityResult{State: groupsettings.ImmunityImmune, Reason: groupsettings.ImmunityReasonAdmin}, nil
	}
	handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 43, Action: models.ActionDemote, ActorID: 7,
		Producer: "command-handler/manual", DecisionID: "d6", Reason: "demote",
	})
	if ft.count("promoteChatMember") == 0 {
		t.Fatalf("ordinary admin demote did not execute")
	}
}

// Success without ConfirmText still gets a visible group notice, and the
// audit row carries the origin.
func TestNotify_BanWithoutConfirmTextNotifiesGroup(t *testing.T) {
	w, ft, audits := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	msg := handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 42, Action: models.ActionBan,
		Producer: "dispatcher/rule", DecisionID: "d7", Reason: "spam", RuleName: "spam",
	})
	if !msg.acked || ft.count("banChatMember") != 1 {
		t.Fatalf("acked=%v bans=%d", msg.acked, ft.count("banChatMember"))
	}
	if ft.sendsTo(-1001) == 0 {
		t.Fatalf("ban without ConfirmText produced no group notice")
	}
	if len(*audits) != 1 || (*audits)[0].Metadata["outcome"] != "succeeded" {
		t.Fatalf("audits=%+v", *audits)
	}
}

// Audit failure on a punitive path retries (Nak), never Acks a fake success.
func TestAuditError_RetriesInsteadOfAck(t *testing.T) {
	w, _, _ := gateWorker(t, groupsettings.ImmunityImmune, groupsettings.ImmunityReasonVIP)
	w.auditWrite = func(ctx context.Context, e pgstore.AuditEntry) error { return errors.New("pg down") }
	msg := handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 42, Action: models.ActionBan, ActorID: 7,
		Producer: "command-handler/manual", DecisionID: "d8", Reason: "manual",
	})
	if msg.acked || !msg.naked {
		t.Fatalf("audit failure acked=%v naked=%v, want nak only", msg.acked, msg.naked)
	}
}

// Invalid ban/mute duration is a recorded permanent failure, not ok.
func TestInvalidDuration_PermanentNotOK(t *testing.T) {
	w, ft, audits := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	msg := handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 42, Action: models.ActionBan, Duration: 15,
		Producer: "dispatcher/rule", DecisionID: "d9", Reason: "spam", RuleName: "spam",
	})
	if ft.count("banChatMember") != 0 {
		t.Fatalf("invalid-duration ban reached Telegram")
	}
	if !msg.termed {
		t.Fatalf("permanent failure not termed (acked=%v naked=%v)", msg.acked, msg.naked)
	}
	if len(*audits) != 1 || (*audits)[0].Metadata["outcome"] != "failed" {
		t.Fatalf("audits=%+v", *audits)
	}
	if ClassifyTelegramError(permanentErrorf("x")) != ErrClassPermanent {
		t.Fatalf("permanentErrorf not classified permanent")
	}
}

func TestDedupKey_Meaningful(t *testing.T) {
	base := models.ActionRequest{GroupID: -1001, UserID: 42, Action: models.ActionBan}
	if got := idempotencyKeyFor(base); got != "-1001:42:ban" {
		t.Fatalf("legacy key changed: %q", got)
	}
	a := base
	a.DecisionID = "dec-a"
	b := base
	b.DecisionID = "dec-b"
	if idempotencyKeyFor(a) == idempotencyKeyFor(b) {
		t.Fatalf("fresh decision after unban collides with previous ban")
	}
	if idempotencyKeyFor(a) != idempotencyKeyFor(a) {
		t.Fatalf("redelivery of same decision must dedup")
	}
	c := base
	c.Duration = 3600
	if idempotencyKeyFor(base) == idempotencyKeyFor(c) {
		t.Fatalf("duration not in key")
	}
	d := base
	d.Producer = "command-handler/manual"
	e := base
	e.Producer = "dispatcher/rule"
	if idempotencyKeyFor(d) == idempotencyKeyFor(e) {
		t.Fatalf("producer not in key")
	}
	// Explicit keys are namespaced by producer when present.
	f := base
	f.IdempotencyKey = "k1"
	f.Producer = "command-handler/manual"
	g := base
	g.IdempotencyKey = "k1"
	g.Producer = "dispatcher/rule"
	if idempotencyKeyFor(f) == idempotencyKeyFor(g) {
		t.Fatalf("explicit key not namespaced by producer")
	}
}

func TestAggregation_KeyIncludesUserAndReasonsNotMerged(t *testing.T) {
	r1 := models.ActionRequest{GroupID: -1001, MessageID: 9, UserID: 42, AuthorID: 42, Action: models.ActionMute, Duration: 60, Reason: "flood"}
	r2 := models.ActionRequest{GroupID: -1001, MessageID: 9, UserID: 43, AuthorID: 43, Action: models.ActionMute, Duration: 60, Reason: "links"}
	if aggregationKeyFor(r1) == aggregationKeyFor(r2) {
		t.Fatalf("aggregation key does not include user")
	}
	merged, superseded := coalesceActionsWithSuperseded("k", []models.ActionRequest{r1, r2})
	if len(merged) != 2 || len(superseded) != 0 {
		t.Fatalf("two users coalesced into %d merged / %d superseded", len(merged), len(superseded))
	}
	// Same user: kick beats mute/warn, winner keeps only its own reason.
	warn := models.ActionRequest{GroupID: -1001, UserID: 42, Action: models.ActionWarn, Reason: "warn reason"}
	mute := models.ActionRequest{GroupID: -1001, UserID: 42, Action: models.ActionMute, Duration: 60, Reason: "mute reason"}
	kick := models.ActionRequest{GroupID: -1001, UserID: 42, Action: models.ActionKick, Reason: "kick reason"}
	merged, superseded = coalesceActionsWithSuperseded("k", []models.ActionRequest{warn, mute, kick})
	if len(merged) != 1 || merged[0].Action != models.ActionKick || merged[0].Reason != "kick reason" {
		t.Fatalf("merged=%+v", merged)
	}
	if len(superseded) != 2 {
		t.Fatalf("superseded=%d want 2", len(superseded))
	}
	// Tie on rank: longer duration wins; 0 (permanent) is longest.
	short := models.ActionRequest{GroupID: -1001, UserID: 42, Action: models.ActionMute, Duration: 60, Reason: "short"}
	perm := models.ActionRequest{GroupID: -1001, UserID: 42, Action: models.ActionMute, Duration: 0, Reason: "perm"}
	merged, _ = coalesceActionsWithSuperseded("k", []models.ActionRequest{short, perm})
	if len(merged) != 1 || merged[0].Reason != "perm" {
		t.Fatalf("duration tie-break merged=%+v", merged)
	}
}

func TestAggregation_ExecuteAggregatedGatedAndPaused(t *testing.T) {
	w, ft, audits := gateWorker(t, groupsettings.ImmunityImmune, groupsettings.ImmunityReasonAdmin)
	terminal, err := w.executeAggregated(t.Context(), models.ActionRequest{
		GroupID: -1001, UserID: 42, Action: models.ActionBan,
		Producer: "dispatcher/rule", DecisionID: "da", Reason: "spam", RuleName: "spam",
	})
	if !terminal || err != nil {
		t.Fatalf("terminal=%v err=%v", terminal, err)
	}
	if ft.count("banChatMember") != 0 {
		t.Fatalf("aggregated ban executed against admin")
	}
	if len(*audits) != 1 || (*audits)[0].Metadata["outcome"] != "immune_blocked" {
		t.Fatalf("audits=%+v", *audits)
	}
	// Group pause: aggregated action must not execute, must retry.
	w2, ft2, _ := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	w2.groupPausedCheck = func(ctx context.Context, groupID int64) (bool, error) { return true, nil }
	terminal, err = w2.executeAggregated(t.Context(), models.ActionRequest{
		GroupID: -1001, UserID: 42, Action: models.ActionBan,
		Producer: "dispatcher/rule", DecisionID: "db", Reason: "spam", RuleName: "spam",
	})
	if terminal || err == nil || ft2.count("banChatMember") != 0 {
		t.Fatalf("paused aggregated terminal=%v err=%v bans=%d", terminal, err, ft2.count("banChatMember"))
	}
	// Global automation pause: recorded pause_drop, terminal.
	w3, ft3, audits3 := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	w3.globalPausedCheck = func(ctx context.Context) bool { return true }
	terminal, err = w3.executeAggregated(t.Context(), models.ActionRequest{
		GroupID: -1001, UserID: 42, Action: models.ActionBan,
		Producer: "dispatcher/rule", DecisionID: "dc", Reason: "spam", RuleName: "spam",
	})
	if !terminal || err != nil || ft3.count("banChatMember") != 0 {
		t.Fatalf("global-paused aggregated terminal=%v err=%v bans=%d", terminal, err, ft3.count("banChatMember"))
	}
	if len(*audits3) != 1 || (*audits3)[0].Metadata["outcome"] != "pause_drop" {
		t.Fatalf("audits=%+v", *audits3)
	}
}

func TestWarnEscalation_ImmuneNotCounted(t *testing.T) {
	w, ft, audits := gateWorker(t, groupsettings.ImmunityImmune, groupsettings.ImmunityReasonVIP)
	counted := false
	w.addWarnHook = func(ctx context.Context, groupID, userID int64, reason string) (int64, error) {
		counted = true
		return 3, nil
	}
	client := w.bots[999]
	err := w.applyAutomatedWarn(t.Context(), client, models.ActionRequest{
		GroupID: -1001, UserID: 42, Action: models.ActionWarn, RuleName: "spam",
		Producer: "dispatcher/rule", DecisionID: "dw", Reason: "spam",
	})
	if err != nil || counted {
		t.Fatalf("err=%v counted=%v", err, counted)
	}
	if ft.count("restrictChatMember") != 0 || ft.count("banChatMember") != 0 {
		t.Fatalf("immune warn escalated")
	}
	if len(*audits) != 1 || (*audits)[0].Metadata["outcome"] != "immune_blocked" {
		t.Fatalf("audits=%+v", *audits)
	}
}

func TestGlobalBan_PerGroupGate(t *testing.T) {
	w, _, audits := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	w.immunityCheck = func(ctx context.Context, groupID, userID int64) (groupsettings.ImmunityResult, error) {
		if groupID == -1001 {
			return groupsettings.ImmunityResult{State: groupsettings.ImmunityImmune, Reason: groupsettings.ImmunityReasonVIP}, nil
		}
		return groupsettings.ImmunityResult{State: groupsettings.ImmunityNotImmune, Reason: groupsettings.ImmunityReasonNotImmune}, nil
	}
	w.globalGroupIDs = func(ctx context.Context) ([]int64, error) { return []int64{-1001, -1002}, nil }
	blacklisted := false
	w.blacklistAdd = func(ctx context.Context, userID int64, reason string) error { blacklisted = true; return nil }
	var published []models.ActionRequest
	w.publishAction = func(ctx context.Context, req models.ActionRequest) error {
		published = append(published, req)
		return nil
	}
	err := w.executeGlobalBan(t.Context(), models.ActionRequest{
		UserID: 42, Action: models.ActionGlobalBan, ActorID: 7,
		Producer: "command-handler/global", DecisionID: "dg", Reason: "global spam",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(published) != 1 || published[0].GroupID != -1002 {
		t.Fatalf("published=%+v", published)
	}
	if published[0].Producer != "command-handler/global" || published[0].DecisionID != "dg" || published[0].ActorID != 7 {
		t.Fatalf("per-group origin lost: %+v", published[0])
	}
	if !blacklisted {
		t.Fatalf("blacklist not written though one group allowed")
	}
	if len(*audits) != 1 || (*audits)[0].GroupID != -1001 || (*audits)[0].Metadata["outcome"] != "immune_blocked" {
		t.Fatalf("blocked-group audits=%+v", *audits)
	}
	// All groups immune: no blacklist row.
	w.immunityCheck = func(ctx context.Context, groupID, userID int64) (groupsettings.ImmunityResult, error) {
		return groupsettings.ImmunityResult{State: groupsettings.ImmunityImmune, Reason: groupsettings.ImmunityReasonAdmin}, nil
	}
	blacklisted = false
	published = nil
	if err := w.executeGlobalBan(t.Context(), models.ActionRequest{
		UserID: 42, Action: models.ActionGlobalBan, ActorID: 7,
		Producer: "command-handler/global", DecisionID: "dg2", Reason: "global spam",
	}); err != nil {
		t.Fatal(err)
	}
	if blacklisted || len(published) != 0 {
		t.Fatalf("all-immune global ban blacklisted=%v published=%d", blacklisted, len(published))
	}
}

func TestScheduled_CaptchaAndJoinGateAndPendingError(t *testing.T) {
	w, ft, audits := gateWorker(t, groupsettings.ImmunityImmune, groupsettings.ImmunityReasonExempt)
	w.captchaPending = func(ctx context.Context, groupID, userID int64) (bool, error) { return true, nil }
	payload, _ := json.Marshal(models.CaptchaTimeoutTask{GroupID: -1001, UserID: 42})
	if err := w.handleCaptchaTimeoutTask(t.Context(), payload); err != nil {
		t.Fatal(err)
	}
	if ft.count("banChatMember") != 0 {
		t.Fatalf("captcha kick executed against exempt user")
	}
	if len(*audits) != 1 || (*audits)[0].Metadata["outcome"] != "immune_blocked" ||
		(*audits)[0].Metadata["producer"] != "scheduler/captcha-timeout" {
		t.Fatalf("audits=%+v", *audits)
	}
	// Pending read error retries instead of silently dropping.
	w.captchaPending = func(ctx context.Context, groupID, userID int64) (bool, error) {
		return false, errors.New("redis down")
	}
	if err := w.handleCaptchaTimeoutTask(t.Context(), payload); err == nil {
		t.Fatalf("pending read error swallowed")
	}
	// Join-request decline against exempt user blocked.
	w.joinPending = func(ctx context.Context, groupID, userID int64) (bool, error) { return true, nil }
	jpayload, _ := json.Marshal(models.JoinRequestTimeoutTask{GroupID: -1001, UserID: 42})
	if err := w.handleJoinRequestTimeoutTask(t.Context(), jpayload); err != nil {
		t.Fatal(err)
	}
	if ft.count("declineChatJoinRequest") != 0 {
		t.Fatalf("join decline executed against exempt user")
	}
}

// Dry-run at the final gate (P0-4): a punitive request queued before
// dry-run was switched on must not execute; it is recorded dry_run with
// a visible notice and zero punitive Telegram calls.
func TestGate_DryRunQueuedBanNotExecuted(t *testing.T) {
	w, ft, audits := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	w.dryRunCheck = func(ctx context.Context, groupID int64) (bool, error) { return true, nil }
	msg := handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 42, Action: models.ActionBan, ActorID: 7,
		Producer: "command-handler/manual", DecisionID: "ddr1", Reason: "manual ban",
	})
	if !msg.acked || msg.naked {
		t.Fatalf("msg acked=%v naked=%v, want ack only", msg.acked, msg.naked)
	}
	if ft.count("banChatMember") != 0 {
		t.Fatalf("ban executed in dry-run group")
	}
	if len(*audits) != 1 || (*audits)[0].Metadata["outcome"] != "dry_run" ||
		(*audits)[0].TelegramAPIResult != "dry_run" {
		t.Fatalf("audits=%+v", *audits)
	}
	if ft.sendsTo(-1001) == 0 {
		t.Fatalf("dry-run ban produced no visible notice")
	}
	// Demote is stopped by dry-run too.
	handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 43, Action: models.ActionDemote, ActorID: 7,
		Producer: "command-handler/manual", DecisionID: "ddr2", Reason: "demote",
	})
	if ft.count("promoteChatMember") != 0 {
		t.Fatalf("demote executed in dry-run group")
	}
	// A named service delete is not punitive and still passes.
	handleReq(t, w, models.ActionRequest{
		GroupID: -1001, MessageID: 56, Action: models.ActionDelete,
		Producer: "service:panel-cleanup", DecisionID: "ddr3", Reason: "panel closed",
	})
	if ft.count("deleteMessage") != 1 {
		t.Fatalf("service delete blocked by dry-run, deletes=%d", ft.count("deleteMessage"))
	}
}

// Unknown dry-run settings read fails closed: no punitive execution.
func TestGate_DryRunUnknownSettingsFailClosed(t *testing.T) {
	w, ft, audits := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	w.dryRunCheck = func(ctx context.Context, groupID int64) (bool, error) {
		return false, errors.New("settings read failed")
	}
	msg := handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 42, Action: models.ActionMute, Duration: 600, ActorID: 7,
		Producer: "command-handler/manual", DecisionID: "ddr4", Reason: "manual mute",
	})
	if !msg.acked {
		t.Fatalf("unknown-settings msg not acked")
	}
	if ft.count("restrictChatMember") != 0 {
		t.Fatalf("mute executed with unknown dry-run settings")
	}
	if len(*audits) != 1 || (*audits)[0].Metadata["outcome"] != "unknown_blocked" {
		t.Fatalf("audits=%+v", *audits)
	}
}

// Scheduled punitive tasks (captcha kick, join-request decline) stop at
// the same dry-run gate with a dry_run record.
func TestScheduled_DryRunTasksNotExecuted(t *testing.T) {
	w, ft, audits := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	w.dryRunCheck = func(ctx context.Context, groupID int64) (bool, error) { return true, nil }
	w.captchaPending = func(ctx context.Context, groupID, userID int64) (bool, error) { return true, nil }
	payload, _ := json.Marshal(models.CaptchaTimeoutTask{GroupID: -1001, UserID: 42})
	if err := w.handleCaptchaTimeoutTask(t.Context(), payload); err != nil {
		t.Fatal(err)
	}
	if ft.count("banChatMember") != 0 {
		t.Fatalf("captcha kick executed in dry-run group")
	}
	w.joinPending = func(ctx context.Context, groupID, userID int64) (bool, error) { return true, nil }
	jpayload, _ := json.Marshal(models.JoinRequestTimeoutTask{GroupID: -1001, UserID: 42})
	if err := w.handleJoinRequestTimeoutTask(t.Context(), jpayload); err != nil {
		t.Fatal(err)
	}
	if ft.count("declineChatJoinRequest") != 0 {
		t.Fatalf("join decline executed in dry-run group")
	}
	if len(*audits) != 2 {
		t.Fatalf("audits=%+v", *audits)
	}
	for _, e := range *audits {
		if e.Metadata["outcome"] != "dry_run" {
			t.Fatalf("scheduled dry-run audit outcome=%v", e.Metadata["outcome"])
		}
	}
	if ft.sendsTo(-1001) == 0 {
		t.Fatalf("scheduled dry-run produced no visible notice")
	}
}

// Global-ban fan-out: a dry-run destination group is not banned there and
// gets its own dry_run record; other groups proceed.
func TestGlobalBan_DryRunDestinationSkipped(t *testing.T) {
	w, _, audits := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	w.dryRunCheck = func(ctx context.Context, groupID int64) (bool, error) {
		return groupID == -1001, nil
	}
	w.globalGroupIDs = func(ctx context.Context) ([]int64, error) { return []int64{-1001, -1002}, nil }
	blacklisted := false
	w.blacklistAdd = func(ctx context.Context, userID int64, reason string) error { blacklisted = true; return nil }
	var published []models.ActionRequest
	w.publishAction = func(ctx context.Context, req models.ActionRequest) error {
		published = append(published, req)
		return nil
	}
	if err := w.executeGlobalBan(t.Context(), models.ActionRequest{
		UserID: 42, Action: models.ActionGlobalBan, ActorID: 7,
		Producer: "command-handler/global", DecisionID: "ddr5", Reason: "global spam",
	}); err != nil {
		t.Fatal(err)
	}
	if len(published) != 1 || published[0].GroupID != -1002 {
		t.Fatalf("published=%+v, want only -1002", published)
	}
	if !blacklisted {
		t.Fatalf("blacklist not written though one group allowed")
	}
	if len(*audits) != 1 || (*audits)[0].GroupID != -1001 || (*audits)[0].Metadata["outcome"] != "dry_run" {
		t.Fatalf("dry-run destination audits=%+v", *audits)
	}
}

// Origin contract: a punitive request with no Producer is a recorded
// rejection at the execution boundary — no Telegram call, audit row with
// outcome missing_producer, visible group notice. A delete claiming a
// service exemption by substring or legacy Reason is punitive and gated;
// only the exact named service producers pass.
func TestGate_MissingProducerAndSubstringServiceClaimRejected(t *testing.T) {
	w, ft, audits := gateWorker(t, groupsettings.ImmunityImmune, groupsettings.ImmunityReasonVIP)
	msg := handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 42, Action: models.ActionBan, ActorID: 7,
		Reason: "manual ban without origin",
	})
	if !msg.acked || ft.count("banChatMember") != 0 {
		t.Fatalf("missing-producer ban acked=%v bans=%d", msg.acked, ft.count("banChatMember"))
	}
	if len(*audits) != 1 || (*audits)[0].Metadata["outcome"] != "missing_producer" {
		t.Fatalf("audits=%+v, want one missing_producer row", *audits)
	}
	if ft.sendsTo(-1001) == 0 {
		t.Fatal("missing-producer rejection produced no visible notice")
	}
	// Substring service claim against an immune author: gated, blocked.
	handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 42, AuthorID: 42, MessageID: 55, Action: models.ActionDelete,
		Producer: "evil-cleanup-panel", Reason: "command message cleanup",
	})
	if ft.count("deleteMessage") != 0 {
		t.Fatal("substring-claimed service delete executed against immune author")
	}
	// Legacy Reason label with no Producer: missing-producer rejection.
	handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 42, AuthorID: 42, MessageID: 56, Action: models.ActionDelete,
		Reason: "panel closed",
	})
	if ft.count("deleteMessage") != 0 {
		t.Fatal("legacy-reason delete executed without producer")
	}
	if got := (*audits)[len(*audits)-1].Metadata["outcome"]; got != "missing_producer" {
		t.Fatalf("legacy-reason delete outcome=%v, want missing_producer", got)
	}
	// Exact named service producer still passes.
	handleReq(t, w, models.ActionRequest{
		GroupID: -1001, MessageID: 57, Action: models.ActionDelete,
		Producer: models.ProducerServicePanelCleanup, Reason: "panel closed",
	})
	if ft.count("deleteMessage") != 1 {
		t.Fatalf("exact service delete deletes=%d, want 1", ft.count("deleteMessage"))
	}
	// Global ban with no producer is rejected before fan-out.
	if gate := w.checkImmunityGate(context.Background(), models.ActionRequest{
		UserID: 42, Action: models.ActionGlobalBan, Reason: "global",
	}); !gate.blocked || gate.outcome != "missing_producer" {
		t.Fatalf("global ban gate=%+v, want missing_producer block", gate)
	}
}

// A configured log channel never silences the visible group notice:
// success without ConfirmText gets group notice + log channel; success
// with ConfirmText gets exactly that one group message + log channel;
// a blocked action gets group notice + log channel. The internal reason
// reaches only the log channel, never the group text.
func TestNotify_LogChannelPlusVisibleNotice(t *testing.T) {
	logChannelSnapshotHook = func(ctx context.Context, groupID int64) (*groupsettings.Snapshot, error) {
		return &groupsettings.Snapshot{GroupID: groupID,
			Settings: groupsettings.Settings{LogChannelID: -100999, Language: "fa"}}, nil
	}
	defer func() { logChannelSnapshotHook = nil }()

	w, ft, _ := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 42, Action: models.ActionBan,
		Producer: "dispatcher/rule", DecisionID: "dn1", Reason: "internal-rule-detail", RuleName: "spam",
	})
	if ft.sendsTo(-100999) != 1 {
		t.Fatalf("log channel sends=%d, want 1", ft.sendsTo(-100999))
	}
	groupTexts := ft.textsTo(-1001)
	if len(groupTexts) != 1 {
		t.Fatalf("group notices=%d (%v), want exactly 1 visible notice", len(groupTexts), groupTexts)
	}
	if strings.Contains(groupTexts[0], "internal-rule-detail") {
		t.Fatalf("internal reason leaked to group: %q", groupTexts[0])
	}
	if logTexts := ft.textsTo(-100999); len(logTexts) != 1 || !strings.Contains(logTexts[0], "internal-rule-detail") {
		t.Fatalf("log channel texts=%v, want reason recorded there", logTexts)
	}

	// ConfirmText is the one visible notice; no second group message.
	w2, ft2, _ := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	handleReq(t, w2, models.ActionRequest{
		GroupID: -1001, UserID: 43, Action: models.ActionBan, ActorID: 7,
		Producer: "command-handler/manual", DecisionID: "dn2", Reason: "spam",
		ConfirmText: "کاربر مسدود شد",
	})
	if got := ft2.textsTo(-1001); len(got) != 1 || got[0] != "کاربر مسدود شد" {
		t.Fatalf("confirm group texts=%v, want exactly the ConfirmText", got)
	}
	if ft2.sendsTo(-100999) != 1 {
		t.Fatalf("confirm log channel sends=%d, want 1", ft2.sendsTo(-100999))
	}

	// Blocked (immune) with log channel: group notice + log channel.
	w3, ft3, _ := gateWorker(t, groupsettings.ImmunityImmune, groupsettings.ImmunityReasonVIP)
	handleReq(t, w3, models.ActionRequest{
		GroupID: -1001, UserID: 44, Action: models.ActionBan, ActorID: 7,
		Producer: "command-handler/manual", DecisionID: "dn3", Reason: "manual",
	})
	if ft3.count("banChatMember") != 0 || ft3.sendsTo(-1001) != 1 || ft3.sendsTo(-100999) != 1 {
		t.Fatalf("blocked ban=%d group=%d log=%d, want 0/1/1",
			ft3.count("banChatMember"), ft3.sendsTo(-1001), ft3.sendsTo(-100999))
	}
}

// A queued whole-group lock is stopped by dry-run at the final gate too.
func TestGate_DryRunGroupLockNotExecuted(t *testing.T) {
	w, ft, audits := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	w.dryRunCheck = func(ctx context.Context, groupID int64) (bool, error) { return true, nil }
	msg := handleReq(t, w, models.ActionRequest{
		GroupID: -1001, Action: models.ActionLockGroup, ActorID: 7,
		Producer: "command-handler/manual", DecisionID: "ddr6", Reason: "lock group",
	})
	if !msg.acked || ft.count("setChatPermissions") != 0 {
		t.Fatalf("acked=%v setChatPermissions=%d, want ack and no lock", msg.acked, ft.count("setChatPermissions"))
	}
	if len(*audits) != 1 || (*audits)[0].Metadata["outcome"] != "dry_run" {
		t.Fatalf("audits=%+v", *audits)
	}
}

// Round-2 inspector fix: a producer-less global ban is never laundered
// into a default "action-worker/global-ban" origin — every destination
// group gets a recorded missing_producer rejection, nothing is
// published and no blacklist row is written.
func TestGlobalBan_NoProducerRecordedRejection(t *testing.T) {
	w, _, audits := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	w.globalGroupIDs = func(ctx context.Context) ([]int64, error) { return []int64{-1001, -1002}, nil }
	blacklisted := false
	w.blacklistAdd = func(ctx context.Context, userID int64, reason string) error { blacklisted = true; return nil }
	published := 0
	w.publishAction = func(ctx context.Context, req models.ActionRequest) error { published++; return nil }
	if err := w.executeGlobalBan(t.Context(), models.ActionRequest{
		UserID: 42, Action: models.ActionGlobalBan, ActorID: 7, Reason: "global spam",
	}); err != nil {
		t.Fatal(err)
	}
	if published != 0 || blacklisted {
		t.Fatalf("producer-less global ban published=%d blacklisted=%v, want neither", published, blacklisted)
	}
	if len(*audits) != 2 {
		t.Fatalf("audits=%+v, want one recorded rejection per group", *audits)
	}
	for _, a := range *audits {
		if a.Metadata["outcome"] != "missing_producer" || a.Metadata["producer"] != "" {
			t.Errorf("audit outcome/producer = %v/%v, want missing_producer with empty producer",
				a.Metadata["outcome"], a.Metadata["producer"])
		}
	}
}

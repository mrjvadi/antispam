package analyzer_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer"
	"github.com/mrjvadi/antispamV2/shared/models"
)

type mockStore struct {
	floodCount     int64
	crossCount     int64
	duplicateCount int64
}

func (m *mockStore) IsDuplicate(_ context.Context, _, _ int64, _ time.Duration) (bool, error) {
	return false, nil
}
func (m *mockStore) IncrFlood(_ context.Context, _, _ int64, _ time.Duration) (int64, error) {
	return m.floodCount, nil
}
func (m *mockStore) RecordCrossGroup(_ context.Context, _ int64, _ string, _ int64, _ time.Duration) (int64, error) {
	return m.crossCount, nil
}
func (m *mockStore) GetCrossGroupMembers(_ context.Context, _ int64, _ string) ([]string, error) {
	return []string{"-100111", "-100222", "-100333", "-100444"}, nil
}
func (m *mockStore) RecordUserGroupHash(_ context.Context, _, _ int64, _ string, _ time.Duration) (int64, error) {
	return m.duplicateCount, nil
}

func event(text string) models.TextEvent {
	return models.TextEvent{
		UpdateID: 1, MessageID: 100,
		ChatID: -100123, UserID: 999,
		Username: "testuser", Text: text,
		Date: 1700000000,
	}
}

func TestHashConsistency(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})

	r1, _ := az.Analyze(context.Background(), event("Hello World"))
	r2, _ := az.Analyze(context.Background(), event("  hello   world  "))
	r3, _ := az.Analyze(context.Background(), event("HELLO WORLD"))

	if r1.Hash != r2.Hash {
		t.Errorf("whitespace: %q vs %q", r1.Hash, r2.Hash)
	}
	if r1.Hash != r3.Hash {
		t.Errorf("case: %q vs %q", r1.Hash, r3.Hash)
	}
}

func TestInvisibleCharEvasion(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})

	evasions := []string{
		"h\u200Be\u200Bllo",
		"h\u200Fe\u200Fllo",
		"h\uFEFFe\uFEFFllo",
	}

	base, _ := az.Analyze(context.Background(), event("hello"))
	for _, e := range evasions {
		r, _ := az.Analyze(context.Background(), event(e))
		if r.Hash != base.Hash {
			t.Errorf("invisible char not normalized: %q", e)
		}
	}
}

func TestLongText(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})

	short := strings.Repeat("a", 100)
	long := strings.Repeat("a", 5000)

	rShort, _ := az.Analyze(context.Background(), event(short))
	rLong, _ := az.Analyze(context.Background(), event(long))

	if hasViolation(rShort, models.ViolationLongText) {
		t.Error("short text should NOT trigger long-text violation")
	}
	if !hasViolation(rLong, models.ViolationLongText) {
		t.Error("long text SHOULD trigger long-text violation")
	}
}

func TestLinkSpam(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})

	clean := "check https://example.com for info"
	spam := "buy https://spam1.com https://spam2.com https://spam3.com https://spam4.com"

	rClean, _ := az.Analyze(context.Background(), event(clean))
	rSpam, _ := az.Analyze(context.Background(), event(spam))

	if hasViolation(rClean, models.ViolationLink) {
		t.Error("single link should NOT trigger link violation")
	}
	if !hasViolation(rSpam, models.ViolationLink) {
		t.Error("4 links SHOULD trigger link violation")
	}
}

func TestFloodDetection(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{floodCount: 15})
	r, _ := az.Analyze(context.Background(), event("hello"))
	if !hasViolation(r, models.ViolationFlood) {
		t.Error("flood count 15 SHOULD trigger flood violation")
	}
}

func TestNoFloodBelowThreshold(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{floodCount: 5})
	r, _ := az.Analyze(context.Background(), event("hello"))
	if hasViolation(r, models.ViolationFlood) {
		t.Error("flood count 5 should NOT trigger flood violation")
	}
}

func TestCrossGroupSpam(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{crossCount: 5})
	r, _ := az.Analyze(context.Background(), event("buy crypto!"))
	if !hasViolation(r, models.ViolationCrossGroup) {
		t.Error("cross-group 5 SHOULD trigger cross-group violation")
	}
}

// TestSeverity1DeletesOnly / TestSeverity2DeletesOnly replace the old
// TestSeverity1Actions / TestSeverity2Actions, which asserted the
// self-escalating severity ladder (sev 1 → delete+warn, sev 2 →
// delete+mute for an hour). That ladder was removed 2026-08-22 at the
// user's explicit direction: "لینک و این چیزا همشون تنظیم پیش‌فرض پاک کردن
// باشه". A lock's job is to keep the content out; what happens to the
// sender beyond that is a per-group policy an admin sets with
// "قفل <چیز> اخطار/سکوت/مسدود", never a default.
func TestSeverity1DeletesOnly(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})
	r, _ := az.Analyze(context.Background(), event(strings.Repeat("a", 5000)))

	if !hasAction(r, models.ActionDelete) {
		t.Errorf("severity 1 should still delete the message, got: %v", r.Actions)
	}
	if hasAction(r, models.ActionWarn) || hasAction(r, models.ActionMute) {
		t.Errorf("severity 1 must not punish the sender with no policy configured, got: %v", r.Actions)
	}
}

func TestSeverity2DeletesOnly(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{floodCount: 15})
	r, _ := az.Analyze(context.Background(), event("hello"))

	if !hasAction(r, models.ActionDelete) {
		t.Errorf("severity 2 should still delete the message, got: %v", r.Actions)
	}
	if hasAction(r, models.ActionMute) || hasAction(r, models.ActionBan) {
		t.Errorf("severity 2 must not restrict the sender with no policy configured, got: %v", r.Actions)
	}
}

// TestCrossGroupIsDetectionOnly replaces the old TestSeverity3Actions,
// which asserted that a cross-group hit produced an ActionGlobalBan.
// That behavior was removed 2026-08-18 at the user's explicit direction:
// "این فقط ی سیستم تشخیص هست... نباید اکشنی داشته باشه و فقط میاد بررسی
// میکنه و توی سیستم میزاره". The same text in several groups is a fact
// about a message, not a verdict about a person — a member posting an
// announcement across their groups was indistinguishable from an ad bot
// under the old rule, and got globally banned for it.
//
// The violation must still be produced (it is the Tabchi detector's
// strongest input, and is still archived as evidence); only the action
// is gone. The severity-3 → GlobalBan ladder itself is unchanged and
// stays covered directly in tests/unit/models/no_auto_ban_test.go.
func TestCrossGroupIsDetectionOnly(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{crossCount: 5})
	r, _ := az.Analyze(context.Background(), event("spam"))

	if !hasViolation(r, models.ViolationCrossGroup) {
		t.Fatal("cross-group detection must still record the violation")
	}
	if hasAction(r, models.ActionGlobalBan) {
		t.Errorf("cross-group must never produce a global ban on its own, got: %v", r.Actions)
	}
	if len(r.Actions) != 0 {
		t.Errorf("cross-group must produce no actions at all, got: %v", r.Actions)
	}
}

func TestEmptyText(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})
	r, err := az.Analyze(context.Background(), event(""))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if r.Hash != "" {
		t.Error("empty text should produce empty hash")
	}
}

func TestCleanMessage(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{floodCount: 1})
	r, _ := az.Analyze(context.Background(), event("سلام دوستان"))
	if len(r.Violations) != 0 {
		t.Errorf("clean message should have no violations, got: %v", r.Violations)
	}
}

func hasViolation(r *msganalyzer.AnalysisResult, vtype models.ViolationType) bool {
	for _, v := range r.Violations {
		if v.Type == vtype {
			return true
		}
	}
	return false
}

func hasAction(r *msganalyzer.AnalysisResult, atype models.ActionType) bool {
	for _, a := range r.Actions {
		if a.Action == atype {
			return true
		}
	}
	return false
}

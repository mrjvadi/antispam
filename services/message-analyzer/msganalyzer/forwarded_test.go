package msganalyzer

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// panicStructuralStore proves metadata-only forward analysis never pollutes
// text flood/duplicate/cross-group indexes.
type panicStructuralStore struct{}

func (panicStructuralStore) IsDuplicate(context.Context, int64, int64, time.Duration) (bool, error) {
	panic("unexpected IsDuplicate call")
}
func (panicStructuralStore) IncrFlood(context.Context, int64, int64, time.Duration) (int64, error) {
	panic("metadata-only forward incremented flood")
}
func (panicStructuralStore) RecordCrossGroup(context.Context, int64, string, int64, time.Duration) (int64, error) {
	panic("metadata-only forward recorded cross-group hash")
}
func (panicStructuralStore) GetCrossGroupMembers(context.Context, int64, string) ([]string, error) {
	panic("unexpected GetCrossGroupMembers call")
}
func (panicStructuralStore) RecordUserGroupHash(context.Context, int64, int64, string, time.Duration) (int64, error) {
	panic("metadata-only forward recorded duplicate hash")
}

func TestAnalyzeWithSettingsDeletesForwardWithoutText(t *testing.T) {
	a := NewWithStore(panicStructuralStore{})
	result, err := a.AnalyzeWithSettings(context.Background(), models.TextEvent{
		ChatID: -100123, UserID: 77, MessageID: 42, IsForwarded: true,
	}, groupsettings.Settings{
		AntiSpamEnabled:   true,
		BlockForwarded:    true,
		BlockDuplicateMsg: true,
		CrossGroupEnabled: true,
	})
	if err != nil {
		t.Fatalf("AnalyzeWithSettings: %v", err)
	}
	if len(result.Violations) != 1 || result.Violations[0].Type != models.ViolationForwarded {
		t.Fatalf("violations = %+v, want one forwarded violation", result.Violations)
	}
	// 2026-08-22: an unconfigured lock deletes and does nothing else.
	// Escalation is a per-group policy an admin sets, never a default.
	if len(result.Actions) != 1 || result.Actions[0].Action != models.ActionDelete {
		t.Fatalf("actions = %+v, want delete only", result.Actions)
	}
	if result.Hash != "" {
		t.Fatalf("metadata-only forward hash = %q, want empty", result.Hash)
	}
}

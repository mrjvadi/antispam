package analyzer_test

import (
	"testing"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func floatPtr(f float64) *float64 { return &f }

// TestPartitionByConfidenceUnscoredIsAuto confirms a Violation with no
// Confidence set (every rule that predates phase 3K) always counts as
// auto — the whole point being that adding this field never silently
// changes existing rules' behavior.
func TestPartitionByConfidenceUnscoredIsAuto(t *testing.T) {
	v := models.Violation{Type: models.ViolationProfanity, Severity: 1}
	auto, review := msganalyzer.PartitionByConfidence([]models.Violation{v}, 0.7)
	if len(auto) != 1 || len(review) != 0 {
		t.Fatalf("unscored violation should be auto: got auto=%d review=%d", len(auto), len(review))
	}
}

// TestPartitionByConfidenceBelowThresholdIsReview confirms a Violation
// scored below the threshold (phase 3K's 6 heuristic content rules) is
// held for review instead of driving an automatic action.
func TestPartitionByConfidenceBelowThresholdIsReview(t *testing.T) {
	v := models.Violation{Type: models.ViolationEmoji, Severity: 1, Confidence: floatPtr(0.5)}
	auto, review := msganalyzer.PartitionByConfidence([]models.Violation{v}, 0.7)
	if len(auto) != 0 || len(review) != 1 {
		t.Fatalf("below-threshold violation should be review: got auto=%d review=%d", len(auto), len(review))
	}
}

// TestPartitionByConfidenceAboveThresholdIsAuto confirms a scored
// violation at or above the threshold still auto-acts.
func TestPartitionByConfidenceAboveThresholdIsAuto(t *testing.T) {
	v := models.Violation{Type: models.ViolationEmoji, Severity: 1, Confidence: floatPtr(0.9)}
	auto, review := msganalyzer.PartitionByConfidence([]models.Violation{v}, 0.7)
	if len(auto) != 1 || len(review) != 0 {
		t.Fatalf("above-threshold violation should be auto: got auto=%d review=%d", len(auto), len(review))
	}
}

// TestBuildActionsFromViolationsThreadsConfidence confirms the winning
// violation's Confidence reaches the resulting ActionRequest — this is
// what finally makes ActionRequest.Confidence/AuditEntry.Confidence (dead
// since foundation phase 0) start carrying real data.
func TestBuildActionsFromViolationsThreadsConfidence(t *testing.T) {
	event := models.TextEvent{ChatID: -100, UserID: 1, MessageID: 2}
	v := models.Violation{Type: models.ViolationProfanity, Severity: 1, Confidence: floatPtr(0.9)}
	actions := models.BuildActionsFromViolations(locale.DefaultLang, event, []models.Violation{v}, nil)
	if len(actions) == 0 {
		t.Fatal("expected at least one action")
	}
	for _, a := range actions {
		// ActionSendMessage here is the auto-notice appendAutoNotice adds
		// alongside a non-delete enforcement action (2026-08-18) — a plain
		// user-facing chat message, not an enforcement action the audit
		// log threads Confidence through, so it's deliberately excluded.
		if a.Action == models.ActionSendMessage {
			continue
		}
		if a.Confidence == nil || *a.Confidence != 0.9 {
			t.Errorf("action %s: expected Confidence 0.9, got %v", a.Action, a.Confidence)
		}
	}
}

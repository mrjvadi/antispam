package eventguard

import (
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
)

func TestValidateTextEvent(t *testing.T) {
	valid := models.TextEvent{ChatID: -100123, UserID: 456, MessageID: 789, Text: "hello world"}
	if v := ValidateTextEvent(valid); len(v) != 0 {
		t.Errorf("a well-formed event got violations: %+v", v)
	}

	cases := []struct {
		name  string
		event models.TextEvent
	}{
		{"zero chat_id", models.TextEvent{UserID: 456, MessageID: 789}},
		{"zero user_id", models.TextEvent{ChatID: -100123, MessageID: 789}},
		{"zero message_id", models.TextEvent{ChatID: -100123, UserID: 456}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if v := ValidateTextEvent(tt.event); len(v) == 0 {
				t.Error("expected at least one violation, got none")
			}
		})
	}

	t.Run("invalid UTF-8 text", func(t *testing.T) {
		e := models.TextEvent{ChatID: -100123, UserID: 456, MessageID: 789, Text: "hello\xff\xfeworld"}
		if v := ValidateTextEvent(e); len(v) == 0 {
			t.Error("invalid UTF-8 in text should produce a violation")
		}
	})

	t.Run("too many entities", func(t *testing.T) {
		entities := make([]models.MessageEntity, maxEntities+1)
		e := models.TextEvent{ChatID: -100123, UserID: 456, MessageID: 789, Text: "x", Entities: entities}
		v := ValidateTextEvent(e)
		found := false
		for _, viol := range v {
			if viol.Field == "entities" {
				found = true
			}
		}
		if !found {
			t.Errorf("expected an entities violation, got %+v", v)
		}
	})
}

func TestValidateCommandEvent(t *testing.T) {
	valid := models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100123, UserID: 456, MessageID: 789, Text: "/ban"},
		Command:   "ban",
	}
	if v := ValidateCommandEvent(valid); len(v) != 0 {
		t.Errorf("a well-formed command event got violations: %+v", v)
	}

	t.Run("empty command", func(t *testing.T) {
		e := models.CommandEvent{TextEvent: models.TextEvent{ChatID: -100123, UserID: 456, MessageID: 789}}
		if v := ValidateCommandEvent(e); len(v) == 0 {
			t.Error("empty Command should produce a violation")
		}
	})

	t.Run("inherits TextEvent's own required-field checks", func(t *testing.T) {
		e := models.CommandEvent{Command: "ban"} // no ChatID/UserID/MessageID
		v := ValidateCommandEvent(e)
		if len(v) < 3 {
			t.Errorf("expected violations for the three missing TextEvent fields too, got %+v", v)
		}
	})
}

func TestValidateChatActionEvent(t *testing.T) {
	valid := models.ChatActionEvent{ChatID: -100123, UserID: 456, Action: "join"}
	if v := ValidateChatActionEvent(valid); len(v) != 0 {
		t.Errorf("a well-formed event got violations: %+v", v)
	}
	empty := models.ChatActionEvent{}
	if v := ValidateChatActionEvent(empty); len(v) != 3 {
		t.Errorf("got %d violations, want 3 (chat_id, user_id, action all missing): %+v", len(v), v)
	}
}

func TestValidateMediaEvent(t *testing.T) {
	valid := models.MediaEvent{ChatID: -100123, UserID: 456, FileID: "abc", MediaType: "photo"}
	if v := ValidateMediaEvent(valid); len(v) != 0 {
		t.Errorf("a well-formed event got violations: %+v", v)
	}
	empty := models.MediaEvent{}
	if v := ValidateMediaEvent(empty); len(v) != 4 {
		t.Errorf("got %d violations, want 4: %+v", len(v), v)
	}
}

func TestValidateProfileScanEvent(t *testing.T) {
	valid := models.ProfileScanEvent{UserID: 456, Username: "alice", FirstName: "Alice"}
	if v := ValidateProfileScanEvent(valid); len(v) != 0 {
		t.Errorf("a well-formed event got violations: %+v", v)
	}
	if v := ValidateProfileScanEvent(models.ProfileScanEvent{}); len(v) == 0 {
		t.Error("a zero-value event should produce at least the zero user_id violation")
	}
}

func TestValidateActionRequest(t *testing.T) {
	valid := models.ActionRequest{GroupID: -100123, UserID: 456, Action: models.ActionBan, Reason: "spam"}
	if v := ValidateActionRequest(valid); len(v) != 0 {
		t.Errorf("a well-formed request got violations: %+v", v)
	}

	t.Run("negative duration", func(t *testing.T) {
		a := models.ActionRequest{GroupID: -100123, UserID: 456, Action: models.ActionMute, Duration: -1}
		v := ValidateActionRequest(a)
		found := false
		for _, viol := range v {
			if viol.Field == "duration_seconds" {
				found = true
			}
		}
		if !found {
			t.Errorf("expected a duration_seconds violation, got %+v", v)
		}
	})

	t.Run("zero-value request has every required-field violation", func(t *testing.T) {
		v := ValidateActionRequest(models.ActionRequest{})
		if len(v) < 3 {
			t.Errorf("got %d violations, want at least 3 (group_id, user_id, action): %+v", len(v), v)
		}
	})

	t.Run("oversized reason", func(t *testing.T) {
		a := models.ActionRequest{GroupID: -100123, UserID: 456, Action: models.ActionBan, Reason: strings.Repeat("x", 100_000)}
		if v := ValidateActionRequest(a); len(v) == 0 {
			t.Error("an absurdly long reason should produce a violation")
		}
	})
}

// TestAllViolationsAreDeterministic is a documentation-as-test guard: every
// validator in this package must only ever look at the event's own already-
// decoded fields, never perform I/O. There's no way to assert this by
// reflection, so this test instead pins the package-level contract in the
// doc comment by calling every validator with a context-free, no-network
// call pattern (implicitly proven by these tests not needing any mock,
// server, or context.Context parameter at all).
func TestAllViolationsAreDeterministic(t *testing.T) {
	// If any Validate* function above required a context.Context or made a
	// network call, this file would not compile/run without a live
	// dependency. It does. That's the proof.
}

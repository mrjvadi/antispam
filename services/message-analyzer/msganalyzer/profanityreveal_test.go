package msganalyzer

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func profanityViolation() models.Violation {
	return models.Violation{Type: models.ViolationProfanity, Detail: "badword", Severity: 1, Rule: "profanity", RuleVersion: "v1"}
}

func deleteAction(chatID, msgID int64) models.ActionRequest {
	return models.ActionRequest{GroupID: chatID, MessageID: msgID, Action: models.ActionDelete, Reason: "profanity: badword"}
}

// TestBuildProfanityRevealNotice_HappyPath proves a profanity hit that
// actually results in a delete gets a notice carrying a button that
// references the exact flagged message — the mechanism the reveal-callback
// handler later uses to fetch the archived text back (shared/mongostore's
// GetArchivedMessageText is keyed on group_id + message_id, exactly what
// this callback_data carries).
func TestBuildProfanityRevealNotice_HappyPath(t *testing.T) {
	event := models.TextEvent{ChatID: -100, UserID: 555, MessageID: 42, FirstName: "Sara"}
	violations := []models.Violation{profanityViolation()}
	actions := []models.ActionRequest{deleteAction(event.ChatID, event.MessageID)}

	notice, ok := buildProfanityRevealNotice(locale.Fa, event, violations, actions, true)
	if !ok {
		t.Fatal("expected a notice for a profanity hit that resulted in a delete")
	}
	if notice.Action != models.ActionSendMessage {
		t.Errorf("notice.Action = %q, want %q", notice.Action, models.ActionSendMessage)
	}
	if notice.GroupID != event.ChatID {
		t.Errorf("notice.GroupID = %d, want %d", notice.GroupID, event.ChatID)
	}
	if notice.Reason == "" {
		t.Error("expected non-empty notice text")
	}
	if !notice.SkipAggregation {
		t.Error("expected SkipAggregation — this notice must never coalesce with an unrelated send")
	}

	// The button must reference this exact message id, so the reveal
	// callback (command-handler) can look the archived text back up by
	// (group_id, message_id).
	var kb inlineKeyboardMarkup
	if err := json.Unmarshal([]byte(notice.ReplyMarkup), &kb); err != nil {
		t.Fatalf("ReplyMarkup did not unmarshal as an inline keyboard: %v", err)
	}
	if len(kb.InlineKeyboard) != 1 || len(kb.InlineKeyboard[0]) != 1 {
		t.Fatalf("expected exactly one button, got %v", kb.InlineKeyboard)
	}
	wantData := "rvl:42"
	if got := kb.InlineKeyboard[0][0].CallbackData; got != wantData {
		t.Errorf("callback_data = %q, want %q", got, wantData)
	}
	if kb.InlineKeyboard[0][0].Text == "" {
		t.Error("expected a non-empty button label")
	}
}

// TestBuildProfanityRevealNotice_NoMongoNoButton proves the feature never
// offers a button it cannot honor: without Mongo, archiveViolations never
// captured the text in the first place (see analyzer.go's
// archiveViolations), so a "reveal" button would always answer
// "not found" — worse than no button at all.
func TestBuildProfanityRevealNotice_NoMongoNoButton(t *testing.T) {
	event := models.TextEvent{ChatID: -100, UserID: 555, MessageID: 42}
	violations := []models.Violation{profanityViolation()}
	actions := []models.ActionRequest{deleteAction(event.ChatID, event.MessageID)}

	if _, ok := buildProfanityRevealNotice(locale.Fa, event, violations, actions, false); ok {
		t.Error("expected no notice when Mongo (the archive) is unavailable")
	}
}

// TestBuildProfanityRevealNotice_NoProfanityNoButton proves an unrelated
// deletion (e.g. a link lock) never grows this button — it exists
// specifically for "what did they actually say", not every delete.
func TestBuildProfanityRevealNotice_NoProfanityNoButton(t *testing.T) {
	event := models.TextEvent{ChatID: -100, UserID: 555, MessageID: 42}
	violations := []models.Violation{{Type: models.ViolationLink, Detail: "example.com", Severity: 2}}
	actions := []models.ActionRequest{deleteAction(event.ChatID, event.MessageID)}

	if _, ok := buildProfanityRevealNotice(locale.Fa, event, violations, actions, true); ok {
		t.Error("expected no notice for a non-profanity violation")
	}
}

// TestBuildProfanityRevealNotice_NoDeleteNoButton proves the notice only
// ever explains an actual deletion — a profanity match that (for whatever
// configured reason) didn't delete the message has nothing for the notice
// to be attached to.
func TestBuildProfanityRevealNotice_NoDeleteNoButton(t *testing.T) {
	event := models.TextEvent{ChatID: -100, UserID: 555, MessageID: 42}
	violations := []models.Violation{profanityViolation()}

	if _, ok := buildProfanityRevealNotice(locale.Fa, event, violations, nil, true); ok {
		t.Error("expected no notice when no ActionDelete was produced for this message")
	}
}

// TestBuildProfanityRevealNotice_MentionsOffender is a basic sanity check
// that the notice text is actually about the right user (via {mention}),
// not a generic string that could belong to anyone.
func TestBuildProfanityRevealNotice_MentionsOffender(t *testing.T) {
	event := models.TextEvent{ChatID: -100, UserID: 777, MessageID: 9, Username: "someuser"}
	violations := []models.Violation{profanityViolation()}
	actions := []models.ActionRequest{deleteAction(event.ChatID, event.MessageID)}

	notice, ok := buildProfanityRevealNotice(locale.Fa, event, violations, actions, true)
	if !ok {
		t.Fatal("expected a notice")
	}
	if !strings.Contains(notice.Reason, "someuser") {
		t.Errorf("notice text %q does not mention the offender's username", notice.Reason)
	}
}

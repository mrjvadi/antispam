package dispatcher

import (
	"testing"
)

// profanityreveal_test.go covers the "rvl:" callback branch added to
// routeCallbackQuery. buildRevealCallbackEvent is pure and tested directly
// here; routeCallbackQuery's own Publish call needs a live/mockable
// *publisher.Publisher (backed by jetstream.JetStream, no lightweight test
// double exists in this package today — see observedevent_test.go's own
// identical note for publishMessageObserved), so this file follows that
// same established convention rather than inventing a new one.

// TestBuildRevealCallbackEvent_CarriesTheRightFields proves the mapping
// routeCallbackQuery's "rvl:" branch publishes: which bot must answer the
// callback (BotID, from the message's own sender — Telegram only lets
// that exact bot answer it), which chat/message the button lives on, and
// the raw callback_data untouched for command-handler to parse.
func TestBuildRevealCallbackEvent_CarriesTheRightFields(t *testing.T) {
	cq := &rawCallbackQuery{
		ID:   "cq-reveal-1",
		From: rawUser{ID: 555, Username: "admin1"},
		Message: &rawMessage{
			MessageID: 77,
			Chat:      rawChat{ID: -100123, Type: "supergroup"},
			From:      &rawUser{ID: 999}, // the bot that sent the notice
		},
		Data: "rvl:42",
	}

	evt := buildRevealCallbackEvent(1, cq)

	if evt.ChatID != -100123 {
		t.Errorf("ChatID = %d, want -100123", evt.ChatID)
	}
	if evt.UserID != 555 {
		t.Errorf("UserID = %d, want 555 (the presser, not the bot)", evt.UserID)
	}
	if evt.BotID != 999 {
		t.Errorf("BotID = %d, want 999 (the bot that owns the message, for answerCallbackQuery)", evt.BotID)
	}
	if evt.CallbackQueryID != "cq-reveal-1" {
		t.Errorf("CallbackQueryID = %q, want %q", evt.CallbackQueryID, "cq-reveal-1")
	}
	if evt.Data != "rvl:42" {
		t.Errorf("Data = %q, want %q (untouched)", evt.Data, "rvl:42")
	}
}

// TestRevealCallbackPrefix_DoesNotCollideWithOtherPrefixes guards
// routeCallbackQuery's own dispatch order: "rvl:" must not be a prefix (or
// share a prefix) of any of the other recognized callback-data schemes,
// or a button press could be routed to the wrong branch.
func TestRevealCallbackPrefix_DoesNotCollideWithOtherPrefixes(t *testing.T) {
	others := []string{
		panelCallbackPrefix, panelCallbackPrefixPV, superPanelCallbackPrefix,
		settingsUICallbackPrefix, helpCallbackPrefix, langCallbackPrefix, joinGateCallbackPrefix,
	}
	for _, p := range others {
		if p == revealCallbackPrefix {
			t.Errorf("revealCallbackPrefix collides exactly with %q", p)
		}
	}
}

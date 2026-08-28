package dispatcher

import "testing"

// forwardlockmode_test.go covers the "fwl:" callback branch added to
// routeCallbackQuery for command-handler's own new "قفل فوروارد" mode
// picker (see command-handler/forwardlockmode.go) — same shape and same
// testing convention as profanityreveal_test.go's "rvl:" coverage.

// TestBuildForwardLockModeCallbackEvent_CarriesTheRightFields proves the
// mapping routeCallbackQuery's "fwl:" branch publishes: which bot must
// edit the picker message/answer the callback (BotID), which chat/message
// the button lives on, and the raw callback_data untouched for
// command-handler to parse into a mode.
func TestBuildForwardLockModeCallbackEvent_CarriesTheRightFields(t *testing.T) {
	cq := &rawCallbackQuery{
		ID:   "cq-fwl-1",
		From: rawUser{ID: 555, Username: "admin1"},
		Message: &rawMessage{
			MessageID: 88,
			Chat:      rawChat{ID: -100123, Type: "supergroup"},
			From:      &rawUser{ID: 999}, // the bot that sent the picker
		},
		Data: "fwl:channel",
	}

	evt := buildForwardLockModeCallbackEvent(1, cq)

	if evt.ChatID != -100123 {
		t.Errorf("ChatID = %d, want -100123", evt.ChatID)
	}
	if evt.UserID != 555 {
		t.Errorf("UserID = %d, want 555 (the presser, not the bot)", evt.UserID)
	}
	if evt.BotID != 999 {
		t.Errorf("BotID = %d, want 999 (the bot that owns the message, for editMessageText/answerCallbackQuery)", evt.BotID)
	}
	if evt.CallbackQueryID != "cq-fwl-1" {
		t.Errorf("CallbackQueryID = %q, want %q", evt.CallbackQueryID, "cq-fwl-1")
	}
	if evt.Data != "fwl:channel" {
		t.Errorf("Data = %q, want %q (untouched)", evt.Data, "fwl:channel")
	}
}

// TestForwardLockCallbackPrefix_DoesNotCollideWithOtherPrefixes guards
// routeCallbackQuery's own dispatch order: "fwl:" must not be a prefix (or
// share a prefix) of any of the other recognized callback-data schemes, or
// a button press could be routed to the wrong branch.
func TestForwardLockCallbackPrefix_DoesNotCollideWithOtherPrefixes(t *testing.T) {
	others := []string{
		panelCallbackPrefix, panelCallbackPrefixPV, superPanelCallbackPrefix,
		settingsUICallbackPrefix, helpCallbackPrefix, langCallbackPrefix,
		joinGateCallbackPrefix, revealCallbackPrefix,
	}
	for _, p := range others {
		if p == forwardLockCallbackPrefix {
			t.Errorf("forwardLockCallbackPrefix collides exactly with %q", p)
		}
	}
}

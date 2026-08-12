package eventsmanager

import "testing"

func TestShouldSendWelcomeSuppressesBotsAndGatedJoins(t *testing.T) {
	tests := []struct {
		name                  string
		welcome, isBot, gated bool
		want                  bool
	}{
		{"normal member", true, false, false, true},
		{"bot member", true, true, false, false},
		{"captcha gated", true, false, true, false},
		{"disabled", false, false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldSendWelcome(tt.welcome, tt.isBot, tt.gated); got != tt.want {
				t.Fatalf("shouldSendWelcome() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestShouldSendWelcomeFailsClosedForUnknownAdmissionState(t *testing.T) {
	if shouldSendWelcome(true, false, true) {
		t.Fatal("welcome must stay suppressed while admission state is unknown")
	}
}

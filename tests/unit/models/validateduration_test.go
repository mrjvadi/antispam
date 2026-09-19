package models_test

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// TestValidateDuration covers plan 018 §Phase A's explicit time contract:
// 0 means permanent (always valid); anything else must fall in
// [30s, 366d] — Telegram's own until_date "less than 30s or more than
// 366d = forever" rule made explicit instead of relied on silently. A
// Duration of, say, 15 seconds used to "work" only by accident (Telegram
// treated it as forever too), which is exactly the bug this validation
// exists to catch instead of perpetuate.
func TestValidateDuration(t *testing.T) {
	cases := []struct {
		name    string
		seconds int
		wantErr bool
	}{
		{"zero is the permanent sentinel", 0, false},
		{"1 second — inside Telegram's own forever-window, must be rejected", 1, true},
		{"29 seconds — still inside the forever-window", 29, true},
		{"30 seconds — the documented floor", 30, false},
		{"31 seconds — comfortably valid", 31, false},
		{"366 days — the documented ceiling", models.MaxActionDurationSecs, false},
		{"366 days + 1 second — over the ceiling", models.MaxActionDurationSecs + 1, true},
		{"negative", -1, true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			err := models.ValidateDuration(tt.seconds)
			if tt.wantErr && err == nil {
				t.Errorf("ValidateDuration(%d) = nil, want an error", tt.seconds)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("ValidateDuration(%d) = %v, want nil", tt.seconds, err)
			}
		})
	}
}

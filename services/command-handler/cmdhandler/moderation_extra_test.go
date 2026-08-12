package cmdhandler

import "testing"

// TestResolveDeleteTargetMessageID is the regression test for plan 008
// §5.3: /del must delete the replied-to message (or an explicit numeric
// argument), never the /del command's own message id.
func TestResolveDeleteTargetMessageID(t *testing.T) {
	tests := []struct {
		name      string
		replyToID int64
		args      string
		want      int64
	}{
		{"reply takes priority", 555, "999", 555},
		{"reply only", 555, "", 555},
		{"numeric argument, no reply", 0, "12345", 12345},
		{"numeric argument with trailing words", 0, "12345 extra", 12345},
		{"no reply, no argument — no-op", 0, "", 0},
		{"non-numeric argument — no-op", 0, "not-a-number", 0},
		{"negative argument — no-op", 0, "-5", 0},
		{"zero argument — no-op", 0, "0", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveDeleteTargetMessageID(tt.replyToID, tt.args); got != tt.want {
				t.Fatalf("resolveDeleteTargetMessageID(%d, %q) = %d, want %d", tt.replyToID, tt.args, got, tt.want)
			}
		})
	}
}

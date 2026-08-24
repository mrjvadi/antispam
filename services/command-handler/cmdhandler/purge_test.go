package cmdhandler

import (
	"reflect"
	"testing"
)

// TestResolvePurgeMessageIDs is the regression test for plan 008 §8.1's
// /purge: reply-based ranges, count-based ranges, and the mandatory safe
// cap (never an unbounded bulk-delete).
func TestResolvePurgeMessageIDs(t *testing.T) {
	tests := []struct {
		name             string
		commandMessageID int64
		replyToID        int64
		args             string
		want             []int64
	}{
		{"reply range, small", 105, 100, "", []int64{100, 101, 102, 103, 104, 105}},
		{"reply range takes priority over args", 105, 100, "50", []int64{100, 101, 102, 103, 104, 105}},
		{"count-based, no reply", 110, 0, "3", []int64{107, 108, 109, 110}},
		{"Persian count", 110, 0, "۳", []int64{107, 108, 109, 110}},
		{"Devanagari count", 110, 0, "३", []int64{107, 108, 109, 110}},
		{"no reply, no args — nothing to do", 110, 0, "", nil},
		{"non-numeric args — nothing to do", 110, 0, "not-a-number", nil},
		{"zero count — nothing to do", 110, 0, "0", nil},
		{"negative count — nothing to do", 110, 0, "-5", nil},
		{"reply after command id — invalid, nothing to do", 100, 105, "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolvePurgeMessageIDs(tt.commandMessageID, tt.replyToID, tt.args)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("resolvePurgeMessageIDs(%d, %d, %q) = %v, want %v", tt.commandMessageID, tt.replyToID, tt.args, got, tt.want)
			}
		})
	}
}

// TestResolvePurgeMessageIDsCapsAtMax guards the safe-batch requirement
// directly: a huge reply range must never exceed maxPurgeMessages.
func TestResolvePurgeMessageIDsCapsAtMax(t *testing.T) {
	got := resolvePurgeMessageIDs(1_000_000, 1, "")
	if len(got) != maxPurgeMessages {
		t.Fatalf("len(got) = %d, want %d (the safe cap)", len(got), maxPurgeMessages)
	}
	// The cap must keep the *end* of the range (closest to "now"), not the
	// start — an admin purging a huge accidental reply should still clear
	// the most recent spam, not some arbitrary early slice.
	if got[len(got)-1] != 1_000_000 {
		t.Fatalf("last id = %d, want the command's own message id (1000000)", got[len(got)-1])
	}
}

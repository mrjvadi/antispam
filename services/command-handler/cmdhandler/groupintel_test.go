package cmdhandler

import (
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/locale"
)

func TestGroupIntelWindowBucket_TruncatesToFixedSize(t *testing.T) {
	tm := time.Date(2026, 8, 10, 14, 37, 12, 0, time.UTC)
	got := groupIntelWindowBucket(tm)
	want := "2026-08-10T14-30" // truncated down to the 10-minute boundary
	if got != want {
		t.Fatalf("groupIntelWindowBucket = %q, want %q", got, want)
	}
}

func TestGroupIntelWindowBucket_NonUTCInputNormalized(t *testing.T) {
	loc := time.FixedZone("test", 3*60*60+30*60) // +03:30, this project's own local offset
	tm := time.Date(2026, 8, 10, 18, 7, 0, 0, loc)
	got := groupIntelWindowBucket(tm)
	want := groupIntelWindowBucket(tm.UTC())
	if got != want {
		t.Fatalf("groupIntelWindowBucket(non-UTC) = %q, want %q (must normalize to UTC first)", got, want)
	}
}

func TestParseGIBucketSnapshot(t *testing.T) {
	snap := map[string]string{
		"message_count":    "42",
		"edit_count":       "3",
		"reply_count":      "10",
		"command_count":    "5",
		"forwarded_count":  "2",
		"inline_bot_count": "1",
		"kind:photo":       "7",
		"kind:sticker":     "4",
		"unknown_field":    "99",  // must be ignored, not crash
		"garbage":          "abc", // non-integer, must be skipped
	}
	c := parseGIBucketSnapshot(snap)
	if c.MessageCount != 42 || c.EditCount != 3 || c.ReplyCount != 10 ||
		c.CommandCount != 5 || c.ForwardedCount != 2 || c.InlineBotCount != 1 {
		t.Fatalf("parsed counts = %+v, want message=42 edit=3 reply=10 command=5 forwarded=2 inline_bot=1", c)
	}
	if c.MediaMix["photo"] != 7 || c.MediaMix["sticker"] != 4 {
		t.Fatalf("media mix = %v, want photo=7 sticker=4", c.MediaMix)
	}
	if len(c.MediaMix) != 2 {
		t.Fatalf("media mix has %d entries, want exactly 2 (unknown_field/garbage must not leak in)", len(c.MediaMix))
	}
}

func TestParseGIBucketSnapshot_EmptyIsZeroValueNotNil(t *testing.T) {
	c := parseGIBucketSnapshot(map[string]string{})
	if c.MediaMix == nil {
		t.Fatal("MediaMix must be a non-nil empty map, matching giservice.LocalProfile's own convention")
	}
}

func TestTopMediaKinds_OrdersByCountDescendingCapsAtThree(t *testing.T) {
	mix := map[string]int64{"photo": 10, "gif": 30, "sticker": 20, "voice": 1, "video": 0}
	got := topMediaKinds(mix)
	want := []string{"gif", "sticker", "photo"}
	if len(got) != len(want) {
		t.Fatalf("topMediaKinds = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("topMediaKinds = %v, want %v", got, want)
		}
	}
}

func TestTopMediaKinds_TiesBrokenDeterministically(t *testing.T) {
	mix := map[string]int64{"zebra": 5, "apple": 5}
	got := topMediaKinds(mix)
	if len(got) != 2 || got[0] != "apple" || got[1] != "zebra" {
		t.Fatalf("topMediaKinds tie-break = %v, want [apple zebra] (alphabetical)", got)
	}
}

func TestTopMediaKinds_EmptyReturnsEmptySlice(t *testing.T) {
	if got := topMediaKinds(map[string]int64{}); len(got) != 0 {
		t.Fatalf("topMediaKinds(empty) = %v, want empty", got)
	}
}

func TestFormatPeakHour_PicksHighestCount(t *testing.T) {
	// hour 26 = day 1 (Monday, index 1 in the Sun-based week), hour 2.
	hours := map[int]int64{10: 5, 26: 50, 100: 20}
	got := formatPeakHour(locale.DefaultLang, hours)
	if got == "" {
		t.Fatal("formatPeakHour returned empty string for non-empty input")
	}
	// Sanity: the winning hour's count (50) must appear in the rendered text.
	if !containsDigits(got, "50") {
		t.Fatalf("formatPeakHour = %q, want it to mention the winning count 50", got)
	}
}

func TestFormatPeakHour_EmptyReturnsNoDataPlaceholder(t *testing.T) {
	got := formatPeakHour(locale.DefaultLang, map[int]int64{})
	want := locale.TPlain(locale.DefaultLang, "cmd.groupintel_no_data")
	if got != want {
		t.Fatalf("formatPeakHour(empty) = %q, want the no-data placeholder %q", got, want)
	}
}

func containsDigits(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

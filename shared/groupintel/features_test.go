package groupintel

import (
	"testing"
	"time"
)

func TestExtractFeatures_ScriptCounts(t *testing.T) {
	f := ExtractFeatures("سلام hello привет")
	if f.Scripts.Persian == 0 {
		t.Error("expected Persian (Arabic-block) runes counted")
	}
	if f.Scripts.Latin == 0 {
		t.Error("expected Latin runes counted")
	}
	if f.Scripts.Cyrillic == 0 {
		t.Error("expected Cyrillic runes counted")
	}
}

func TestExtractFeatures_LengthBucket(t *testing.T) {
	cases := []struct {
		name string
		text string
		want LengthBucket
	}{
		{"short", "hi", LengthShort},
		{"exactly at short boundary", stringOfLen(shortMaxRunes), LengthShort},
		{"medium", stringOfLen(shortMaxRunes + 1), LengthMedium},
		{"exactly at medium boundary", stringOfLen(mediumMaxRunes), LengthMedium},
		{"long", stringOfLen(mediumMaxRunes + 1), LengthLong},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ExtractFeatures(c.text).LengthBucket; got != c.want {
				t.Errorf("LengthBucket(%d runes) = %q, want %q", len([]rune(c.text)), got, c.want)
			}
		})
	}
}

func stringOfLen(n int) string {
	out := make([]rune, n)
	for i := range out {
		out[i] = 'a'
	}
	return string(out)
}

func TestExtractFeatures_EmojiCount(t *testing.T) {
	f := ExtractFeatures("great job 🎉🎉🎉")
	if f.EmojiCount != 3 {
		t.Errorf("EmojiCount = %d, want 3", f.EmojiCount)
	}
}

func TestExtractFeatures_PunctuationCounts(t *testing.T) {
	f := ExtractFeatures("really?! are you sure? yes!!")
	if f.QuestionMarks != 2 {
		t.Errorf("QuestionMarks = %d, want 2", f.QuestionMarks)
	}
	if f.ExclamationMarks != 3 {
		t.Errorf("ExclamationMarks = %d, want 3", f.ExclamationMarks)
	}
}

func TestExtractFeatures_PersianQuestionMark(t *testing.T) {
	f := ExtractFeatures("حالت چطوره؟")
	if f.QuestionMarks != 1 {
		t.Errorf("QuestionMarks = %d, want 1 (Persian ؟)", f.QuestionMarks)
	}
}

func TestExtractFeatures_MentionAndHashtagCounts(t *testing.T) {
	f := ExtractFeatures("hey @alice @bob check #golang #telegram")
	if f.MentionCount != 2 {
		t.Errorf("MentionCount = %d, want 2", f.MentionCount)
	}
	if f.HashtagCount != 2 {
		t.Errorf("HashtagCount = %d, want 2", f.HashtagCount)
	}
}

func TestExtractFeatures_URLCount(t *testing.T) {
	f := ExtractFeatures("check https://example.com and http://foo.bar too")
	if f.URLCount != 2 {
		t.Errorf("URLCount = %d, want 2", f.URLCount)
	}
}

func TestExtractFeatures_URLCount_NoFalsePositiveOnPlainText(t *testing.T) {
	f := ExtractFeatures("this message has no links at all")
	if f.URLCount != 0 {
		t.Errorf("URLCount = %d, want 0", f.URLCount)
	}
}

func TestExtractFeatures_CombinedMessage(t *testing.T) {
	f := ExtractFeatures("سلام @admin آیا لینک https://example.com کار میکنه؟ 🎉")
	if f.Scripts.Persian == 0 {
		t.Error("expected Persian runes")
	}
	if f.MentionCount != 1 {
		t.Errorf("MentionCount = %d, want 1", f.MentionCount)
	}
	if f.URLCount != 1 {
		t.Errorf("URLCount = %d, want 1", f.URLCount)
	}
	if f.QuestionMarks != 1 {
		t.Errorf("QuestionMarks = %d, want 1", f.QuestionMarks)
	}
	if f.EmojiCount != 1 {
		t.Errorf("EmojiCount = %d, want 1", f.EmojiCount)
	}
}

func TestExtractFeatures_EmptyText(t *testing.T) {
	f := ExtractFeatures("")
	if f.RuneCount != 0 || f.LengthBucket != LengthShort {
		t.Errorf("got %+v, want zero-value/short for empty text", f)
	}
}

func TestExtractHourOfWeek_ConsecutiveDaysDifferBy24(t *testing.T) {
	// The real invariant this function exists to provide: the same hour on
	// consecutive days is exactly one day (24 buckets) apart, whichever
	// specific weekday it happens to be.
	day1 := time.Date(2026, 8, 9, 14, 0, 0, 0, time.UTC)
	day2 := day1.Add(24 * time.Hour)
	got1, got2 := ExtractHourOfWeek(day1), ExtractHourOfWeek(day2)
	diff := (got2 - got1 + hoursPerWeek) % hoursPerWeek
	if diff != 24 {
		t.Errorf("consecutive-day diff = %d, want 24 (got1=%d got2=%d)", diff, got1, got2)
	}
}

func TestExtractHourOfWeek_WrapsAtWeekBoundary(t *testing.T) {
	// Saturday 23:00 -> Sunday 00:00 must wrap from 167 back to 0, not
	// overflow past the [0,168) range.
	saturday := time.Date(2026, 8, 8, 23, 0, 0, 0, time.UTC)
	for saturday.Weekday() != time.Saturday {
		saturday = saturday.Add(24 * time.Hour)
	}
	sunday := saturday.Add(time.Hour)
	got1, got2 := ExtractHourOfWeek(saturday), ExtractHourOfWeek(sunday)
	if got1 != hoursPerWeek-1 {
		t.Errorf("Saturday 23:00 = %d, want %d (last bucket)", got1, hoursPerWeek-1)
	}
	if got2 != 0 {
		t.Errorf("Sunday 00:00 = %d, want 0 (wraps to first bucket)", got2)
	}
}

func TestExtractHourOfWeek_BoundedRange(t *testing.T) {
	for day := range 14 {
		for hour := 0; hour < 24; hour += 3 {
			ts := time.Date(2026, 8, 1+day, hour, 0, 0, 0, time.UTC)
			got := ExtractHourOfWeek(ts)
			if got < 0 || got >= hoursPerWeek {
				t.Fatalf("ExtractHourOfWeek(%v) = %d, out of [0,%d) range", ts, got, hoursPerWeek)
			}
		}
	}
}

func TestExtractHourOfWeek_ConvertsToUTCFirst(t *testing.T) {
	// 23:00 in UTC+3 is 20:00 UTC the same day — a naive .Hour() call
	// without .UTC() first would get this wrong.
	loc := time.FixedZone("UTC+3", 3*60*60)
	local := time.Date(2026, 8, 9, 23, 0, 0, 0, loc)
	got := ExtractHourOfWeek(local)
	want := ExtractHourOfWeek(time.Date(2026, 8, 9, 20, 0, 0, 0, time.UTC))
	if got != want {
		t.Errorf("ExtractHourOfWeek(23:00 UTC+3) = %d, want %d (== 20:00 UTC)", got, want)
	}
}

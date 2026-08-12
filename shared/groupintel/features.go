// Package groupintel holds Plan 011's local, no-LLM per-message feature
// extraction (§7.1) — pure functions only. No Redis, no Mongo, no NATS
// consumer, no service: this is deliberately the foundation Phase C's
// eventual group-intelligence service will import, built and tested in
// isolation first, matching this project's established "pure logic before
// service/infra wiring" pattern.
package groupintel

import (
	"time"
	"unicode"
)

// ScriptCounts are per-message rune counts by script. Persian uses the
// unicode.Arabic block as its detection proxy — Persian has no dedicated
// Unicode script property of its own, so this mirrors
// message-analyzer/rules/checks_lang.go's own already-established
// classifyScript convention exactly, not a new one invented here.
type ScriptCounts struct {
	Persian  int
	Latin    int
	Cyrillic int
	Other    int
}

// LengthBucket classifies a message by its rune count — this package's own
// scoped threshold choice (no existing project precedent to match).
type LengthBucket string

const (
	LengthShort  LengthBucket = "short"  // <= shortMaxRunes
	LengthMedium LengthBucket = "medium" // <= mediumMaxRunes
	LengthLong   LengthBucket = "long"   // > mediumMaxRunes
)

const (
	shortMaxRunes  = 20
	mediumMaxRunes = 200
)

// emojiRanges mirrors message-analyzer/rules/checks_lang.go's own
// EmojiRule table exactly (a hand-picked approximation of the main
// pictograph/symbol/flag blocks, not a complete emoji property table) —
// duplicated here deliberately rather than exported cross-module, the same
// small-well-commented-duplication-over-premature-shared-abstraction
// precedent this project already uses elsewhere for a single range table.
var emojiRanges = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x2600, Hi: 0x27BF, Stride: 1},
	},
	R32: []unicode.Range32{
		{Lo: 0x1F1E6, Hi: 0x1F1FF, Stride: 1},
		{Lo: 0x1F300, Hi: 0x1FAFF, Stride: 1},
	},
}

// Features is one message's local extraction result. Deliberately does NOT
// include: command/reply/forward/edit flags (already on
// models.MessageObservedEvent, plan 040 — redundant to duplicate here),
// media kind (already solved, dispatcher.detectMedia +
// MessageObservedEvent.MessageKind), language-detector result/confidence
// (needs a benchmarked library choice per §7.1's own requirement, not
// picked without one — see plan 049's own scope note), or any
// violation/sender-context signal (needs live group/user state this
// pure text-only function doesn't have).
type Features struct {
	Scripts          ScriptCounts
	RuneCount        int
	LengthBucket     LengthBucket
	EmojiCount       int
	QuestionMarks    int
	ExclamationMarks int
	URLCount         int
	MentionCount     int
	HashtagCount     int
	// HourOfWeek is 0-167 (day*24 + hour, UTC) — set by ExtractHourOfWeek,
	// not ExtractFeatures itself, since it needs a time.Time the message
	// text alone doesn't carry.
	HourOfWeek int
}

// ExtractFeatures computes every text-derived feature dimension in
// Features (all but HourOfWeek — see ExtractHourOfWeek) from a single
// pass over text's runes.
func ExtractFeatures(text string) Features {
	f := Features{}
	runes := []rune(text)
	f.RuneCount = len(runes)
	f.LengthBucket = lengthBucket(f.RuneCount)

	inURL := false
	for i, r := range runes {
		switch {
		case unicode.Is(unicode.Arabic, r):
			f.Scripts.Persian++
		case unicode.Is(unicode.Latin, r):
			f.Scripts.Latin++
		case unicode.Is(unicode.Cyrillic, r):
			f.Scripts.Cyrillic++
		case unicode.IsLetter(r):
			f.Scripts.Other++
		}

		if unicode.Is(emojiRanges, r) {
			f.EmojiCount++
		}

		switch r {
		case '?', '؟':
			f.QuestionMarks++
		case '!':
			f.ExclamationMarks++
		case '@':
			f.MentionCount++
		case '#':
			f.HashtagCount++
		}

		// URL count: a bounded scan for "http://"/"https://" occurrences,
		// not a real URL parser — §7.1 only wants a count, not extracted
		// values (message-analyzer/rules's own LinkRule already owns real
		// URL/domain parsing for its own, different purpose).
		if !inURL && startsWithScheme(runes[i:]) {
			f.URLCount++
			inURL = true
		} else if inURL && (r == ' ' || r == '\n' || r == '\t') {
			inURL = false
		}
	}

	return f
}

func startsWithScheme(runes []rune) bool {
	for _, scheme := range []string{"http://", "https://"} {
		s := []rune(scheme)
		if len(runes) < len(s) {
			continue
		}
		match := true
		for i, r := range s {
			if runes[i] != r {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func lengthBucket(runeCount int) LengthBucket {
	switch {
	case runeCount <= shortMaxRunes:
		return LengthShort
	case runeCount <= mediumMaxRunes:
		return LengthMedium
	default:
		return LengthLong
	}
}

// hoursPerWeek bounds ExtractHourOfWeek's result to [0, 167].
const hoursPerWeek = 7 * 24

// ExtractHourOfWeek buckets t (interpreted in UTC, matching every other
// timestamp this project stores) into 0-167 (day-of-week*24 + hour) — a
// pure function of t alone, kept separate from ExtractFeatures since it
// needs a time.Time the message text doesn't carry. Weekday runs
// Sunday(0)..Saturday(6), matching time.Weekday's own numbering.
func ExtractHourOfWeek(t time.Time) int {
	u := t.UTC()
	return (int(u.Weekday())*24 + u.Hour()) % hoursPerWeek
}

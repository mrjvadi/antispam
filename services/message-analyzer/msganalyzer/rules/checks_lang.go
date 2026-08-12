// Lock & advanced-settings expansion (2026-07-28): content-classification
// locks closing the granularity gap against Rose and DigiAnti's reference
// panels (see project memory reference_rose_bot_docs.md /
// reference_digianti_panel_screenshots.md). Split into its own file per
// this project's file-organization convention — checks.go stays the
// original rule set, this one is everything script/character-class-based.
package rules

import (
	"context"
	"fmt"
	"unicode"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// reviewOnlyConfidence (phase 3K, prog.md §45) marks every rule in this
// file as "medium confidence" — heuristic/pattern-based text
// classification with real false-positive risk, never battle-tested in
// production — so their findings are held in the Review Queue for admin
// approval instead of driving an automatic action. Every rule in
// checks.go (profanity exact-wordlist match, structural counts) leaves
// Confidence nil and keeps auto-acting exactly as before.
var reviewOnlyConfidence = 0.5

func floatPtr(f float64) *float64 { return &f }

// ── CyrillicRule ─────────────────────────────────────────────────────────────

type CyrillicRule struct{}

func (r CyrillicRule) Name() string                       { return "cyrillic_text" }
func (r CyrillicRule) Version() string                    { return "v1" }
func (r CyrillicRule) Priority() int                      { return 30 }
func (r CyrillicRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockCyrillic }

func (r CyrillicRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	for _, rn := range pctx.Normalized {
		if unicode.Is(unicode.Cyrillic, rn) {
			return RuleResult{Violations: []models.Violation{{Type: models.ViolationCyrillic, Detail: "cyrillic script detected", Severity: 1, Confidence: floatPtr(reviewOnlyConfidence), PolicyKey: "content.script.cyrillic"}}}, nil
		}
	}
	return RuleResult{}, nil
}

// ── EnglishTextRule / PersianTextRule ─────────────────────────────────────────
// Persian has no dedicated Unicode script property — it shares the Arabic
// script block, so unicode.Arabic is the practical proxy (the same one
// every Persian-facing text classifier uses). scriptClassifyMinLetters
// keeps short strings (a single word, a username) from tripping either
// rule — only a message with enough letters to actually be "written in"
// one script or the other counts.

const scriptClassifyMinLetters = 4

func classifyScript(text string) (latin, arabic int) {
	for _, rn := range text {
		switch {
		case unicode.Is(unicode.Latin, rn):
			latin++
		case unicode.Is(unicode.Arabic, rn):
			arabic++
		}
	}
	return
}

type EnglishTextRule struct{}

func (r EnglishTextRule) Name() string                       { return "english_text" }
func (r EnglishTextRule) Version() string                    { return "v1" }
func (r EnglishTextRule) Priority() int                      { return 30 }
func (r EnglishTextRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockEnglishText }

func (r EnglishTextRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	latin, arabic := classifyScript(pctx.Normalized)
	if latin >= scriptClassifyMinLetters && latin > arabic {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationEnglishText, Detail: "latin-script text", Severity: 1, Confidence: floatPtr(reviewOnlyConfidence), PolicyKey: "content.script.english"}}}, nil
	}
	return RuleResult{}, nil
}

type PersianTextRule struct{}

func (r PersianTextRule) Name() string                       { return "persian_text" }
func (r PersianTextRule) Version() string                    { return "v1" }
func (r PersianTextRule) Priority() int                      { return 30 }
func (r PersianTextRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockPersianText }

func (r PersianTextRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	latin, arabic := classifyScript(pctx.Normalized)
	if arabic >= scriptClassifyMinLetters && arabic > latin {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationPersianText, Detail: "arabic/persian-script text", Severity: 1, Confidence: floatPtr(reviewOnlyConfidence), PolicyKey: "content.script.persian"}}}, nil
	}
	return RuleResult{}, nil
}

// ── ZalgoRule ──────────────────────────────────────────────────────────────
// "Zalgo"/glitch text stacks combining diacritical marks (Unicode category
// Mn) far beyond normal usage — a handful is normal (Persian/Arabic
// diacritics, accented Latin), zalgoMinCombiningMarks is set well above
// that to avoid false positives on legitimate text.

const zalgoMinCombiningMarks = 6

type ZalgoRule struct{}

func (r ZalgoRule) Name() string                       { return "zalgo_text" }
func (r ZalgoRule) Version() string                    { return "v1" }
func (r ZalgoRule) Priority() int                      { return 30 }
func (r ZalgoRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockZalgo }

func (r ZalgoRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	combining := 0
	for _, rn := range pctx.Normalized {
		if unicode.Is(unicode.Mn, rn) {
			combining++
		}
	}
	if combining >= zalgoMinCombiningMarks {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationZalgo, Detail: fmt.Sprintf("%d combining marks", combining), Severity: 1, Confidence: floatPtr(reviewOnlyConfidence), PolicyKey: "content.script.zalgo"}}}, nil
	}
	return RuleResult{}, nil
}

// ── EmojiRule ──────────────────────────────────────────────────────────────
// emojiRanges is a hand-picked approximation (the main pictograph/symbol/
// flag blocks) rather than a complete emoji property table — good enough
// to catch emoji-flooded messages without pulling in a Unicode-emoji dep.

var emojiRanges = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x2600, Hi: 0x27BF, Stride: 1}, // misc symbols & dingbats
	},
	R32: []unicode.Range32{
		{Lo: 0x1F1E6, Hi: 0x1F1FF, Stride: 1}, // regional indicators (flag emoji)
		{Lo: 0x1F300, Hi: 0x1FAFF, Stride: 1}, // misc symbols/pictographs through extended-A
	},
}

const emojiCountThreshold = 5

type EmojiRule struct{}

func (r EmojiRule) Name() string                       { return "excess_emoji" }
func (r EmojiRule) Version() string                    { return "v1" }
func (r EmojiRule) Priority() int                      { return 30 }
func (r EmojiRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockEmoji }

func (r EmojiRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	count := 0
	for _, rn := range pctx.Normalized {
		if unicode.Is(emojiRanges, rn) {
			count++
		}
	}
	if count >= emojiCountThreshold {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationEmoji, Detail: fmt.Sprintf("%d emoji", count), Severity: 1, Confidence: floatPtr(reviewOnlyConfidence), PolicyKey: "content.emoji_excess"}}}, nil
	}
	return RuleResult{}, nil
}

// ── MentionRule ────────────────────────────────────────────────────────────
// Independent from HashtagRule's existing hashtag+mention threshold count
// (a spam-volume signal) — this is a stricter "no @mentions at all" lock,
// gated by its own toggle so a group can opt into either, both, or neither.

type MentionRule struct{}

func (r MentionRule) Name() string                       { return "mention_spam" }
func (r MentionRule) Version() string                    { return "v1" }
func (r MentionRule) Priority() int                      { return 30 }
func (r MentionRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockMention }

func (r MentionRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	for _, e := range pctx.Event.Entities {
		if e.Type == "mention" || e.Type == "text_mention" {
			return RuleResult{Violations: []models.Violation{{Type: models.ViolationMention, Detail: "username mention", Severity: 1, Confidence: floatPtr(reviewOnlyConfidence), PolicyKey: "content.mention_spam"}}}, nil
		}
	}
	return RuleResult{}, nil
}

// ── DuplicateMessageRule ───────────────────────────────────────────────────
// پیام تکراری: the same user reposting the same text within one group —
// DuplicateCount is precomputed by the analyzer (RecordUserGroupHash),
// same shape as FloodCount/CrossGroupCount for every other I/O-backed rule.

type DuplicateMessageRule struct{}

func (r DuplicateMessageRule) Name() string    { return "duplicate_in_group" }
func (r DuplicateMessageRule) Version() string { return "v1" }
func (r DuplicateMessageRule) Priority() int   { return 20 }
func (r DuplicateMessageRule) Applies(pctx *PipelineContext) bool {
	return pctx.Settings.BlockDuplicateMsg
}

func (r DuplicateMessageRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	if pctx.DuplicateCount > 1 {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationDuplicate, Detail: fmt.Sprintf("posted %d times", pctx.DuplicateCount), Severity: 1, PolicyKey: "content.duplicate"}}}, nil
	}
	return RuleResult{}, nil
}

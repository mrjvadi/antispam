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
	"slices"
	"unicode"
	"unicode/utf16"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// entityText extracts an entity's substring from text (plan 089 Phase 2,
// backs MentionRule's AllowedUsernames check). Telegram's own Offset/Length
// are UTF-16 code-unit counts, not byte or rune offsets — Go strings are
// UTF-8, so this must round-trip through utf16.Encode/Decode rather than a
// plain byte or rune slice, or any entity past the first non-BMP character
// (e.g. most emoji) in the message would misalign. Returns "" for an
// out-of-range offset/length rather than panicking — a malformed or
// mismatched entity must never crash the pipeline.
func entityText(text string, e models.MessageEntity) string {
	units := utf16.Encode([]rune(text))
	if e.Offset < 0 || e.Length < 0 || e.Offset+e.Length > len(units) {
		return ""
	}
	return string(utf16.Decode(units[e.Offset : e.Offset+e.Length]))
}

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
		if e.Type != "mention" && e.Type != "text_mention" {
			continue
		}
		// AllowedUsernames (plan 089 Phase 2, یوزرنیم مجاز): only a plain
		// "mention" entity has an @username substring to check — a
		// text_mention (linking a user with no public username) has
		// nothing to whitelist against and always violates.
		if e.Type == "mention" && slices.Contains(pctx.Settings.AllowedUsernames, entityText(pctx.Event.Text, e)) {
			continue
		}
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationMention, Detail: "username mention", Severity: 1, Confidence: floatPtr(reviewOnlyConfidence), PolicyKey: "content.mention_spam"}}}, nil
	}
	return RuleResult{}, nil
}

// ── PlainTextRule / NumbersRule / CodeRule / BoldRule / ItalicRule ─────────
// Plan 089 Phase 2 (2026-08-16, DigiAnti lock-parity batch): متن، اعداد،
// کد، بولد، ایتالیک. Same shape as MentionRule — no per-word heuristic,
// so (unlike the language-classification rules above) these don't set
// Confidence and don't route through the Review Queue; a phone_number/
// code/bold/italic entity is a deterministic fact Telegram itself already
// classified, not a guess.

// PlainTextRule (متن) is deliberately the blunt instrument its DigiAnti
// name implies: "does this message carry text at all" — not a language or
// formatting classification (those are their own separate locks/rules
// above and below). A group using this lock is opting into text-free
// (media/command-only) operation.
type PlainTextRule struct{}

func (r PlainTextRule) Name() string                       { return "plain_text" }
func (r PlainTextRule) Version() string                    { return "v1" }
func (r PlainTextRule) Priority() int                      { return 30 }
func (r PlainTextRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockPlainText }

func (r PlainTextRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	if pctx.Event.Text != "" {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationPlainText, Detail: "plain text message", Severity: 1, PolicyKey: "content.plain_text"}}}, nil
	}
	return RuleResult{}, nil
}

// entityTypeRule is the shared Evaluate body for the four entity-presence
// rules below — each differs only in which Telegram entity type(s) it
// looks for and which ViolationType/PolicyKey it reports.
func entityTypeRule(pctx *PipelineContext, vType models.ViolationType, policyKey string, types ...string) RuleResult {
	for _, e := range pctx.Event.Entities {
		if slices.Contains(types, e.Type) {
			return RuleResult{Violations: []models.Violation{{Type: vType, Detail: e.Type, Severity: 1, PolicyKey: models.PolicyKey(policyKey)}}}
		}
	}
	return RuleResult{}
}

type NumbersRule struct{}

func (r NumbersRule) Name() string                       { return "numbers" }
func (r NumbersRule) Version() string                    { return "v1" }
func (r NumbersRule) Priority() int                      { return 30 }
func (r NumbersRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockNumbers }
func (r NumbersRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	return entityTypeRule(pctx, models.ViolationNumbers, "content.numbers", "phone_number"), nil
}

type CodeRule struct{}

func (r CodeRule) Name() string                       { return "code_format" }
func (r CodeRule) Version() string                    { return "v1" }
func (r CodeRule) Priority() int                      { return 30 }
func (r CodeRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockCode }
func (r CodeRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	return entityTypeRule(pctx, models.ViolationCode, "content.code", "code", "pre"), nil
}

type BoldRule struct{}

func (r BoldRule) Name() string                       { return "bold_format" }
func (r BoldRule) Version() string                    { return "v1" }
func (r BoldRule) Priority() int                      { return 30 }
func (r BoldRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockBold }
func (r BoldRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	return entityTypeRule(pctx, models.ViolationBold, "content.bold", "bold"), nil
}

type ItalicRule struct{}

func (r ItalicRule) Name() string                       { return "italic_format" }
func (r ItalicRule) Version() string                    { return "v1" }
func (r ItalicRule) Priority() int                      { return 30 }
func (r ItalicRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockItalic }
func (r ItalicRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	return entityTypeRule(pctx, models.ViolationItalic, "content.italic", "italic"), nil
}

// HyperlinkRule (هایپرلینک, 2026-08-29 explicit user request) — same
// entity-presence shape as Bold/Italic/Code above, but for text_link: a
// markdown-style masked link where the visible text hides the actual
// URL. Deliberately independent of LinkRule/«قفل لینک» — see
// groupsettings.Settings.BlockHyperlink's own doc comment for why an
// admin might want this on while plain link text stays allowed (or vice
// versa).
type HyperlinkRule struct{}

func (r HyperlinkRule) Name() string                       { return "hyperlink_format" }
func (r HyperlinkRule) Version() string                    { return "v1" }
func (r HyperlinkRule) Priority() int                      { return 30 }
func (r HyperlinkRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockHyperlink }
func (r HyperlinkRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	return entityTypeRule(pctx, models.ViolationHyperlink, "content.hyperlink", "text_link"), nil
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

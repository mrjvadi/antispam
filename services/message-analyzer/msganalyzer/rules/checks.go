package rules

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/mrjvadi/antispamV2/shared/models"
)

var (
	linkRe = regexp.MustCompile(`(?i)(https?://[^\s]+|[\w\-]+\.(?:com|net|org|io|me|ru|xyz|top|vip|site|online)[^\s]*)`)
)

// ── LongTextRule ───────────────────────────────────────────────────────────

type LongTextRule struct{ Threshold int }

func (r LongTextRule) Name() string                  { return "long_text" }
func (r LongTextRule) Version() string               { return "v1" }
func (r LongTextRule) Priority() int                 { return 30 }
func (r LongTextRule) Applies(*PipelineContext) bool { return true }

func (r LongTextRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	// MaxTextLength generalizes this rule's constructor-supplied system
	// default to a per-group override (prog.md-style resolved-threshold
	// pattern already used for MaxLinks/MaxHashtags) — 0 means "no
	// per-group override set", so fall back to r.Threshold.
	limit := r.Threshold
	if pctx.MaxTextLength > 0 {
		limit = pctx.MaxTextLength
	}
	if len([]rune(pctx.Normalized)) > limit {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationLongText, Detail: "text too long", Severity: 1}}}, nil
	}
	return RuleResult{}, nil
}

// ── LinkRule ───────────────────────────────────────────────────────────────

type LinkRule struct{}

func (r LinkRule) Name() string                  { return "link_spam" }
func (r LinkRule) Version() string               { return "v1" }
func (r LinkRule) Priority() int                 { return 20 }
func (r LinkRule) Applies(*PipelineContext) bool { return true }

func (r LinkRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	count := 0
	for _, e := range pctx.Event.Entities {
		if e.Type == "url" || e.Type == "text_link" {
			count++
		}
	}
	if count == 0 {
		count = len(linkRe.FindAllString(pctx.Normalized, -1))
	}
	if count > pctx.MaxLinks {
		domains := ExtractDomains(pctx.Normalized)
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationLink, Detail: strings.Join(domains, ","), Severity: 2}}}, nil
	}
	return RuleResult{}, nil
}

// ExtractDomains returns every unique hostname found in text — used by
// LinkRule and (exported for) the analyzer's domain-signature fingerprint
// (prog.md §33).
func ExtractDomains(text string) []string {
	matches := linkRe.FindAllString(text, 10)
	seen := map[string]struct{}{}
	var out []string
	for _, m := range matches {
		if u, err := url.Parse(strings.TrimSpace(m)); err == nil && u.Host != "" {
			h := u.Hostname()
			if _, ok := seen[h]; !ok {
				seen[h] = struct{}{}
				out = append(out, h)
			}
		}
	}
	return out
}

// ── HashtagRule ────────────────────────────────────────────────────────────

type HashtagRule struct{}

func (r HashtagRule) Name() string                  { return "hashtag_spam" }
func (r HashtagRule) Version() string               { return "v1" }
func (r HashtagRule) Priority() int                 { return 30 }
func (r HashtagRule) Applies(*PipelineContext) bool { return true }

func (r HashtagRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	count := 0
	for _, e := range pctx.Event.Entities {
		if e.Type == "hashtag" || e.Type == "mention" {
			count++
		}
	}
	if count > pctx.MaxHashtags {
		return RuleResult{Violations: []models.Violation{{
			Type: models.ViolationHashtag, Detail: fmt.Sprintf("%d tags/hashtags", count), Severity: 1,
		}}}, nil
	}
	return RuleResult{}, nil
}

// ── ForwardedRule ──────────────────────────────────────────────────────────
// Applies absorbs the per-group BlockForwarded gate — no ad-hoc "if" needed
// at the call site.

type ForwardedRule struct{}

func (r ForwardedRule) Name() string                       { return "forwarded" }
func (r ForwardedRule) Version() string                    { return "v1" }
func (r ForwardedRule) Priority() int                      { return 30 }
func (r ForwardedRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockForwarded }

func (r ForwardedRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	if pctx.Event.IsForwarded {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationForwarded, Detail: "forwarded message", Severity: 1, PolicyKey: "forward.any"}}}, nil
	}
	return RuleResult{}, nil
}

// ── InlineBotRule ──────────────────────────────────────────────────────────

type InlineBotRule struct{}

func (r InlineBotRule) Name() string                       { return "inline_bot" }
func (r InlineBotRule) Version() string                    { return "v1" }
func (r InlineBotRule) Priority() int                      { return 30 }
func (r InlineBotRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockInlineBots }

func (r InlineBotRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	if pctx.Event.IsInlineBot {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationInlineBot, Detail: "sent via inline bot", Severity: 1, PolicyKey: "content.inline_bot"}}}, nil
	}
	return RuleResult{}, nil
}

// ── ProfanityRule ──────────────────────────────────────────────────────────

type ProfanityRule struct{}

func (r ProfanityRule) Name() string                       { return "profanity" }
func (r ProfanityRule) Version() string                    { return "v1" }
func (r ProfanityRule) Priority() int                      { return 30 }
func (r ProfanityRule) Applies(pctx *PipelineContext) bool { return len(pctx.Profanity) > 0 }

func (r ProfanityRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	words := strings.FieldsFunc(pctx.Normalized, func(rn rune) bool { return !unicode.IsLetter(rn) && !unicode.IsDigit(rn) })
	var found []string
	seen := map[string]struct{}{}
	for _, w := range words {
		if _, bad := pctx.Profanity[w]; bad {
			if _, already := seen[w]; !already {
				found = append(found, w)
				seen[w] = struct{}{}
			}
		}
	}
	if len(found) > 0 {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationProfanity, Detail: strings.Join(found, ","), Severity: 1}}}, nil
	}
	return RuleResult{}, nil
}

// ── FloodRule ──────────────────────────────────────────────────────────────
// FloodCount is fetched by the analyzer (Redis IncrFlood) before Run —
// Evaluate itself does no I/O.

type FloodRule struct{}

func (r FloodRule) Name() string                  { return "flood" }
func (r FloodRule) Version() string               { return "v1" }
func (r FloodRule) Priority() int                 { return 20 }
func (r FloodRule) Applies(*PipelineContext) bool { return true }

func (r FloodRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	if pctx.FloodCount > int64(pctx.FloodMax) {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationFlood, Detail: fmt.Sprintf("%d msgs", pctx.FloodCount), Severity: 2}}}, nil
	}
	return RuleResult{}, nil
}

// ── CrossGroupRule ─────────────────────────────────────────────────────────
// Highest priority (runs first): a hit here already resolves to the
// strongest possible action (global ban), so it's marked Definitive to
// short-circuit lower-value cosmetic rules (prog.md §16's own example).

type CrossGroupRule struct{}

func (r CrossGroupRule) Name() string                       { return "cross_group_spam" }
func (r CrossGroupRule) Version() string                    { return "v1" }
func (r CrossGroupRule) Priority() int                      { return 10 }
func (r CrossGroupRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.CrossGroupEnabled }

func (r CrossGroupRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	if pctx.CrossGroupCount > int64(pctx.CrossGroupThreshold) {
		return RuleResult{
			Violations: []models.Violation{{
				Type:     models.ViolationCrossGroup,
				Detail:   fmt.Sprintf("%d groups: %v", pctx.CrossGroupCount, pctx.CrossGroupGroups),
				Severity: 3,
			}},
			Definitive: true,
		}, nil
	}
	return RuleResult{}, nil
}

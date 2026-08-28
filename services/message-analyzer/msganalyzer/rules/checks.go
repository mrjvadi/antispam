package rules

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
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
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationLongText, Detail: "text too long", Severity: 1, PolicyKey: "content.long_text"}}}, nil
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
	// Per-topic override (2026-08-18, explicit user request — e.g. a
	// group where every topic blocks links except one dedicated promotion
	// topic). /panel's "link" toggle is itself bool-shaped even though the
	// underlying field is a threshold (MaxLinksAllowed == 0 means "block
	// every link"), so EffectiveLock's bool semantics fit directly: an
	// override reversing the group's own stance either forces every link
	// blocked in this topic, or lifts the limit entirely for it, rather
	// than landing on some arbitrary in-between count neither admin asked
	// for.
	maxLinks := pctx.MaxLinks
	groupBlocksAllLinks := pctx.Settings.MaxLinksAllowed != nil && *pctx.Settings.MaxLinksAllowed == 0
	topicBlocksAllLinks := pctx.Settings.EffectiveLock(pctx.Event.MessageThreadID, "link", groupBlocksAllLinks)
	switch {
	case topicBlocksAllLinks && !groupBlocksAllLinks:
		maxLinks = 0
	case !topicBlocksAllLinks && groupBlocksAllLinks:
		maxLinks = math.MaxInt32
	}
	if count > maxLinks {
		domains := ExtractDomains(pctx.Normalized)
		// AllowedDomains (2026-08-25, "این ها رو میتونی وایت لیست کنی؟"):
		// a message whose links all resolve to whitelisted domains passes
		// through untouched, same short-circuit shape as
		// AllowedForwardSources on ForwardedRule.
		if len(domains) > 0 && allDomainsAllowed(domains, pctx.Settings.AllowedDomains) {
			return RuleResult{}, nil
		}
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationLink, Detail: strings.Join(domains, ","), Severity: 2, PolicyKey: "content.link"}}}, nil
	}
	return RuleResult{}, nil
}

// allDomainsAllowed reports whether every domain in found is covered by
// allowed — either an exact match or a subdomain of an allowed entry (so
// whitelisting "example.com" also covers "shop.example.com").
func allDomainsAllowed(found, allowed []string) bool {
	for _, d := range found {
		ok := false
		for _, a := range allowed {
			if d == a || strings.HasSuffix(d, "."+a) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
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
			Type: models.ViolationHashtag, Detail: fmt.Sprintf("%d tags/hashtags", count), Severity: 1, PolicyKey: "content.hashtag",
		}}}, nil
	}
	return RuleResult{}, nil
}

// ── ForwardedRule ──────────────────────────────────────────────────────────
// Applies absorbs the per-group BlockForwarded gate — no ad-hoc "if" needed
// at the call site.

type ForwardedRule struct{}

func (r ForwardedRule) Name() string    { return "forwarded" }
func (r ForwardedRule) Version() string { return "v1" }
func (r ForwardedRule) Priority() int   { return 30 }

// Applies also honors a per-topic override (2026-08-18, explicit user
// request — e.g. a group where every topic blocks forwards except one
// dedicated promotion topic) — see groupsettings.Settings.EffectiveLock.
func (r ForwardedRule) Applies(pctx *PipelineContext) bool {
	return pctx.Settings.EffectiveLock(pctx.Event.MessageThreadID, "fwd", pctx.Settings.BlockForwarded)
}

func (r ForwardedRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	// AllowedForwardSources (plan 089 Phase 2, فوروارد مجاز): a
	// channel-origin forward from a whitelisted source passes through
	// untouched, same short-circuit shape as an exempt user. Checked
	// BEFORE ForwardLockMode below — an allowlisted source stays exempt no
	// matter which mode the lock is narrowed to, exactly as it did before
	// ForwardLockMode existed.
	if pctx.Event.IsForwarded && pctx.Event.ForwardSource != "" &&
		slices.Contains(pctx.Settings.AllowedForwardSources, pctx.Event.ForwardSource) {
		return RuleResult{}, nil
	}
	if pctx.Event.IsForwarded && forwardLockModeMatches(pctx.Settings.ForwardLockMode, pctx.Event.ForwardOriginType) {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationForwarded, Detail: "forwarded message", Severity: 1, PolicyKey: "forward.any"}}}, nil
	}
	return RuleResult{}, nil
}

// forwardLockModeMatches decides whether a forward whose real origin type
// is originType counts as a violation under mode (groupsettings.Settings.
// ForwardLockMode's stored value: ""/"all"/"channel"/"user").
//
// ""/"all" matches every origin — today's exact behavior, and critically
// the value every group had before this field existed (a Go zero-value
// string decodes from a document that never wrote this key at all), so a
// group that turned «قفل فوروارد» on before the mode picker shipped keeps
// blocking every forward exactly as before, never silently narrowing to a
// mode nobody chose.
//
// "channel" matches only Telegram's "channel" origin type (a genuine
// channel post forwarded in).
//
// "user" matches "user" AND "hidden_user" — a forward-privacy user
// (Telegram's "hidden_user" origin, shown as "Anonymous forward" with no
// linked account) is still a real person forwarding a message, just
// anonymous from the sender's perspective; "فوروارد از کاربر" reads
// naturally as covering both.
//
// Telegram's fourth real origin type, "chat" (MessageOriginChat — a
// message originally posted anonymously ON BEHALF OF a group/chat, e.g. an
// admin's "send as group" post, then forwarded elsewhere), deliberately
// matches neither "channel" nor "user": it is not a channel post, and
// there is no identifiable person behind it either, so narrowing to
// either named mode should not silently start covering a materially
// different kind of origin the admin never picked. It only counts as a
// violation under "all" (the default) — unchanged from today's behavior
// for that origin.
//
// An empty originType (IsForwarded true but the origin couldn't be
// parsed — e.g. a legacy forward_date-only forward with no forward_origin
// object at all) is treated the same as "chat": caught by "all", not by
// either narrow mode, since it can't be confirmed to actually match the
// admin's chosen category.
func forwardLockModeMatches(mode, originType string) bool {
	switch mode {
	case "channel":
		return originType == "channel"
	case "user":
		return originType == "user" || originType == "hidden_user"
	default: // "", "all", or any unrecognized future value
		return true
	}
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

func (r ProfanityRule) Name() string    { return "profanity" }
func (r ProfanityRule) Version() string { return "v1" }
func (r ProfanityRule) Priority() int   { return 30 }

// Applies gated on Settings.BlockProfanity too, not just a loaded word list
// (plan 089 Phase 0, found 2026-08-16): this rule ran unconditionally
// whenever the embedded word lists loaded — which is always, since plan 088
// — with no groupsettings field and no /panel toggle, so an admin could
// never see it was on or turn it off.
func (r ProfanityRule) Applies(pctx *PipelineContext) bool {
	return pctx.Settings.ProfanityEnabled() && len(pctx.Profanity) > 0
}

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
		return RuleResult{Violations: []models.Violation{{PolicyKey: "content.profanity", Type: models.ViolationProfanity, Detail: strings.Join(found, ","), Severity: 1}}}, nil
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
		return RuleResult{Violations: []models.Violation{{PolicyKey: "content.flood", Type: models.ViolationFlood, Detail: fmt.Sprintf("%d msgs", pctx.FloodCount), Severity: 2}}}, nil
	}
	return RuleResult{}, nil
}

// ── CrossGroupRule ─────────────────────────────────────────────────────────
// DETECTION ONLY — this rule deliberately takes no action of its own.
//
// Until 2026-08-18 it returned Severity 3 (which BuildActionsFromViolations
// maps to an unconditional ActionGlobalBan across every group the bot
// serves) plus Definitive:true. That was wrong in both directions, and the
// user's own diagnosis is the clearest statement of why: "این فقط ی سیستم
// تشخیص هست... مثلا ی کاربر میاد داخل چندتا گروه ی تبلیغ رو میفرسته ولی
// چت های مفید هم داره شاید میخواد ی چیزی رو اطلاع رسانی کنه ولی ی کاربر
// فقط تبلیغات میفرسته". The same text appearing in N groups is a fact
// about a message, not a verdict about a person — a member announcing
// something across the groups they belong to is indistinguishable here
// from an advertising bot, and only the ratio of ads to ordinary
// conversation separates them. That judgement now lives in the Tabchi
// detector (shared/pgstore/tabchi.go), which consumes this rule's
// violation as one input among several and is itself still only
// observation: enforcement requires a group to opt in via
// Settings.BlockTabchi.
//
// Severity 0 is what makes this inert: BuildActionsFromViolations scans
// for the strongest violation with a strict `v.Severity > maxSev` starting
// at 0, so a Severity-0 violation never becomes "worst" and produces no
// ActionRequest at all. The violation is still returned, so it is still
// archived as evidence and still emitted as a BehaviorSignalEvent — the
// detection half is fully intact. Definitive is likewise dropped: a rule
// that no longer decides anything must not suppress the rules that do.

type CrossGroupRule struct{}

func (r CrossGroupRule) Name() string                       { return "cross_group_spam" }
func (r CrossGroupRule) Version() string                    { return "v2" }
func (r CrossGroupRule) Priority() int                      { return 10 }
func (r CrossGroupRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.CrossGroupEnabled }

func (r CrossGroupRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	if pctx.CrossGroupCount > int64(pctx.CrossGroupThreshold) {
		return RuleResult{
			Violations: []models.Violation{{
				Type:     models.ViolationCrossGroup,
				Detail:   fmt.Sprintf("%d groups: %v", pctx.CrossGroupCount, pctx.CrossGroupGroups),
				Severity: 0, // observation only — see this rule's own doc comment
			}},
		}, nil
	}
	return RuleResult{}, nil
}

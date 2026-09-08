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

// ── ShortTextRule ──────────────────────────────────────────────────────────

// ShortTextRule is LongTextRule's mirror image (2026-09-03) — DigiAnti's
// «قفل طول متن» screen has both a maximum and a minimum, this project only
// ever had the maximum. Deliberately built as a second Rule in the same
// file, with the same shape, rather than folded into LongTextRule: the two
// produce different ViolationTypes/PolicyKeys, so an admin can give
// "too long" and "too short" different actions, exactly as every other
// pair of independent locks in this engine can.
//
// Two differences from LongTextRule, both intentional:
//
//   - There is NO constructor-supplied system default. Applies() returns
//     false unless the group set a positive MinTextLength, so this check is
//     off for every group until an admin turns it on — this project's
//     standing "new behavior is opt-in" rule.
//   - An empty Normalized (a photo, a sticker, a metadata-only event — see
//     buildPipelineContext's own early return for these) is never a
//     violation. A minimum length is about what someone TYPED; treating a
//     zero-length caption as "too short" would delete every media message
//     in the group the moment the setting was enabled.
type ShortTextRule struct{}

func (r ShortTextRule) Name() string    { return "short_text" }
func (r ShortTextRule) Version() string { return "v1" }
func (r ShortTextRule) Priority() int   { return 30 }
func (r ShortTextRule) Applies(pctx *PipelineContext) bool {
	return pctx.MinTextLength > 0 && pctx.Normalized != ""
}

func (r ShortTextRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	if len([]rune(pctx.Normalized)) < pctx.MinTextLength {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationShortText, Detail: "text too short", Severity: 1, PolicyKey: "content.short_text"}}}, nil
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
// True whenever ANY of the three independent forward locks (see Evaluate)
// is effectively on for this topic, since Applies alone can't yet know
// which origin type a given message actually has.
func (r ForwardedRule) Applies(pctx *PipelineContext) bool {
	s := pctx.Settings
	topic := pctx.Event.MessageThreadID
	return s.EffectiveLock(topic, "fwd", s.BlockForwarded) ||
		s.EffectiveLock(topic, "fwd_channel", s.BlockForwardedChannel) ||
		s.EffectiveLock(topic, "fwd_user", s.BlockForwardedUser)
}

// Evaluate checks three independent, ordinary policy-driven locks — a
// 2026-08-29 redesign replacing the same day's first attempt
// (groupsettings.Settings.ForwardLockMode, one shared string picking
// among "all"/"channel"/"user" with one shared enforcement action).
// Direct user correction: "قفل فوروارد باید مثل policies باشه... اگه
// کاربر رو زد میتونه اکشن جدا از کانال بهش بده" — «فوروارد از کانال» and
// «فوروارد از کاربر» must be independently enabled AND independently
// actioned (delete vs. mute vs. ...), which a single mode string with one
// PolicyKey can never express. So now there are three real PolicyKeys:
//
//   - "forward.any" (toggle "fwd", «همه») — unchanged from this lock's
//     original, only-ever-existing-until-today behavior: on means every
//     forward, any origin, is a violation. Checked first and wins outright
//     when on, regardless of the other two — "همه" is the deliberate
//     all-encompassing convenience the user described, not one option
//     among three equal ones.
//   - "forward.channel" (toggle "fwd_channel") — only a Telegram "channel"
//     origin.
//   - "forward.user" (toggle "fwd_user") — a "user" OR "hidden_user"
//     origin. hidden_user (Telegram's forward-privacy origin, shown as
//     "Anonymous forward") counts as "user": a forward-privacy sender is
//     still a real person forwarding, just anonymous to the recipient.
//
// Telegram's fourth real origin, "chat" (MessageOriginChat — an admin's
// "send as group" post, forwarded elsewhere), and an unparseable/empty
// origin (a legacy forward_date-only forward with no forward_origin
// object) match neither named lock — only "همه" catches them, same as
// before this redesign.
func (r ForwardedRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	if !pctx.Event.IsForwarded {
		return RuleResult{}, nil
	}
	// AllowedForwardSources (plan 089 Phase 2, فوروارد مجاز): a
	// channel-origin forward from a whitelisted source passes through
	// untouched, same short-circuit shape as an exempt user. Checked
	// BEFORE any of the three locks below — an allowlisted source stays
	// exempt from all of them, exactly as it did before this field
	// existed.
	if pctx.Event.ForwardSource != "" && slices.Contains(pctx.Settings.AllowedForwardSources, pctx.Event.ForwardSource) {
		return RuleResult{}, nil
	}

	s := pctx.Settings
	topic := pctx.Event.MessageThreadID
	origin := pctx.Event.ForwardOriginType

	if s.EffectiveLock(topic, "fwd", s.BlockForwarded) {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationForwarded, Detail: "forwarded message", Severity: 1, PolicyKey: "forward.any"}}}, nil
	}
	if origin == "channel" && s.EffectiveLock(topic, "fwd_channel", s.BlockForwardedChannel) {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationForwarded, Detail: "forwarded from channel", Severity: 1, PolicyKey: "forward.channel"}}}, nil
	}
	if (origin == "user" || origin == "hidden_user") && s.EffectiveLock(topic, "fwd_user", s.BlockForwardedUser) {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationForwarded, Detail: "forwarded from user", Severity: 1, PolicyKey: "forward.user"}}}, nil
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

// Package replay implements the read-only half of command-engine plan
// Phase 5 ("simulation + learning integration", shimmying-rolling-pillow.md):
// "if lock X had been on for the last 30 days, how many messages would
// this have affected". It is pure, read-only, and has zero call sites —
// no command, panel screen, or button invokes it yet; it exists so a
// future learning-worker recommendation ("turning on lock X would catch
// N more messages") has a real function to call, once that wiring is a
// deliberate, separate change.
//
// # Why this only covers 16 of the ~46 catalogued locks, and even those
// only as a lower bound
//
// message_archive (shared/mongostore, see its ArchiveMessage/
// ArchivedMessageQuery doc comments) only ever stores a message that
// ALREADY tripped at least one Rule Engine violation under whatever
// settings were active when it arrived — mongostore's own package doc
// comment says it plainly: "an evidence archive for flagged content —
// never clean messages". A genuine "how many messages would lock X have
// matched" answer needs to see every message, including the clean ones,
// because for the overwhelming majority of locks the very reason we'd ask
// the question is that the lock is currently OFF — and for an off lock,
// services/message-analyzer/msganalyzer/rules' own Rule.Applies() gate
// (e.g. CyrillicRule.Applies returns pctx.Settings.BlockCyrillic) means
// the rule never even runs while it's off, so no Violation is ever
// produced and the message is never archived. There is no other queryable
// store of raw incoming message content anywhere in this codebase (see
// this package's sibling investigation notes in the Phase 5 report) —
// nsfw-scanner only persists evidence for media it actually flagged as
// NSFW, and dispatcher's structural media/service locks
// (config/locks/media.yaml, service.yaml) never persist anything for a
// media type they aren't currently configured to act on.
//
// The one partial exception is exactly the set this package supports:
// every enforcement:rule_engine lock in config/locks/text.yaml. Their
// Rule implementations are pure functions of (already-normalized text,
// message entities, current group settings) with no other required
// live-only input (no Redis counters, no cross-group state) — see each
// Rule's own Evaluate in services/message-analyzer/msganalyzer/rules.
// That means: for any message that WAS archived (because it tripped some
// OTHER rule, or because link/hashtag's own always-on Rule.Applies
// happened to flag it under whatever threshold was active at the time),
// this package can re-run one specific lock's real, unmodified Evaluate
// logic against that message's stored text and entities and get a
// genuine answer to "would this lock, if fully on, also have flagged
// this one".
//
// That is still only ever a LOWER BOUND on the true count, and every
// Result below says so via NeverExact/Notes: a message that would have
// matched ONLY the lock being simulated — and nothing else — was never
// archived in the first place and is invisible to this query no matter
// how the count is computed. Locks NOT in SupportedLocks (every
// structural lock, plus the rule_engine "fwd"/"inline" locks — see their
// own doc comments below) have literally zero archived signal available
// for messages that didn't also violate something else that happens to
// persist the needed fact, so this package refuses to answer for them at
// all rather than return a count that looks precise but is actually
// close to meaningless.
package replay

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer"
	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer/profanity"
	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer/rules"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
)

// ErrUnsupportedLock is returned by Simulate for any lock id not in
// SupportedLocks() — see the package doc comment for why the remaining
// ~30 locks in the catalog have no honest answer today.
var ErrUnsupportedLock = errors.New("replay: lock has no archived-message signal to replay against")

// forcedThresholdLocks are the two locks in config/locks/text.yaml whose
// underlying Rule (LinkRule/HashtagRule) does not gate on a plain
// Settings.BlockXxx bool the way every other text.yaml Rule does — it
// gates on a per-group configurable *count* threshold
// (Settings.MaxLinksAllowed/MaxHashtagsAllowed), and "lock on" means that
// threshold is 0 (block every link/hashtag; see
// services/command-handler/cmdhandler/panel.go's own link/hashtag toggle
// handlers). Simulating "if this lock had been on" therefore means
// forcing the threshold to 0 for these two specifically — using the
// group's actual (possibly nonzero, possibly system-default) threshold
// instead would simulate "the lock's current state", not "the lock on".
// Every other supported lock's Rule.Evaluate doesn't consult
// Settings.BlockXxx at all (only Applies does, which messageMatchesLock
// deliberately bypasses by calling Evaluate directly), so no equivalent
// override is needed for them.
var forcedThresholdLocks = map[string]struct{}{
	"link":    {},
	"hashtag": {},
}

// supportedLockRules maps a config/locks/text.yaml lock id to the real,
// unmodified rules.Rule that enforces it — the exact same Go value
// services/message-analyzer/msganalyzer/rules.newRegistry() registers for
// live traffic, never a reimplementation. Deliberately excludes:
//
//   - Every structural lock (config/locks/media.yaml, service.yaml, and
//     the structural entries in content.yaml): no archived signal exists
//     for these at all (see package doc comment).
//   - "fwd" and "inline" (config/locks/content.yaml, enforcement:
//     rule_engine): ForwardedRule/InlineBotRule key off
//     models.TextEvent.IsForwarded/IsInlineBot, booleans mongostore's
//     MessageArchiveDoc never persists — there is no way to reconstruct
//     them from an archived document, so these two are excluded even
//     though they are otherwise rule_engine enforcement.
var supportedLockRules = map[string]rules.Rule{
	"hashtag":    rules.HashtagRule{},
	"link":       rules.LinkRule{},
	"cyrillic":   rules.CyrillicRule{},
	"english":    rules.EnglishTextRule{},
	"persian":    rules.PersianTextRule{},
	"zalgo":      rules.ZalgoRule{},
	"emoji":      rules.EmojiRule{},
	"mention":    rules.MentionRule{},
	"profanity":  rules.ProfanityRule{},
	"plain_text": rules.PlainTextRule{},
	"numbers":    rules.NumbersRule{},
	"code":       rules.CodeRule{},
	"bold":       rules.BoldRule{},
	"italic":     rules.ItalicRule{},
	"hyperlink":  rules.HyperlinkRule{},
	"phone":      rules.PhoneRule{},
	"email":      rules.EmailRule{},
}

// SupportedLocks returns every lock id Simulate can honestly answer for,
// sorted for stable output (docs, CLI, tests).
func SupportedLocks() []string {
	ids := make([]string, 0, len(supportedLockRules))
	for id := range supportedLockRules {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// IsSupported reports whether lockID has real archived-message signal to
// replay against — see the package doc comment.
func IsSupported(lockID string) bool {
	_, ok := supportedLockRules[lockID]
	return ok
}

// MessageSource is the read dependency Simulate needs — satisfied by
// *mongostore.Store in production, and by a fake in this package's own
// tests (no live Mongo needed to test the pure matching logic).
type MessageSource interface {
	ListArchivedMessages(ctx context.Context, q mongostore.ArchivedMessageQuery) (mongostore.ArchivedMessagesPage, error)
}

// Request is one replay query: "if LockID had been fully on in GroupID
// for [Since, Until], how many of the messages already archived in that
// window would it also have flagged". Settings is the group's CURRENT
// settings snapshot — profanity wordlists, AllowedUsernames/AllowedDomains
// allow-lists, and every threshold other than the lock under test itself
// are evaluated as they are configured today, not as they were
// historically at each message's own arrival time (this codebase does not
// version group settings by timestamp, so "settings as of message time" is
// not a question anything can answer). Limit is optional (see
// mongostore.ArchivedMessageQuery.Limit); 0 uses the store's own default
// cap.
type Request struct {
	LockID   string
	GroupID  int64
	Since    time.Time
	Until    time.Time
	Settings groupsettings.Settings
	Limit    int
}

// Result is Simulate's answer. MatchCount/MessagesExamined are always a
// LOWER BOUND on the true "how many messages in this window would have
// matched" question — see NeverExact and the package doc comment for why
// a higher real number is always possible and can never be ruled out from
// this data source alone.
type Result struct {
	LockID           string
	GroupID          int64
	Since            time.Time
	Until            time.Time
	MessagesExamined int
	MatchCount       int
	// Truncated is true when more archived messages existed in the window
	// than the query's Limit allowed through — MessagesExamined/MatchCount
	// reflect only the (oldest-first) prefix that was actually scanned.
	Truncated bool
	// NeverExact is always true today — kept as a field rather than a
	// doc-comment-only fact so a caller rendering this in a UI is forced
	// to notice it via the type system, not just prose.
	NeverExact bool
	// Notes are short, human-readable caveats meant to be surfaced
	// verbatim alongside the numbers (e.g. in a future /panel
	// recommendation card) — see buildNotes.
	Notes []string
}

// Simulate answers Request by pulling the archived messages already on
// file for (GroupID, [Since, Until]) and re-running LockID's real,
// unmodified Rule.Evaluate against each one's stored text/entities.
// Returns ErrUnsupportedLock for any lock not in SupportedLocks.
func Simulate(ctx context.Context, src MessageSource, req Request) (Result, error) {
	rule, ok := supportedLockRules[req.LockID]
	if !ok {
		return Result{}, fmt.Errorf("%w: %q", ErrUnsupportedLock, req.LockID)
	}

	page, err := src.ListArchivedMessages(ctx, mongostore.ArchivedMessageQuery{
		GroupID: req.GroupID,
		Since:   req.Since,
		Until:   req.Until,
		Limit:   req.Limit,
	})
	if err != nil {
		return Result{}, fmt.Errorf("replay: list archived messages: %w", err)
	}

	profanitySet := profanityUnion(req.Settings.Language)

	result := Result{
		LockID:           req.LockID,
		GroupID:          req.GroupID,
		Since:            req.Since,
		Until:            req.Until,
		MessagesExamined: len(page.Messages),
		Truncated:        page.Truncated,
		NeverExact:       true,
	}
	for _, doc := range page.Messages {
		if messageMatchesLock(rule, doc, req.Settings, profanitySet) {
			result.MatchCount++
		}
	}
	result.Notes = buildNotes(req.LockID, result)
	return result, nil
}

// messageMatchesLock builds the same shape of rules.PipelineContext the
// live pipeline builds for this one archived message, then calls the
// lock's real Evaluate directly — deliberately NOT Rule.Applies, since
// Applies is exactly the "is this lock currently on" gate this whole
// query exists to bypass (see forcedThresholdLocks' doc comment for the
// one place that distinction actually changes the inputs, not just skips
// a check).
func messageMatchesLock(rule rules.Rule, doc mongostore.MessageArchiveDoc, settings groupsettings.Settings, profanitySet map[string]struct{}) bool {
	// MaxLinks/MaxHashtags are only ever consulted by LinkRule/HashtagRule
	// (the two forcedThresholdLocks — see that var's doc comment), and
	// both are simulated at their "fully on" (block everything) threshold
	// unconditionally: this function is never called for a live, currently
	// -configured threshold, only for "what if this lock were on". No
	// other supported Rule reads either field, so the value is simply
	// unused whenever lockID isn't "link" or "hashtag".
	pctx := &rules.PipelineContext{
		Event: models.TextEvent{
			ChatID:    doc.GroupID,
			UserID:    doc.UserID,
			MessageID: doc.MessageID,
			Text:      doc.Text,
			Entities:  doc.Entities,
		},
		Normalized:  msganalyzer.Normalize(doc.Text),
		Settings:    settings,
		MaxLinks:    0,
		MaxHashtags: 0,
		Profanity:   profanitySet,
	}

	res, err := rule.Evaluate(context.Background(), pctx)
	if err != nil {
		// A Rule's Evaluate never actually returns a non-nil error in
		// this codebase today (every text.yaml Rule's signature returns
		// nil unconditionally) — treated as "no match" rather than
		// aborting the whole replay over one message, matching this
		// package's overall fail-open, lower-bound-not-crash posture.
		return false
	}
	return len(res.Violations) > 0
}

// buildNotes returns the caveats every Result must carry — see the
// package doc comment for the full reasoning; these are the short,
// UI-surfaceable versions of it.
func buildNotes(lockID string, r Result) []string {
	notes := []string{
		fmt.Sprintf("lower bound only: only messages already archived for tripping some OTHER check are examined — a message that would have matched only %q and nothing else was never recorded and is not counted", lockID),
		"evaluated against the group's CURRENT settings (wordlists/allow-lists/thresholds), not settings as they were at each message's own arrival time",
	}
	if _, forced := forcedThresholdLocks[lockID]; forced {
		notes = append(notes, fmt.Sprintf("%q is simulated at its fully-on threshold (block everything), regardless of the group's actual configured threshold", lockID))
	}
	if r.Truncated {
		notes = append(notes, fmt.Sprintf("window truncated: more archived messages exist in [%s, %s] than were examined — MessagesExamined/MatchCount reflect only the oldest %d", r.Since.Format(time.RFC3339), r.Until.Format(time.RFC3339), r.MessagesExamined))
	}
	return notes
}

// profanityUnion reproduces services/message-analyzer/msganalyzer's own
// Analyzer.profanityFor: English's embedded word list is always active,
// unioned with lang's own embedded list if this project has one. Recomputed
// per call rather than cached — Simulate is an on-demand admin/learning-
// worker query, not a per-message hot path, so the caching that method
// applies for live traffic isn't needed here. Does NOT include any
// operator-supplied PROFANITY_LIST_PATH supplementary file (that file
// path is process-local runtime config with no equivalent for a batch
// replay job run against arbitrary historical data) — a real, narrow
// limitation, called out here rather than silently reproduced.
func profanityUnion(lang string) map[string]struct{} {
	if lang == "" {
		lang = "en"
	}
	byLang := profanity.Load()
	union := map[string]struct{}{}
	for w := range byLang["en"] {
		union[w] = struct{}{}
	}
	if lang != "en" {
		for w := range byLang[lang] {
			union[w] = struct{}{}
		}
	}
	return union
}

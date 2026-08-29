package replay

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
)

// fakeSource is an in-memory MessageSource — this package's core matching
// logic needs no live Mongo to test (per this project's own convention of
// keeping pure logic tests fast/hermetic and reserving a live-service
// integration test for the actual store query — see
// tests/integration/message_archive_replay_test.go).
type fakeSource struct {
	page mongostore.ArchivedMessagesPage
	err  error
	got  mongostore.ArchivedMessageQuery
}

func (f *fakeSource) ListArchivedMessages(_ context.Context, q mongostore.ArchivedMessageQuery) (mongostore.ArchivedMessagesPage, error) {
	f.got = q
	if f.err != nil {
		return mongostore.ArchivedMessagesPage{}, f.err
	}
	return f.page, nil
}

func TestSupportedLocks_MatchesDocumentedSet(t *testing.T) {
	want := []string{
		"bold", "code", "cyrillic", "email", "emoji", "english", "hashtag",
		"hyperlink", "italic", "link", "mention", "numbers", "persian", "phone",
		"plain_text", "profanity", "zalgo",
	}
	got := SupportedLocks()
	if len(got) != len(want) {
		t.Fatalf("SupportedLocks() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("SupportedLocks()[%d] = %q, want %q (full: %v)", i, got[i], want[i], got)
		}
	}
}

func TestIsSupported_ExcludesStructuralAndFwdInline(t *testing.T) {
	for _, id := range []string{"photo", "video", "sticker", "tgservice", "botjoin", "fwd", "inline", "story", "spoiler"} {
		if IsSupported(id) {
			t.Errorf("IsSupported(%q) = true, want false (no archived-message signal exists for it)", id)
		}
	}
	for _, id := range SupportedLocks() {
		if !IsSupported(id) {
			t.Errorf("IsSupported(%q) = false, want true", id)
		}
	}
}

func TestSimulate_UnsupportedLock_ReturnsErrUnsupportedLock(t *testing.T) {
	src := &fakeSource{}
	_, err := Simulate(context.Background(), src, Request{LockID: "photo", GroupID: 1})
	if !errors.Is(err, ErrUnsupportedLock) {
		t.Fatalf("Simulate error = %v, want ErrUnsupportedLock", err)
	}
}

func TestSimulate_CyrillicRule_CountsRealMatchesOnly(t *testing.T) {
	src := &fakeSource{page: mongostore.ArchivedMessagesPage{Messages: []mongostore.MessageArchiveDoc{
		{GroupID: 1, UserID: 10, MessageID: 100, Text: "привет мир this has cyrillic"},
		{GroupID: 1, UserID: 11, MessageID: 101, Text: "hello world plain english text"},
		{GroupID: 1, UserID: 12, MessageID: 102, Text: "ещё одно кириллическое сообщение"},
	}}}

	res, err := Simulate(context.Background(), src, Request{
		LockID:  "cyrillic",
		GroupID: 1,
		Since:   time.Now().Add(-30 * 24 * time.Hour),
		Until:   time.Now(),
	})
	if err != nil {
		t.Fatalf("Simulate: %v", err)
	}
	if res.MessagesExamined != 3 {
		t.Errorf("MessagesExamined = %d, want 3", res.MessagesExamined)
	}
	if res.MatchCount != 2 {
		t.Errorf("MatchCount = %d, want 2 (two of the three messages contain cyrillic script)", res.MatchCount)
	}
	if !res.NeverExact {
		t.Error("NeverExact must always be true — this is a lower bound by construction")
	}
	if len(res.Notes) == 0 {
		t.Error("Notes must never be empty — the lower-bound caveat must always be surfaced")
	}
}

func TestSimulate_LinkRule_ForcesFullyOnThreshold(t *testing.T) {
	// A message with exactly one link would NOT violate a lenient/default
	// threshold, but MUST violate the simulated "fully on" (block every
	// link) threshold — this is exactly the forcedThresholdLocks behavior
	// under test: Simulate must not use the group's actual/default
	// MaxLinksAllowed.
	src := &fakeSource{page: mongostore.ArchivedMessagesPage{Messages: []mongostore.MessageArchiveDoc{
		{GroupID: 1, UserID: 10, MessageID: 100, Text: "check this out https://example.com/promo"},
		{GroupID: 1, UserID: 11, MessageID: 101, Text: "no links in this message at all"},
	}}}

	res, err := Simulate(context.Background(), src, Request{LockID: "link", GroupID: 1})
	if err != nil {
		t.Fatalf("Simulate: %v", err)
	}
	if res.MatchCount != 1 {
		t.Fatalf("MatchCount = %d, want 1 (one message contains exactly one link, which must violate the fully-on threshold)", res.MatchCount)
	}
	foundForcedNote := false
	for _, n := range res.Notes {
		if strings.Contains(n, "fully-on threshold") {
			foundForcedNote = true
		}
	}
	if !foundForcedNote {
		t.Errorf("Notes must explain the forced-threshold simulation for link, got: %v", res.Notes)
	}
}

func TestSimulate_HashtagRule_UsesEntities(t *testing.T) {
	src := &fakeSource{page: mongostore.ArchivedMessagesPage{Messages: []mongostore.MessageArchiveDoc{
		{
			GroupID: 1, UserID: 10, MessageID: 100, Text: "#spam #promo #buy",
			Entities: []models.MessageEntity{
				{Type: "hashtag", Offset: 0, Length: 5},
				{Type: "hashtag", Offset: 6, Length: 6},
				{Type: "hashtag", Offset: 13, Length: 4},
			},
		},
	}}}

	res, err := Simulate(context.Background(), src, Request{LockID: "hashtag", GroupID: 1})
	if err != nil {
		t.Fatalf("Simulate: %v", err)
	}
	if res.MatchCount != 1 {
		t.Fatalf("MatchCount = %d, want 1 (3 hashtags must exceed the forced fully-on threshold of 0)", res.MatchCount)
	}
}

func TestSimulate_ProfanityRule_MatchesEmbeddedWordlist(t *testing.T) {
	// Deliberately not asserting on a specific English profanity word here
	// (that would hardcode the embedded wordlist's contents into the test)
	// — instead this just exercises that the profanity union is built and
	// wired through without error for a clean message.
	src := &fakeSource{page: mongostore.ArchivedMessagesPage{Messages: []mongostore.MessageArchiveDoc{
		{GroupID: 1, UserID: 10, MessageID: 100, Text: "have a wonderful day everyone"},
	}}}

	res, err := Simulate(context.Background(), src, Request{
		LockID:   "profanity",
		GroupID:  1,
		Settings: groupsettings.Settings{Language: "en"},
	})
	if err != nil {
		t.Fatalf("Simulate: %v", err)
	}
	if res.MatchCount != 0 {
		t.Errorf("MatchCount = %d, want 0 (clean message)", res.MatchCount)
	}
}

func TestSimulate_PassesQueryThrough(t *testing.T) {
	since := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	until := time.Date(2026, 7, 31, 0, 0, 0, 0, time.UTC)
	src := &fakeSource{}
	if _, err := Simulate(context.Background(), src, Request{
		LockID: "cyrillic", GroupID: 42, Since: since, Until: until, Limit: 100,
	}); err != nil {
		t.Fatalf("Simulate: %v", err)
	}
	if src.got.GroupID != 42 || !src.got.Since.Equal(since) || !src.got.Until.Equal(until) || src.got.Limit != 100 {
		t.Errorf("ListArchivedMessages called with %+v, want GroupID=42 Since=%v Until=%v Limit=100", src.got, since, until)
	}
}

func TestSimulate_StoreError_Propagates(t *testing.T) {
	src := &fakeSource{err: errors.New("mongo unavailable")}
	_, err := Simulate(context.Background(), src, Request{LockID: "cyrillic", GroupID: 1})
	if err == nil {
		t.Fatal("expected an error when the store fails, got nil")
	}
}

func TestSimulate_TruncatedFlagSurfacedInNotes(t *testing.T) {
	src := &fakeSource{page: mongostore.ArchivedMessagesPage{
		Messages:  []mongostore.MessageArchiveDoc{{GroupID: 1, UserID: 1, MessageID: 1, Text: "x"}},
		Truncated: true,
	}}
	res, err := Simulate(context.Background(), src, Request{LockID: "cyrillic", GroupID: 1})
	if err != nil {
		t.Fatalf("Simulate: %v", err)
	}
	if !res.Truncated {
		t.Error("Result.Truncated must mirror the store page's Truncated flag")
	}
	found := false
	for _, n := range res.Notes {
		if strings.Contains(n, "truncated") {
			found = true
		}
	}
	if !found {
		t.Errorf("Notes must mention truncation when Result.Truncated is true, got: %v", res.Notes)
	}
}

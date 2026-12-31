package cmdhandler

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// TestResolvePurgeMessageIDs is the regression test for plan 008 §8.1's
// /purge: reply-based ranges, count-based ranges, and the mandatory safe
// cap (never an unbounded bulk-delete).
func TestResolvePurgeMessageIDs(t *testing.T) {
	tests := []struct {
		name             string
		commandMessageID int64
		replyToID        int64
		args             string
		want             []int64
	}{
		{"reply range, small", 105, 100, "", []int64{100, 101, 102, 103, 104, 105}},
		{"reply range takes priority over args", 105, 100, "50", []int64{100, 101, 102, 103, 104, 105}},
		{"count-based, no reply", 110, 0, "3", []int64{107, 108, 109, 110}},
		{"Persian count", 110, 0, "۳", []int64{107, 108, 109, 110}},
		{"Devanagari count", 110, 0, "३", []int64{107, 108, 109, 110}},
		{"no reply, no args — nothing to do", 110, 0, "", nil},
		{"non-numeric args — nothing to do", 110, 0, "not-a-number", nil},
		{"zero count — nothing to do", 110, 0, "0", nil},
		{"negative count — nothing to do", 110, 0, "-5", nil},
		{"reply after command id — invalid, nothing to do", 100, 105, "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolvePurgeMessageIDs(tt.commandMessageID, tt.replyToID, tt.args)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("resolvePurgeMessageIDs(%d, %d, %q) = %v, want %v", tt.commandMessageID, tt.replyToID, tt.args, got, tt.want)
			}
		})
	}
}

// TestResolvePurgeMessageIDsCapsAtMax guards the safe-batch requirement
// directly: a huge reply range must never exceed maxPurgeMessages.
func TestResolvePurgeMessageIDsCapsAtMax(t *testing.T) {
	got := resolvePurgeMessageIDs(1_000_000, 1, "")
	if len(got) != maxPurgeMessages {
		t.Fatalf("len(got) = %d, want %d (the safe cap)", len(got), maxPurgeMessages)
	}
	// The cap must keep the *end* of the range (closest to "now"), not the
	// start — an admin purging a huge accidental reply should still clear
	// the most recent spam, not some arbitrary early slice.
	if got[len(got)-1] != 1_000_000 {
		t.Fatalf("last id = %d, want the command's own message id (1000000)", got[len(got)-1])
	}
}

// Purge author-gate tests (fix-INSPECTOR.md P0-3): every immune author
// in the range is held back (not only the reply anchor), a legitimate
// small count purge publishes per-author requests carrying author and
// origin, unverifiable authors refuse the whole purge, dry-run
// refuses, and the large path delegates only survivors to the gated
// userbot op.

func stubPurgeAuthors(t *testing.T, authors map[int64]int64, err error) {
	t.Helper()
	orig := purgeResolveAuthors
	purgeResolveAuthors = func(h *Handler, ctx context.Context, event models.CommandEvent, ids []int64) (map[int64]int64, error) {
		return authors, err
	}
	t.Cleanup(func() { purgeResolveAuthors = orig })
}

func TestPurgeHoldsBackEveryImmuneAuthorAndPublishesPerAuthor(t *testing.T) {
	c := &capture{}
	h := c.handler()
	immune := map[int64]string{42: immunityVIP, 43: immunityAdmin, 44: immunityCreator}
	h.immunityLookup = func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
		kind, ok := immune[targetID]
		return ok, kind, nil
	}
	// Range 494..500: VIP, admin, creator, ordinary x2, unknown author,
	// the command itself.
	stubPurgeAuthors(t, map[int64]int64{
		494: 42, 495: 43, 496: 44, 497: 45, 498: 45, 500: 9,
	}, nil)
	event := models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 9, MessageID: 500},
		Command:   "purge", Args: "6",
	}
	if err := h.handlePurgeCommand(context.Background(), event, false); err != nil {
		t.Fatalf("purge: %v", err)
	}
	pub := c.punitivePublished()
	if len(pub) != 1 {
		t.Fatalf("published %d punitive requests, want 1 per-author: %+v", len(pub), pub)
	}
	r := pub[0]
	if r.Action != models.ActionPurge || r.AuthorID != 45 || r.UserID != 45 ||
		r.Producer != producerPurge || r.ActorID != 9 || r.DecisionID == "" {
		t.Fatalf("per-author request must carry author/origin: %+v", r)
	}
	if !reflect.DeepEqual(r.MessageIDs, []int64{497, 498}) {
		t.Fatalf("message ids=%v, want only ordinary author's [497 498]", r.MessageIDs)
	}
	if len(c.audits) != 1 || c.audits[0].Metadata["held_back"] != 4 || c.audits[0].Metadata["count"] != 2 {
		t.Fatalf("audit must count held_back=4 count=2: %+v", c.audits)
	}
}

func TestPurgeAuthorsUnverifiableRefusesBlindRange(t *testing.T) {
	c := &capture{}
	h := c.handler()
	h.immunityLookup = func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
		return false, "", nil
	}
	stubPurgeAuthors(t, nil, errors.New("no userbot in group"))
	event := models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 9, MessageID: 500},
		Command:   "purge", Args: "5",
	}
	if err := h.handlePurgeCommand(context.Background(), event, false); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if len(c.punitivePublished()) != 0 {
		t.Fatalf("blind purge published: %+v", c.published)
	}
	if len(c.audits) == 0 {
		t.Fatal("refusal must be audited")
	}
}

func TestPurgeDryRunRefuses(t *testing.T) {
	c := &capture{}
	h := c.handler()
	h.dryRunLookup = func(ctx context.Context, groupID int64) (bool, error) { return true, nil }
	stubPurgeAuthors(t, map[int64]int64{499: 45, 500: 9}, nil)
	event := models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 9, MessageID: 500},
		Command:   "purge", Args: "1",
	}
	if err := h.handlePurgeCommand(context.Background(), event, false); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if len(c.punitivePublished()) != 0 {
		t.Fatalf("dry-run purge published: %+v", c.published)
	}
	if len(c.audits) == 0 {
		t.Fatal("dry-run refusal must be audited")
	}
}

func TestPurgeLargeDelegatesOnlySurvivorsToUserbotGate(t *testing.T) {
	c := &capture{}
	h := c.handler()
	h.immunityLookup = func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
		return targetID == 42, immunityVIP, nil
	}
	authors := map[int64]int64{}
	for id := int64(350); id < 500; id++ {
		authors[id] = 45
	}
	authors[350] = 42 // one VIP message inside the range
	authors[500] = 9
	stubPurgeAuthors(t, authors, nil)
	orig := purgeDelegateDelete
	var delegated []int64
	purgeDelegateDelete = func(h *Handler, ctx context.Context, event models.CommandEvent, ids []int64) (int, int, error) {
		delegated = append([]int64{}, ids...)
		return len(ids), 0, nil
	}
	t.Cleanup(func() { purgeDelegateDelete = orig })

	event := models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 9, MessageID: 500},
		Command:   "purge", Args: "150",
	}
	if err := h.handlePurgeCommand(context.Background(), event, false); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if len(delegated) != 149 {
		t.Fatalf("delegated %d ids, want 149 survivors", len(delegated))
	}
	for _, id := range delegated {
		if id == 350 || id == 500 {
			t.Fatalf("delegated ids include held/command message %d", id)
		}
	}
	if len(c.audits) != 1 || c.audits[0].Metadata["held_back"] != 1 || c.audits[0].Metadata["count"] != 149 {
		t.Fatalf("audit=%+v", c.audits)
	}
}

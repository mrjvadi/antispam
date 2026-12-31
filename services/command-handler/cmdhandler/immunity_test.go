package cmdhandler

// Regression tests for the fix court's manual-punishment immunity
// gate (fix-COURT.md §1.2, categories 2 and 7, packages 4 and 10):
// VIP/exempt/admin/creator refuse a manual punitive action, unknown
// immunity refuses (fail-closed), fan-out gates per destination group
// and counts succeeded/refused/failed, the review queue resolves only
// id+group and re-checks current immunity, purge has a hard cap and
// spurge is never silent, and audit failures surface.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

type capture struct {
	published []models.ActionRequest
	audits    []pgstore.AuditEntry
}

func (c *capture) handler() *Handler {
	return &Handler{
		log: logger.Nop(),
		dryRunLookup: func(ctx context.Context, groupID int64) (bool, error) {
			return false, nil
		},
		publishAction: func(ctx context.Context, subject string, req models.ActionRequest) error {
			c.published = append(c.published, req)
			return nil
		},
		auditWrite: func(ctx context.Context, entry pgstore.AuditEntry) error {
			c.audits = append(c.audits, entry)
			return nil
		},
	}
}

func (c *capture) punitivePublished() []models.ActionRequest {
	var out []models.ActionRequest
	for _, r := range c.published {
		if r.IsPunitive() {
			out = append(out, r)
		}
	}
	return out
}

func TestGatePunitiveTargetMatrix(t *testing.T) {
	for _, kind := range []string{immunityVIP, immunityExempt, immunityAdmin, immunityCreator} {
		c := &capture{}
		h := c.handler()
		h.immunityLookup = func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
			return true, kind, nil
		}
		proceed, gotKind, unknown := h.gatePunitiveTarget(context.Background(), -100, 9, 42, "ban", producerManual)
		if proceed || unknown || gotKind != kind {
			t.Fatalf("kind %s: proceed=%v kind=%q unknown=%v, want refused", kind, proceed, gotKind, unknown)
		}
		if len(c.audits) != 1 || c.audits[0].Metadata["outcome"] != "refused_immune" {
			t.Fatalf("kind %s: refusal must be audited, got %+v", kind, c.audits)
		}
	}
	// Unknown immunity fails closed.
	c := &capture{}
	h := c.handler()
	h.immunityLookup = func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
		return false, "", errors.New("lookup down")
	}
	proceed, _, unknown := h.gatePunitiveTarget(context.Background(), -100, 9, 42, "mute", producerManual)
	if proceed || !unknown {
		t.Fatalf("unknown immunity must refuse, proceed=%v unknown=%v", proceed, unknown)
	}
	if len(c.audits) != 1 || c.audits[0].Metadata["outcome"] != "refused_immunity_unknown" {
		t.Fatalf("unknown refusal must be audited, got %+v", c.audits)
	}
	// Ordinary member proceeds.
	h.immunityLookup = func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
		return false, "", nil
	}
	if proceed, _, _ := h.gatePunitiveTarget(context.Background(), -100, 9, 42, "ban", producerManual); !proceed {
		t.Fatal("ordinary member must proceed")
	}
}

func TestFanOutCheckedCountsAndDestinationGate(t *testing.T) {
	c := &capture{}
	h := c.handler()
	// -1: target VIP there. -2: ordinary. -3: publish fails. -4: unknown.
	h.immunityLookup = func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
		switch groupID {
		case -1:
			return true, immunityVIP, nil
		case -4:
			return false, "", errors.New("down")
		}
		return false, "", nil
	}
	h.publishAction = func(ctx context.Context, subject string, req models.ActionRequest) error {
		if req.GroupID == -3 {
			return errors.New("publish down")
		}
		c.published = append(c.published, req)
		return nil
	}
	res := h.fanOutChecked(context.Background(), []int64{-1, -2, -3, -4},
		models.ActionBan, 42, 9, 0, "spam", producerGlobal, "cmd:1:2:globalban", true)
	if res.Succeeded != 1 || res.Refused != 2 || res.Failed != 1 || res.Total != 4 {
		t.Fatalf("counts = %+v, want succeeded=1 refused=2 failed=1 total=4", res)
	}
	pub := c.punitivePublished()
	if len(pub) != 1 || pub[0].GroupID != -2 {
		t.Fatalf("only the ordinary group may receive the ban, got %+v", pub)
	}
	if pub[0].ActorID != 9 || pub[0].Producer != producerGlobal || pub[0].AuthorID != 42 || pub[0].DecisionID == "" {
		t.Fatalf("fan-out request must carry ActorID/Producer/AuthorID/DecisionID, got %+v", pub[0])
	}
	if len(c.audits) != 2 {
		t.Fatalf("each refused destination must be audited, got %d audits", len(c.audits))
	}
}

func TestReviewQueueWrongGroupRefusedUntouched(t *testing.T) {
	c := &capture{}
	h := c.handler()
	resolved := false
	h.reviewList = func(ctx context.Context, groupID int64, limit int) ([]pgstore.ReviewQueueEntry, error) {
		return nil, nil // entry 7 belongs to another group
	}
	h.reviewResolve = func(ctx context.Context, id, by int64, status string) (pgstore.ReviewQueueEntry, error) {
		resolved = true
		return pgstore.ReviewQueueEntry{ID: id, GroupID: -999, UserID: 42}, nil
	}
	found, err := h.applyReviewDecision(context.Background(), -100, 7, 9, true)
	if err != nil || found {
		t.Fatalf("wrong-group entry: found=%v err=%v, want refused not-found", found, err)
	}
	if resolved {
		t.Fatal("wrong-group entry must stay untouched (resolve never called)")
	}
	if len(c.punitivePublished()) != 0 {
		t.Fatal("wrong-group approval must publish nothing")
	}
}

func TestReviewQueueApproveRechecksCurrentImmunity(t *testing.T) {
	c := &capture{}
	h := c.handler()
	h.reviewList = func(ctx context.Context, groupID int64, limit int) ([]pgstore.ReviewQueueEntry, error) {
		return []pgstore.ReviewQueueEntry{{ID: 7, GroupID: -100, UserID: 42, MessageID: 55,
			ViolationType: "link_spam", Severity: 1}}, nil
	}
	resolved := false
	h.reviewResolve = func(ctx context.Context, id, by int64, status string) (pgstore.ReviewQueueEntry, error) {
		resolved = true
		return pgstore.ReviewQueueEntry{ID: id, GroupID: -100, UserID: 42, MessageID: 55,
			ViolationType: "link_spam", Severity: 1}, nil
	}
	// Target became VIP after the entry was queued.
	h.immunityLookup = func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
		return true, immunityVIP, nil
	}
	found, err := h.applyReviewDecision(context.Background(), -100, 7, 9, true)
	if !found || !errors.Is(err, errReviewImmune) {
		t.Fatalf("immune approve: found=%v err=%v, want errReviewImmune", found, err)
	}
	if resolved {
		t.Fatal("immune approval must leave the entry pending")
	}
	if len(c.punitivePublished()) != 0 {
		t.Fatal("immune approval must publish no punishment")
	}

	// Same entry, target ordinary now: approval publishes with origin.
	h.immunityLookup = func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
		return false, "", nil
	}
	found, err = h.applyReviewDecision(context.Background(), -100, 7, 9, true)
	if !found || err != nil {
		t.Fatalf("ordinary approve: found=%v err=%v", found, err)
	}
	pub := c.punitivePublished()
	if len(pub) == 0 {
		t.Fatal("ordinary approval must publish the action")
	}
	for _, r := range pub {
		if r.Producer != producerReviewQueue || r.ActorID != 9 || r.AuthorID != 42 || r.GroupID != -100 {
			t.Fatalf("review action must carry producer/actor/author/group, got %+v", r)
		}
	}
}

func TestPurgeHardCapRefuses(t *testing.T) {
	c := &capture{}
	h := c.handler()
	event := models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 9, MessageID: 5000},
		Command:   "purge", Args: "1001",
	}
	if err := h.handlePurgeCommand(context.Background(), event, false); err != nil {
		t.Fatalf("purge over cap: %v", err)
	}
	for _, r := range c.published {
		if r.Action == models.ActionPurge {
			t.Fatal("purge over the hard cap must not publish")
		}
	}
	if len(c.audits) == 0 {
		t.Fatal("purge over the hard cap must be audited")
	}
}

func TestSPurgeNotSilentAndAuditCount(t *testing.T) {
	t.Setenv("BOT_TOKEN_SPURGETEST", "123456789:AAExampleTokenForTestsOnly")
	c := &capture{}
	h := c.handler()
	event := models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 9, MessageID: 500, BotLabel: "spurgetest"},
		Command:   "spurge",
	}
	if err := h.finishPurge(context.Background(), event, true, 37, 1, 464, 500, "purge", false, "deleted"); err != nil {
		t.Fatalf("finishPurge: %v", err)
	}
	// The acting admin is notified privately (no log channel configured).
	notified := false
	for _, r := range c.published {
		if r.Action == models.ActionSendMessage && r.GroupID == 9 {
			notified = true
		}
	}
	if !notified {
		t.Fatalf("spurge must notify log channel or admin, published=%+v", c.published)
	}
	if len(c.audits) != 1 || c.audits[0].Metadata["count"] != 37 || c.audits[0].Metadata["held_back"] != 1 {
		t.Fatalf("spurge audit must carry the real count, got %+v", c.audits)
	}
}

func TestDeleteImmuneOrUnknownAuthorRefused(t *testing.T) {
	for name, lookup := range map[string]func(ctx context.Context, groupID, targetID int64) (bool, string, error){
		"vip":     func(ctx context.Context, g, t int64) (bool, string, error) { return true, immunityVIP, nil },
		"creator": func(ctx context.Context, g, t int64) (bool, string, error) { return true, immunityCreator, nil },
		"unknown": func(ctx context.Context, g, t int64) (bool, string, error) { return false, "", errors.New("down") },
	} {
		c := &capture{}
		h := c.handler()
		h.immunityLookup = lookup
		event := models.CommandEvent{
			TextEvent: models.TextEvent{ChatID: -100, UserID: 9, MessageID: 500},
			Command:   "delete", TargetID: 42, ReplyToID: 499,
		}
		if err := h.handleDeleteCommand(context.Background(), event); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(c.punitivePublished()) != 0 {
			t.Fatalf("%s: immune/unknown author message must not be deleted", name)
		}
		if len(c.audits) == 0 {
			t.Fatalf("%s: refusal must be audited", name)
		}
	}
}

func TestRemoveVIPNotPresentIsHonest(t *testing.T) {
	c := &capture{}
	h := c.handler()
	h.listPresent = func(ctx context.Context, groupID, targetID int64, kind string) (bool, error) {
		return false, nil
	}
	event := models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 9, MessageID: 500},
		Command:   "removevip", TargetID: 42, ReplyToID: 499,
	}
	h.handleVIPCommand(context.Background(), event, false)
	joined := ""
	for _, r := range c.published {
		joined += r.Reason + "\n"
	}
	if !strings.Contains(joined, "نبود") {
		t.Fatalf("removing a non-VIP must say so honestly, published=%q", joined)
	}
}

func TestAuditFailureSurfacesOnPurge(t *testing.T) {
	c := &capture{}
	h := c.handler()
	h.auditWrite = func(ctx context.Context, entry pgstore.AuditEntry) error {
		return errors.New("audit down")
	}
	event := models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 9, MessageID: 500},
		Command:   "purge",
	}
	if err := h.finishPurge(context.Background(), event, false, 3, 0, 498, 500, "purge", false, "queued"); err == nil {
		t.Fatal("audit failure must be returned, not swallowed")
	}
	_ = c
}

// Dry-run manual gate (P0-4): a punitive command in a dry-run group is
// refused with a clear dry-run reply kind and a dry_run audit row; an
// unreadable dry-run setting refuses too (fail-closed).
func TestGatePunitiveTargetDryRun(t *testing.T) {
	c := &capture{}
	h := c.handler()
	h.immunityLookup = func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
		return false, "", nil
	}
	h.dryRunLookup = func(ctx context.Context, groupID int64) (bool, error) { return true, nil }
	proceed, kind, unknown := h.gatePunitiveTarget(context.Background(), -100, 9, 42, "ban", producerManual)
	if proceed || unknown || kind != immunityDryRun {
		t.Fatalf("dry-run: proceed=%v kind=%q unknown=%v, want refused dry_run", proceed, kind, unknown)
	}
	if len(c.audits) != 1 || c.audits[0].Metadata["outcome"] != "dry_run" {
		t.Fatalf("dry-run refusal must audit outcome=dry_run, got %+v", c.audits)
	}
	if txt := immunityRefusalText("fa", kind, unknown); !strings.Contains(txt, "dry-run") {
		t.Fatalf("dry-run reply must be clear, got %q", txt)
	}
	// Unknown dry-run setting: fail-closed.
	h.dryRunLookup = func(ctx context.Context, groupID int64) (bool, error) {
		return false, errors.New("settings down")
	}
	proceed, kind, unknown = h.gatePunitiveTarget(context.Background(), -100, 9, 42, "mute", producerManual)
	if proceed || !unknown || kind != immunityDryRunUnknown {
		t.Fatalf("dry-run unknown: proceed=%v kind=%q unknown=%v, want refused unknown", proceed, kind, unknown)
	}
	if len(c.audits) != 2 || c.audits[1].Metadata["outcome"] != "refused_dry_run_unknown" {
		t.Fatalf("dry-run-unknown refusal must be audited, got %+v", c.audits)
	}
}

// Fan-out dry-run destination (P0-4): global ban/mute and fban share
// fanOutChecked — a dry-run destination is never executed there and is
// counted refused with its own dry_run audit row.
func TestFanOutCheckedDryRunDestinationRefused(t *testing.T) {
	c := &capture{}
	h := c.handler()
	h.immunityLookup = func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
		return false, "", nil
	}
	// -1 dry-run, -2 ordinary, -3 dry-run setting unreadable.
	h.dryRunLookup = func(ctx context.Context, groupID int64) (bool, error) {
		switch groupID {
		case -1:
			return true, nil
		case -3:
			return false, errors.New("settings down")
		}
		return false, nil
	}
	res := h.fanOutChecked(context.Background(), []int64{-1, -2, -3},
		models.ActionBan, 42, 9, 0, "spam", producerFederation, "cmd:1:2:fban", true)
	if res.Succeeded != 1 || res.Refused != 2 || res.Failed != 0 || res.Total != 3 {
		t.Fatalf("counts = %+v, want succeeded=1 refused=2 failed=0 total=3", res)
	}
	pub := c.punitivePublished()
	if len(pub) != 1 || pub[0].GroupID != -2 {
		t.Fatalf("only the ordinary group may receive the ban, got %+v", pub)
	}
	if len(c.audits) != 2 || c.audits[0].GroupID != -1 || c.audits[0].Metadata["outcome"] != "dry_run" {
		t.Fatalf("dry-run destination must audit outcome=dry_run, got %+v", c.audits)
	}
	if txt := fanoutSummaryText("fa", res); !strings.Contains(txt, "dry-run") {
		t.Fatalf("fan-out summary must name dry-run refusals, got %q", txt)
	}
}

// Settings/panel audit writes are required, never swallowed: a failed
// write surfaces as an error from every helper that used to discard it,
// and the user-facing text neither claims clean success nor hides that
// the change was applied.
func TestAuditRequired_FailureSurfaces(t *testing.T) {
	c := &capture{}
	h := c.handler()
	h.auditWrite = func(ctx context.Context, entry pgstore.AuditEntry) error {
		return errors.New("audit down")
	}
	ctx := context.Background()
	if err := h.auditRequired(ctx, pgstore.AuditEntry{GroupID: -100, ActorID: 9, Action: "settings_change:x"}); err == nil {
		t.Fatal("auditRequired swallowed the write failure")
	}
	if err := h.writeGroupCleanupAudit(ctx, -100, 9, "add", 3); err == nil {
		t.Fatal("writeGroupCleanupAudit swallowed the write failure")
	}
	evt := models.CommandEvent{TextEvent: models.TextEvent{ChatID: -100, UserID: 9}}
	if err := h.auditCommandWordChange(ctx, evt, "ban", "old", "new"); err == nil {
		t.Fatal("auditCommandWordChange swallowed the write failure")
	}
	// Unwired Postgres is a failure too, not a silent skip.
	h2 := &Handler{log: logger.Nop()}
	if err := h2.auditRequired(ctx, pgstore.AuditEntry{GroupID: -100, Action: "x"}); err == nil {
		t.Fatal("auditRequired with no store must fail")
	}
	for _, lang := range []locale.Lang{locale.Fa, locale.En} {
		if auditFailureText(lang) == "" {
			t.Fatalf("auditFailureText(%s) empty", lang)
		}
	}
}

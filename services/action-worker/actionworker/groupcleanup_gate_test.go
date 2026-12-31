package actionworker

import (
	"context"
	"errors"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// Cleanup gate tests (fix-INSPECTOR.md P0-2): a dry-run group deletes
// nothing and does not move its boundary, a pre-delete audit failure
// blocks the run, immune/unknown-author messages held back by the
// agent gate are counted in the outcome audit, and a failed chunk
// keeps the boundary at the last completed chunk.

type cleanupFake struct {
	top        int64
	deleted    []int64
	heldPer    int
	chunkErr   error
	failAtCall int // 1-based deleteChunk call that fails; 0 = never
	calls      int
	boundary   int64
	advanced   []int64
	notices    []string
	audits     []pgstore.AuditEntry
	auditErr   error
	events     []string
}

func (f *cleanupFake) worker() *Worker {
	return &Worker{
		log: logger.Nop(),
		auditWrite: func(ctx context.Context, e pgstore.AuditEntry) error {
			f.events = append(f.events, "audit:"+e.Metadata["outcome"].(string))
			if f.auditErr != nil {
				return f.auditErr
			}
			f.audits = append(f.audits, e)
			return nil
		},
	}
}

func (f *cleanupFake) deps() groupCleanupDeps {
	return groupCleanupDeps{
		discoverTop: func(ctx context.Context) (int64, error) { return f.top, nil },
		deleteChunk: func(ctx context.Context, ids []int64, decisionID string) (int, int, error) {
			f.calls++
			f.events = append(f.events, "delete")
			if f.failAtCall == f.calls {
				return 0, 0, f.chunkErr
			}
			f.deleted = append(f.deleted, ids...)
			return len(ids) - f.heldPer, f.heldPer, nil
		},
		advanceBoundary: func(ctx context.Context, boundary int64) error {
			f.boundary = boundary
			f.advanced = append(f.advanced, boundary)
			return nil
		},
		notify: func(ctx context.Context, req models.ActionRequest, outcome string) {
			f.notices = append(f.notices, outcome)
		},
	}
}

func cleanupSnap(boundary int64, dry bool) *groupsettings.Snapshot {
	snap := &groupsettings.Snapshot{GroupID: -100123}
	snap.Settings.GroupCleanupLastMessageID = boundary
	snap.Settings.DryRunEnabled = dry
	return snap
}

func TestGroupCleanup_DryRunDeletesNothingAndKeepsBoundary(t *testing.T) {
	f := &cleanupFake{top: 200}
	w := f.worker()
	w.runGroupCleanupCore(context.Background(), -100123, cleanupSnap(100, true), f.deps())
	if len(f.deleted) != 0 || f.calls != 0 {
		t.Fatalf("dry-run cleanup deleted %v", f.deleted)
	}
	if len(f.advanced) != 0 {
		t.Fatalf("dry-run cleanup moved boundary: %v", f.advanced)
	}
	if len(f.audits) != 1 || f.audits[0].Metadata["outcome"] != "refused_dry_run" {
		t.Fatalf("audits=%+v", f.audits)
	}
	if len(f.notices) != 1 || f.notices[0] != "refused_dry_run" {
		t.Fatalf("notices=%v", f.notices)
	}
	// Bootstrap in dry-run records no baseline either.
	f2 := &cleanupFake{top: 200}
	f2.worker().runGroupCleanupCore(context.Background(), -100123, cleanupSnap(0, true), f2.deps())
	if len(f2.advanced) != 0 || len(f2.deleted) != 0 {
		t.Fatalf("dry-run bootstrap advanced=%v deleted=%v", f2.advanced, f2.deleted)
	}
}

func TestGroupCleanup_DegradedSnapshotRefused(t *testing.T) {
	f := &cleanupFake{top: 200}
	snap := cleanupSnap(100, false)
	snap.Degraded = true
	f.worker().runGroupCleanupCore(context.Background(), -100123, snap, f.deps())
	if len(f.deleted) != 0 || len(f.advanced) != 0 {
		t.Fatalf("degraded snapshot cleanup deleted=%v advanced=%v", f.deleted, f.advanced)
	}
	if len(f.audits) != 1 || f.audits[0].Metadata["outcome"] != "refused_immunity_unknown" {
		t.Fatalf("audits=%+v", f.audits)
	}
}

func TestGroupCleanup_AuditBeforeDeleteAndFailureBlocks(t *testing.T) {
	f := &cleanupFake{top: 105, heldPer: 2}
	f.worker().runGroupCleanupCore(context.Background(), -100123, cleanupSnap(100, false), f.deps())
	// Order: started audit, delete, succeeded audit.
	if len(f.events) != 3 || f.events[0] != "audit:started" || f.events[1] != "delete" || f.events[2] != "audit:succeeded" {
		t.Fatalf("events=%v", f.events)
	}
	last := f.audits[len(f.audits)-1]
	if last.Metadata["held_back"] != 2 || last.Metadata["deleted"] != 3 {
		t.Fatalf("outcome audit meta=%v", last.Metadata)
	}
	if f.boundary != 105 {
		t.Fatalf("boundary=%d want 105", f.boundary)
	}

	f = &cleanupFake{top: 105, auditErr: errors.New("pg down")}
	f.worker().runGroupCleanupCore(context.Background(), -100123, cleanupSnap(100, false), f.deps())
	if f.calls != 0 || len(f.deleted) != 0 || len(f.advanced) != 0 {
		t.Fatalf("audit failure did not block: calls=%d deleted=%v advanced=%v", f.calls, f.deleted, f.advanced)
	}
}

func TestGroupCleanup_ChunkFailureKeepsBoundaryAtCompletedChunk(t *testing.T) {
	// Range 2..4501 = chunks [2,2001] [2002,4001] [4002,4501]; second fails.
	f := &cleanupFake{top: 4501, failAtCall: 2, chunkErr: errors.New("agent refused")}
	f.worker().runGroupCleanupCore(context.Background(), -100123, cleanupSnap(1, false), f.deps())
	if f.boundary != 2001 {
		t.Fatalf("boundary=%d want 2001 (end of first completed chunk)", f.boundary)
	}
	foundFailed := false
	for _, a := range f.audits {
		if a.Metadata["outcome"] == "failed" {
			foundFailed = true
		}
	}
	if !foundFailed || len(f.notices) == 0 {
		t.Fatalf("failed chunk not audited/notified: audits=%+v notices=%v", f.audits, f.notices)
	}
}

package actionworker

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/scheduler"
)

// messagecleanupmetrics.go is plan 015 Phase E's "shadow cleanup planner"
// (child plan 070) — item 1 of that phase ("resolve the policy and create
// the job, but don't execute the Telegram delete") was already true as a
// side effect of Phase D's own wiring (messagereceipt.go's
// recordMessageReceipt calls pg.CreateMessageReceipt, which creates a
// paired message_cleanup_jobs row when the resolved policy has a
// duration — nothing has ever consumed that table, so it has been
// "shadow" by construction since plan 065 landed). This file is item 2
// ("dashboard measures planned/due/expired projected") — a periodic,
// read-only sweep exposing pgstore.CleanupJobStats as three Prometheus
// gauges. Items 3-4 (compare against legacy auto-delete across all
// surfaces; run shadow for two weeks or an agreed sample volume) are
// inherently operational/longitudinal, not something a single code change
// can complete — they're what these gauges exist to make observable, not
// a gap left in this pass.
//
// Structurally a near-exact mirror of chatstatussweep.go/adminreconcile.go:
// self-rescheduling via the durable scheduler, disabled by default (a new
// periodic Postgres query across every group's jobs is exactly the kind
// of new-fleet-wide-behavior this codebase's established precedent gates
// behind explicit opt-in). Unlike those two sweeps, this one is purely a
// read — no group-cursor, no Telegram call, no settings write — so a
// single global COUNT query each tick is enough; there's no per-group
// state to rotate through.

const taskTypeMessageCleanupMetricsSweep = "message_cleanup_metrics_sweep"

// messageCleanupMetricsSweepDedupKey is fixed, not per-instance — same
// singleton-task idiom as chatStatusSweepDedupKey/adminReconcileDedupKey,
// so at most one sweep is ever pending regardless of how many
// action-worker replicas run.
const messageCleanupMetricsSweepDedupKey = "message_cleanup_metrics_sweep:singleton"

// handleMessageCleanupMetricsSweepTask refreshes the three shadow-planner
// gauges from a single read-only query, then reschedules itself. Any
// query failure is logged and skipped — matching handleChatStatusSweepTask/
// handleAdminReconcileTask's own "always keep going" discipline — since a
// missed metrics tick degrades observability, never moderation behavior.
func (w *Worker) handleMessageCleanupMetricsSweepTask(ctx context.Context, _ []byte) error {
	defer func() {
		if err := w.scheduler.Schedule(ctx, taskTypeMessageCleanupMetricsSweep, nil, time.Now().Add(w.messageCleanupMetricsSweepInterval), scheduler.WithDedupKey(messageCleanupMetricsSweepDedupKey)); err != nil {
			w.log.Warn("failed to reschedule message cleanup metrics sweep", logger.Error(err))
		}
	}()

	if w.pg == nil {
		return nil
	}

	stats, err := w.pg.CleanupJobStats(ctx, time.Now())
	if err != nil {
		w.log.Warn("message cleanup metrics sweep: CleanupJobStats failed", logger.Error(err))
		return nil
	}

	messageCleanupJobsPlanned.Set(float64(stats.Planned))
	messageCleanupJobsDue.Set(float64(stats.Due))
	messageCleanupJobsOverdue.Set(float64(stats.Overdue))
	return nil
}

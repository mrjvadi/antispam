package actionworker

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/userbotagent"
)

// groupcleanup.go implements پاکسازی گروه (2026-09-03, plan: "هر اجرا از
// آخرین اجرا پاک کند"): a self-rescheduling per-slot task, same shape as
// nightmode.go's TaskTypeNightModeCheck chain, that deletes every message
// sent in a group since the PREVIOUS cleanup run (whichever slot fired
// it) — not "the last N messages" and not anchored to a live command
// invocation the way /purge is (purge.go's own resolvePurgeRange needs a
// reply or a typed count; a scheduler fires with neither).
//
// ── The safety property this file exists to protect ──────────────────
//
// A cleanup run needs an upper bound (the newest message ID in the chat
// right now) and a lower bound (groupsettings.Settings.
// GroupCleanupLastMessageID, the durable boundary left by the previous
// run). Nothing in this codebase already tracks "the latest message ID
// per chat" — dispatcher/routemessage.go routes every message through
// without persisting a per-chat high-water mark anywhere, and adding a
// write on that hot path for a feature almost every group leaves off
// would be a real, permanent cost paid by every message in every group.
//
// Instead the upper bound is discovered LAZILY, only at fire time, only
// for a group that actually has a slot configured: services/userbot-pool's
// "read_recent" op already exists (client.ReadRecent — MessagesGetHistory
// with a small limit, no offset, which Telegram returns newest-first) and
// purge.go's own delegatePurgeToUserbot already proves the same userbot
// account can also execute the resulting delete via "delete_messages".
// That op is behind the agent's final gate (userbot-pool agentgate.go):
// this scheduler calls it with its explicit identity, and the agent
// resolves every message's author and holds back immune and
// unknown-author messages — a range whose authors cannot be verified
// is never deleted blind (fix-INSPECTOR.md P0-2). Dry-run groups are
// refused here before any delete, with audit and log-channel notice.
//
// The hard rule (explicit product requirement): if the boundary is
// unknown, or the upper bound can't be determined, THE RUN DOES NOTHING.
// It never falls back to "delete everything" or "delete the last N" —
// see runGroupCleanupOnce below, which returns before computing any
// range at all in both of those cases. A brand-new slot's very first fire
// always hits the "boundary unknown" branch: it records today's top
// message as the baseline and deletes nothing, precisely so enabling this
// feature can never delete a group's pre-existing history.

// groupCleanupCallTimeout bounds a userbot call made from this durable
// task handler — matches purge.go's own userbotCallTimeout (30s): a real
// MTProto round trip to a separate process, not a local computation.
const groupCleanupCallTimeout = 30 * time.Second

// groupCleanupReadRecentLimit asks for a few recent messages rather than
// just the newest one: ReadRecent silently drops non-*tg.Message items
// (service messages — joins/leaves/pins), so a limit of 1 could come back
// empty purely because the single newest history item happened to be a
// service message, even though real messages exist just below it. Taking
// the max ID across a small window is a cheap way to avoid that false
// "empty" reading in the common case. If every one of these is *also* a
// service message the run still safely skips (see groupCleanupDiscoverTop)
// rather than guessing — it only ever costs one extra cleanup cycle before
// catching up, never a wrong delete.
const groupCleanupReadRecentLimit = 5

// maxGroupCleanupRange is a hard sanity cap on how many message IDs a
// single run will ever attempt to delete, independent of the "unknown
// boundary" check above. The two failure modes are different: an unknown
// boundary means there is nothing safe to compute at all, while this cap
// guards against a computed range that is merely implausible (a stuck
// boundary from days of downtime, a clock/timezone misconfiguration,
// corrupted state) — in that case the honest response is to leave the
// boundary untouched and wait for an operator to look, not to silently
// delete a five-or-six-figure batch of messages or to silently truncate
// it to some arbitrary partial range.
const maxGroupCleanupRange = 20000

// groupCleanupTaskMatchesSettings mirrors nightModeTaskMatchesSettings
// exactly: a task retains the exact slot (hour) and timezone it was
// scheduled for, so removing that slot or changing its hour/timezone
// since this was scheduled stops the chain here instead of firing against
// stale configuration or starting a duplicate chain alongside a freshly
// scheduled one.
func groupCleanupTaskMatchesSettings(t models.GroupCleanupTask, hours []int, timezone string) bool {
	if t.Timezone != resolveTimezone(timezone) {
		return false
	}
	for _, h := range hours {
		if h == t.Hour {
			return true
		}
	}
	return false
}

// handleGroupCleanupTask is the durable-scheduler handler for
// models.TaskTypeGroupCleanup. Like handleNightModeCheckTask, it always
// reschedules its own next occurrence (as long as this exact slot is
// still configured) regardless of whether this particular fire actually
// deleted anything — a skipped run (no userbot present, boundary unknown,
// range implausibly large) is not a reason to stop the daily chain.
func (w *Worker) handleGroupCleanupTask(ctx context.Context, payload []byte) error {
	var t models.GroupCleanupTask
	if err := json.Unmarshal(payload, &t); err != nil {
		return fmt.Errorf("unmarshal group_cleanup task: %w", err)
	}
	if w.settings == nil {
		return nil
	}
	snap, err := w.settings.Get(ctx, t.GroupID)
	if err != nil {
		return err
	}
	s := snap.Settings
	if !groupCleanupTaskMatchesSettings(t, s.GroupCleanupHours, s.GroupCleanupTimezone) {
		return nil
	}

	w.runGroupCleanupOnce(ctx, t.GroupID)

	if w.scheduler != nil {
		nextAt := models.NextDailyHourOccurrence(time.Now(), t.Hour, resolveTimezone(t.Timezone))
		next := models.GroupCleanupTask{GroupID: t.GroupID, Hour: t.Hour, Timezone: resolveTimezone(t.Timezone)}
		if err := w.scheduler.Schedule(ctx, models.TaskTypeGroupCleanup, next, nextAt); err != nil {
			w.log.Warn("group cleanup: failed to reschedule next occurrence", logger.Error(err), logger.Int64("group_id", t.GroupID))
		}
	}
	return nil
}

// groupCleanupDecision is decideGroupCleanupRange's pure result — kept
// separate from runGroupCleanupOnce's I/O (settings read/write, userbot
// call, audit log) specifically so the safety rule itself is unit-testable
// with no mocking at all: see groupcleanup_test.go's
// TestDecideGroupCleanupRange_UnknownBoundaryDeletesNothing.
type groupCleanupDecision struct {
	bootstrap       bool  // boundary was unknown (<=0): record topID, delete nothing
	shouldDelete    bool  // a real, safe [start, end] range to delete
	rangeExceedsCap bool  // shouldDelete is false because of maxGroupCleanupRange, not "nothing new"
	start, end      int64 // valid only when shouldDelete
}

// decideGroupCleanupRange is the entire safety rule this feature exists to
// get right, isolated from every side effect: given the durable boundary
// left by the previous run (0/negative meaning "unknown") and the newest
// message ID discovered right now, decide what — if anything — is safe to
// delete. It NEVER returns shouldDelete=true when boundary is unknown,
// which is the one property this whole feature must never violate (see
// this file's own package doc comment).
func decideGroupCleanupRange(boundary, topID int64) groupCleanupDecision {
	if boundary <= 0 {
		return groupCleanupDecision{bootstrap: true}
	}
	if topID <= boundary {
		return groupCleanupDecision{}
	}
	if topID-boundary > maxGroupCleanupRange {
		return groupCleanupDecision{rangeExceedsCap: true}
	}
	return groupCleanupDecision{shouldDelete: true, start: boundary + 1, end: topID}
}

// groupCleanupChunkSize bounds one delete_messages call to the agent's
// own per-request cap (userbot-pool agentpolicy.go
// maxDeleteMessagesPerRequest). A larger range is deleted chunk by
// chunk, advancing the durable boundary only past chunks that actually
// completed, so a rate-limit or MTProto failure mid-range retries the
// remainder next slot instead of losing track of it.
const groupCleanupChunkSize = 2000

// groupCleanupDeps is runGroupCleanupCore's injectable surface:
// production wiring (runGroupCleanupOnce) binds the real userbot slot,
// settings store and log channel; tests substitute fakes so the
// dry-run / audit-before-delete / held-back behavior is proven with no
// live NATS, Postgres or Telegram.
type groupCleanupDeps struct {
	discoverTop func(ctx context.Context) (int64, error)
	// deleteChunk deletes ids through the userbot agent's final gate,
	// which resolves every author itself and holds back immune and
	// unknown-author messages; held reports how many it kept.
	deleteChunk     func(ctx context.Context, ids []int64, decisionID string) (deleted, held int, err error)
	advanceBoundary func(ctx context.Context, boundary int64) error
	notify          func(ctx context.Context, req models.ActionRequest, outcome string)
}

// groupCleanupRequest is the one ActionRequest shape every cleanup
// audit/log/outcome row carries: named producer, decision id, range.
func groupCleanupRequest(groupID, start, end int64) models.ActionRequest {
	return models.ActionRequest{GroupID: groupID, Action: models.ActionPurge,
		Reason:     fmt.Sprintf("group cleanup range %d-%d", start, end),
		Producer:   "scheduler/group-cleanup",
		DecisionID: fmt.Sprintf("group-cleanup:%d:%d:%d", groupID, start, end)}
}

// auditGroupCleanup writes one cleanup audit row; the caller decides
// whether its failure blocks (pre-delete: yes) or is only logged
// (outcome row after the fact).
func (w *Worker) auditGroupCleanup(ctx context.Context, req models.ActionRequest, outcome string, extra map[string]any) error {
	entry := w.auditEntryFor(ctx, req, 0, outcome, "ok", extra)
	entry.Action = "group_cleanup"
	return w.writeAudit(ctx, entry)
}

// refuseGroupCleanup records a cleanup run that must not delete
// (dry-run, unknown/degraded snapshot, agent refusal): audit row,
// structured log, log-channel notice, boundary untouched. A blocked
// cleanup is never silent and never advances past messages it did not
// delete.
func (w *Worker) refuseGroupCleanup(ctx context.Context, deps groupCleanupDeps, groupID int64, outcome string, extra map[string]any) {
	req := groupCleanupRequest(groupID, 0, 0)
	// Each refused fire is its own decision; a fixed 0-0 decision id
	// would dedup repeated refusals' outcome events into one.
	req.DecisionID = fmt.Sprintf("group-cleanup:%d:refused:%s:%d", groupID, outcome, time.Now().Unix())
	if extra == nil {
		extra = map[string]any{}
	}
	extra["scheduled"] = true
	if err := w.auditGroupCleanup(ctx, req, outcome, extra); err != nil && w.log != nil {
		w.log.Error("group cleanup: audit write failed for refused run",
			logger.Error(err), logger.Int64("group_id", groupID), logger.String("outcome", outcome))
	}
	if w.log != nil {
		w.log.Warn("group cleanup: run refused — nothing deleted, boundary unchanged",
			logger.Int64("group_id", groupID), logger.String("outcome", outcome))
	}
	if deps.notify != nil {
		deps.notify(ctx, req, outcome)
	}
	w.publishActionOutcome(ctx, req, outcome, "", 0)
}

// runGroupCleanupCore is one fire's discover-decide-delete sequence
// over an already-read snapshot. Safety order (fix-INSPECTOR.md P0-2,
// LAW-ANTISPAM-DETECT-01 / DRYRUN-01):
//
//   - Dry-run group: nothing is deleted and the boundary does not move
//     (not even a bootstrap baseline); the refusal is audited and
//     notified. A degraded/mismatched snapshot is unknown, same path.
//   - Unknown boundary: bootstrap baseline only, delete nothing.
//   - Real range: audit BEFORE the first delete, and an audit failure
//     blocks the whole run. The delete itself goes through the
//     userbot agent's final gate with this scheduler's explicit
//     identity; the agent resolves every message's author and holds
//     back immune (VIP/exempt/admin/creator/anonymous-admin) and
//     unknown-author messages, so a range delete can no longer sweep
//     an immune author's messages. Held-back counts land in the
//     outcome audit and the log-channel notice.
func (w *Worker) runGroupCleanupCore(ctx context.Context, groupID int64, snap *groupsettings.Snapshot, deps groupCleanupDeps) {
	if snap == nil || snap.Degraded || snap.GroupID != groupID {
		w.refuseGroupCleanup(ctx, deps, groupID, "refused_immunity_unknown", nil)
		return
	}
	if snap.Settings.DryRunEnabled {
		w.refuseGroupCleanup(ctx, deps, groupID, "refused_dry_run", nil)
		return
	}

	topID, err := deps.discoverTop(ctx)
	if err != nil {
		if w.log != nil {
			w.log.Warn("group cleanup: could not determine the current top message — skipping this run",
				logger.Error(err), logger.Int64("group_id", groupID))
		}
		return
	}
	boundary := snap.Settings.GroupCleanupLastMessageID
	decision := decideGroupCleanupRange(boundary, topID)

	if decision.bootstrap {
		// No baseline yet — never guess a lower bound, never delete
		// anything on "we don't know where history starts." Record
		// today's top as the baseline; deletion begins next run.
		if err := deps.advanceBoundary(ctx, topID); err != nil {
			if w.log != nil {
				w.log.Warn("group cleanup: failed to record initial boundary", logger.Error(err), logger.Int64("group_id", groupID))
			}
			return
		}
		if w.log != nil {
			w.log.Info("group cleanup: no prior boundary — recording baseline without deleting anything",
				logger.Int64("group_id", groupID), logger.Int64("boundary", topID))
		}
		return
	}

	if !decision.shouldDelete {
		if decision.rangeExceedsCap && w.log != nil {
			w.log.Warn("group cleanup: computed range exceeds the safety cap — skipping this run, boundary left unchanged",
				logger.Int64("group_id", groupID), logger.Int64("range", topID-boundary), logger.Int64("cap", maxGroupCleanupRange))
		}
		return
	}

	req := groupCleanupRequest(groupID, decision.start, decision.end)
	w.logActionStart(req)
	// Audit BEFORE any deletion; its failure blocks the run.
	if err := w.auditGroupCleanup(ctx, req, "started", map[string]any{
		"requested_count": decision.end - decision.start + 1,
		"start":           decision.start, "end": decision.end, "scheduled": true,
	}); err != nil {
		if w.log != nil {
			w.log.Error("group cleanup: pre-delete audit failed — run blocked, boundary unchanged",
				logger.Error(err), logger.Int64("group_id", groupID))
		}
		w.logActionEnd(req, "refused_audit_unavailable", err)
		return
	}

	totalDeleted, totalHeld := 0, 0
	completed := boundary
	for start := decision.start; start <= decision.end; start += groupCleanupChunkSize {
		end := min(start+groupCleanupChunkSize-1, decision.end)
		ids := make([]int64, 0, end-start+1)
		for id := start; id <= end; id++ {
			ids = append(ids, id)
		}
		deleted, held, err := deps.deleteChunk(ctx, ids,
			fmt.Sprintf("group-cleanup:%d:%d:%d", groupID, start, end))
		if err != nil {
			// Agent refusal (identity/chat/dry-run/unknown) or a
			// transport failure: stop here, keep the boundary at the
			// last completed chunk, audit + notify the refusal.
			if w.log != nil {
				w.log.Warn("group cleanup: delete chunk failed — boundary kept at last completed chunk",
					logger.Error(err), logger.Int64("group_id", groupID),
					logger.Int64("chunk_start", start), logger.Int64("chunk_end", end))
			}
			_ = w.auditGroupCleanup(ctx, req, "failed", map[string]any{
				"deleted": totalDeleted, "held_back": totalHeld,
				"failed_chunk_start": start, "failed_chunk_end": end,
				"error": err.Error(), "scheduled": true,
			})
			if deps.notify != nil {
				deps.notify(ctx, req, "failed")
			}
			w.publishActionOutcome(ctx, req, "failed", "", 0)
			w.logActionEnd(req, "failed", err)
			if completed > boundary {
				_ = deps.advanceBoundary(ctx, completed)
			}
			return
		}
		totalDeleted += deleted
		totalHeld += held
		completed = end
	}

	if err := w.auditGroupCleanup(ctx, req, "succeeded", map[string]any{
		"requested_count": decision.end - decision.start + 1,
		"deleted":         totalDeleted, "held_back": totalHeld,
		"start": decision.start, "end": decision.end, "scheduled": true,
	}); err != nil && w.log != nil {
		w.log.Error("group cleanup: outcome audit failed after delete",
			logger.Error(err), logger.Int64("group_id", groupID))
	}
	if deps.notify != nil {
		deps.notify(ctx, req, "succeeded")
	}
	w.publishActionOutcome(ctx, req, "succeeded", "ok", 0)
	w.logActionEnd(req, "succeeded", nil)

	if err := deps.advanceBoundary(ctx, topID); err != nil && w.log != nil {
		w.log.Warn("group cleanup: delete succeeded but advancing the boundary failed — next run may re-attempt this range",
			logger.Error(err), logger.Int64("group_id", groupID))
	}
}

// runGroupCleanupOnce wires runGroupCleanupCore to the real stores and
// userbot slot for one fire. Every early return is a deliberate "do
// nothing this round, try again next slot" — never a partial or
// best-guess delete.
func (w *Worker) runGroupCleanupOnce(ctx context.Context, groupID int64) {
	if w.pg == nil || w.js == nil || w.settings == nil {
		return
	}

	slots, err := w.pg.FindUserbotSlotsInGroup(ctx, groupID)
	if err != nil {
		w.log.Warn("group cleanup: userbot presence lookup failed — skipping this run", logger.Error(err), logger.Int64("group_id", groupID))
		return
	}
	if len(slots) == 0 {
		// No helper/userbot account in this group: no way to discover
		// the top message or execute a bulk MTProto delete. Skip; the
		// next configured slot tries again.
		w.log.Info("group cleanup: no userbot present in this group — skipping this run", logger.Int64("group_id", groupID))
		return
	}
	slot := slots[0]

	snap, err := w.settings.Get(ctx, groupID)
	if err != nil {
		w.log.Warn("group cleanup: settings read failed — skipping this run", logger.Error(err), logger.Int64("group_id", groupID))
		return
	}

	deps := groupCleanupDeps{
		discoverTop: func(ctx context.Context) (int64, error) {
			return w.groupCleanupDiscoverTop(ctx, slot, groupID)
		},
		deleteChunk: func(ctx context.Context, ids []int64, decisionID string) (int, int, error) {
			payload := map[string]any{"chat_id": groupID, "message_ids": ids}
			identity := userbotagent.Identity{
				Caller:     "scheduler/group-cleanup",
				Reason:     fmt.Sprintf("scheduled group cleanup %d-%d", ids[0], ids[len(ids)-1]),
				DecisionID: decisionID,
			}
			respPayload, err := userbotagent.CallAs(ctx, w.js, slot, "delete_messages", payload, identity, groupCleanupCallTimeout)
			if err != nil {
				return 0, 0, err
			}
			var resp struct {
				Deleted  int `json:"deleted"`
				HeldBack int `json:"held_back"`
			}
			if err := json.Unmarshal(respPayload, &resp); err != nil {
				return 0, 0, fmt.Errorf("unmarshal delete_messages response: %w", err)
			}
			return resp.Deleted, resp.HeldBack, nil
		},
		advanceBoundary: func(ctx context.Context, boundary int64) error {
			_, err := w.settings.UpdateSettings(ctx, groupID, func(s *groupsettings.Settings) {
				s.GroupCleanupLastMessageID = boundary
			})
			return err
		},
		notify: func(ctx context.Context, req models.ActionRequest, outcome string) {
			w.forwardToLogChannel(ctx, req, 0, outcome)
		},
	}
	w.runGroupCleanupCore(ctx, groupID, snap, deps)
}

// groupCleanupDiscoverTop asks slot's userbot account for the newest
// message ID currently in groupID via "read_recent" — see this file's own
// package doc comment for why this, rather than a per-message write on the
// hot path, is the upper bound this feature uses. Returns an error (never
// a guessed value) when the account can't be reached or returned no real
// messages at all — the caller treats that exactly like "boundary
// unknown": skip this run.
func (w *Worker) groupCleanupDiscoverTop(ctx context.Context, slot string, groupID int64) (int64, error) {
	payload := map[string]any{"chat_id": groupID, "limit": groupCleanupReadRecentLimit}
	respPayload, err := userbotagent.Call(ctx, w.js, slot, "read_recent", payload, groupCleanupCallTimeout)
	if err != nil {
		return 0, err
	}
	var resp struct {
		Messages []struct {
			ID int `json:"id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(respPayload, &resp); err != nil {
		return 0, fmt.Errorf("unmarshal read_recent response: %w", err)
	}
	var top int64
	for _, m := range resp.Messages {
		if int64(m.ID) > top {
			top = int64(m.ID)
		}
	}
	if top == 0 {
		return 0, fmt.Errorf("read_recent returned no usable messages")
	}
	return top, nil
}

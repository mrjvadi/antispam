package actionworker

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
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
// account can also execute the resulting delete via "delete_messages"
// (Client.DeleteMessages chunks internally, so an arbitrarily large range
// is safe to hand it in one call). Reusing that exact pair of ops means
// this feature needs no new userbot-pool capability at all.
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

// runGroupCleanupOnce does the actual discover-then-delete work for one
// fire. Every early return below is a deliberate "do nothing this round,
// try again next slot" — never a partial/best-guess delete.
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
		// No helper/userbot account currently in this group — there is no
		// way to discover the current top message or execute a bulk
		// MTProto delete (the Bot-API path purge.go falls back to for a
		// small, explicitly-requested purge has no equivalent here: this
		// feature has no admin watching to tell "only did the last 100").
		// Skip silently; the next configured slot tries again.
		w.log.Info("group cleanup: no userbot present in this group — skipping this run", logger.Int64("group_id", groupID))
		return
	}
	slot := slots[0]

	topID, err := w.groupCleanupDiscoverTop(ctx, slot, groupID)
	if err != nil {
		w.log.Warn("group cleanup: could not determine the current top message — skipping this run",
			logger.Error(err), logger.Int64("group_id", groupID))
		return
	}

	snap, err := w.settings.Get(ctx, groupID)
	if err != nil {
		w.log.Warn("group cleanup: settings read failed — skipping this run", logger.Error(err), logger.Int64("group_id", groupID))
		return
	}
	boundary := snap.Settings.GroupCleanupLastMessageID
	decision := decideGroupCleanupRange(boundary, topID)

	if decision.bootstrap {
		// No baseline yet (first slot ever configured for this group, or
		// its very first fire) — THE SINGLE MOST IMPORTANT SAFETY BRANCH
		// in this file: never guess a lower bound, never delete anything
		// on the strength of "we don't know where history starts." Just
		// record today's top as the new baseline; deletion begins from the
		// NEXT run onward.
		if _, err := w.settings.UpdateSettings(ctx, groupID, func(s *groupsettings.Settings) {
			s.GroupCleanupLastMessageID = topID
		}); err != nil {
			w.log.Warn("group cleanup: failed to record initial boundary", logger.Error(err), logger.Int64("group_id", groupID))
			return
		}
		w.log.Info("group cleanup: no prior boundary — recording baseline without deleting anything",
			logger.Int64("group_id", groupID), logger.Int64("boundary", topID))
		return
	}

	if !decision.shouldDelete {
		if decision.rangeExceedsCap {
			w.log.Warn("group cleanup: computed range exceeds the safety cap — skipping this run, boundary left unchanged",
				logger.Int64("group_id", groupID), logger.Int64("range", topID-boundary), logger.Int64("cap", maxGroupCleanupRange))
		}
		return // either nothing new since the previous run, or the cap fired above
	}

	ids := make([]int64, 0, decision.end-decision.start+1)
	for id := decision.start; id <= decision.end; id++ {
		ids = append(ids, id)
	}

	payload := map[string]any{"chat_id": groupID, "message_ids": ids}
	if _, err := userbotagent.Call(ctx, w.js, slot, "delete_messages", payload, groupCleanupCallTimeout); err != nil {
		w.log.Warn("group cleanup: delete_messages call failed — boundary left unchanged so this range is retried next run",
			logger.Error(err), logger.Int64("group_id", groupID), logger.Int64("count", int64(len(ids))))
		return
	}

	if _, err := w.settings.UpdateSettings(ctx, groupID, func(s *groupsettings.Settings) {
		s.GroupCleanupLastMessageID = topID
	}); err != nil {
		w.log.Warn("group cleanup: delete succeeded but advancing the boundary failed — next run may re-attempt this range",
			logger.Error(err), logger.Int64("group_id", groupID))
	}

	if w.pg != nil {
		_ = w.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
			GroupID: groupID,
			Action:  "group_cleanup",
			Reason:  fmt.Sprintf("deleted messages %d-%d", boundary+1, topID),
			Metadata: map[string]any{
				"count": len(ids), "start": boundary + 1, "end": topID,
			},
		})
	}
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

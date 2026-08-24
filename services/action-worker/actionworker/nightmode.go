package actionworker

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// handleNightModeCheckTask is the durable-scheduler handler for
// models.TaskTypeNightModeCheck (plan 008 §11.2) — a self-rescheduling
// task: executes exactly the transition (lock or reopen) it was scheduled
// for, then computes and schedules the *next* one. If Night Mode was
// disabled since this was scheduled, the chain simply stops here (no
// reschedule) rather than needing an explicit cancellation mechanism.
func (w *Worker) handleNightModeCheckTask(ctx context.Context, payload []byte) error {
	var t models.NightModeCheckTask
	if err := json.Unmarshal(payload, &t); err != nil {
		return fmt.Errorf("unmarshal night_mode_check task: %w", err)
	}
	if w.settings == nil {
		return nil
	}
	snap, err := w.settings.Get(ctx, t.GroupID)
	if err != nil {
		return err
	}
	s := snap.Settings
	if !s.NightModeEnabled {
		return nil
	}
	// Reconfiguring Auto Lock creates a new schedule chain. A task retains
	// the schedule revision it was created for so an older pending task can
	// neither apply the wrong transition nor start a duplicate chain.
	if !nightModeTaskMatchesSettings(t, s.NightModeStartHour, s.NightModeEndHour, s.NightModeTimezone) {
		return nil
	}

	// Emergency mode supersedes Night Mode (plan 008 §11.2: "تداخل با
	// Emergency Mode با state machine حل شود؛ emergency اولویت بالاتر
	// دارد") — a reopen transition during an active emergency is deferred
	// (rescheduled shortly) rather than dropped or forced through; a lock
	// transition is harmless to still apply since emergency never reopens
	// a group on its own.
	if !t.ShouldLock && w.store != nil {
		if active, _, err := w.store.EmergencyStatus(ctx, t.GroupID); err == nil && active {
			if w.scheduler != nil {
				_ = w.scheduler.Schedule(ctx, models.TaskTypeNightModeCheck, t, time.Now().Add(10*time.Minute))
			}
			return nil
		}
	}

	candidates, err := w.candidateBotsFor(ctx, models.ActionRequest{GroupID: t.GroupID})
	if err != nil {
		// Found 2026-08-15: this failure used to be swallowed entirely (no
		// log, no retry) — the scheduled lock/reopen for this tick was
		// simply lost, though the chain below still reschedules the *next*
		// tick normally, so the group only misses one transition rather
		// than getting stuck forever.
		w.log.Warn("night mode: candidate bot lookup failed — this transition will be skipped",
			logger.Error(err), logger.Int64("group_id", t.GroupID), logger.Bool("should_lock", t.ShouldLock))
	} else {
		var restore *groupsettings.ChatPermissionsSnapshot
		if !t.ShouldLock {
			restore = w.restorePermissionsFor(ctx, t.GroupID)
		}
		applied := false
		for _, botID := range candidates {
			w.botsMu.RLock()
			client, ok := w.bots[botID]
			w.botsMu.RUnlock()
			if !ok {
				continue
			}
			if client.setChatPermissions(ctx, t.GroupID, !t.ShouldLock, restore) == nil {
				applied = true
				break
			}
		}
		if !applied {
			w.log.Warn("night mode: no candidate bot could apply this transition — it will be skipped",
				logger.Int64("group_id", t.GroupID), logger.Bool("should_lock", t.ShouldLock))
		}
	}

	if w.scheduler != nil {
		nextAt, nextShouldLock := models.NextNightModeTransition(time.Now(), s.NightModeStartHour, s.NightModeEndHour, resolveTimezone(s.NightModeTimezone))
		nextTask := models.NightModeCheckTask{
			GroupID: t.GroupID, ShouldLock: nextShouldLock,
			StartHour: s.NightModeStartHour, EndHour: s.NightModeEndHour,
			Timezone: resolveTimezone(s.NightModeTimezone),
		}
		if err := w.scheduler.Schedule(ctx, models.TaskTypeNightModeCheck, nextTask, nextAt); err != nil {
			w.log.Warn("night mode: failed to reschedule next transition", logger.Error(err))
		}
	}
	return nil
}

func nightModeTaskMatchesSettings(t models.NightModeCheckTask, startHour, endHour int, timezone string) bool {
	return t.StartHour == startHour && t.EndHour == endHour && t.Timezone == resolveTimezone(timezone)
}

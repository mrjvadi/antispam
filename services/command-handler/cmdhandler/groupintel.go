package cmdhandler

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/enumwords"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// groupintel.go is Plan 011 §18 Phase C item 6's admin-facing surface
// (child plan 073) onto the local group-intelligence data
// services/group-intelligence/giservice.LocalProfile already assembles —
// but built as a read-only /groupintel command here instead of the
// master plan's own literal "HTTP endpoint" text, and instead of
// depending on giservice's own package (a separate Go module with no
// exported client). command-handler already depends on
// shared/redisstore, the same primitives LocalProfile itself reads
// (GIBucketSnapshot/GIContributorCount/GIHourBuckets) — so this command
// duplicates giservice's own small, pure windowBucket helper (10 lines,
// matching this project's own established precedent for cross-module
// pure-function duplication, e.g. redisstore's realVisibilityTestRedis
// doc comment) rather than depending on a whole separate service's
// internal package. Aggregate counts only, never raw message content —
// same minimized-exposure posture as LocalProfile itself.
//
// Deliberately narrower than LocalProfile: no Coverage/ObservationCoverage
// section (needs botregistry.Store, not currently a Handler dependency,
// and coverage semantics are subtle enough to deserve their own pass
// rather than a guessed-at debug-view rendering) and MediaMix is
// summarized to its top 3 kinds rather than the full map, to keep one
// Telegram message readable.

// groupIntelWindowBucketSize matches giservice's own default
// (GROUPINTEL_WINDOW_BUCKET_SIZE's default) — a fixed value here rather
// than a new env knob, since this is a read-only debug view, not a
// second production writer that needs to agree with the real one.
const groupIntelWindowBucketSize = 10 * time.Minute

// groupIntelWindowBucket mirrors giservice's own windowBucket(t, size) —
// duplicated, not imported (see this file's own package doc comment for
// why): a fixed-size, UTC-truncated bucket string. Must produce the exact
// same string giservice's own observeEventScript writer used for "now,"
// or this command would always read an empty snapshot.
func groupIntelWindowBucket(t time.Time) string {
	return t.UTC().Truncate(groupIntelWindowBucketSize).Format("2006-01-02T15-04")
}

// handleGroupIntelCommand renders a read-only snapshot of the current
// window's local group-intelligence data. Best-effort per field, matching
// LocalProfile's own tolerant-by-design posture — a missing contributor
// count or hour histogram degrades that one line, never the whole reply.
func (h *Handler) handleGroupIntelCommand(ctx context.Context, event models.CommandEvent) {
	lang := locale.DefaultLang
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		lang = locale.Lang(snap.Settings.Language)
	}

	var body string
	if h.redis == nil {
		body = locale.T(lang, "cmd.groupintel_unavailable")
	} else {
		wb := groupIntelWindowBucket(time.Now())
		snap, err := h.redis.GIBucketSnapshot(ctx, event.ChatID, wb)
		if err != nil {
			h.log.Warn("groupintel: bucket snapshot failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
			body = locale.T(lang, "cmd.groupintel_unavailable")
		} else {
			counts := parseGIBucketSnapshot(snap)

			var contributors int64
			if c, err := h.redis.GIContributorCount(ctx, event.ChatID, wb); err != nil {
				h.log.Warn("groupintel: contributor count failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
			} else {
				contributors = c
			}

			var peakHour string
			if hours, err := h.redis.GIHourBuckets(ctx, event.ChatID); err != nil {
				h.log.Warn("groupintel: hour buckets failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
			} else {
				peakHour = formatPeakHour(lang, hours)
			}

			body = renderGroupIntel(lang, wb, counts, contributors, peakHour)
		}
	}

	reply := models.ActionRequest{
		GroupID: event.ChatID,
		Action:  models.ActionSendMessage,
		Reason:  body,
	}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)

	cleanup := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}

// giCounts is the small subset of giservice.LocalProfile's fields this
// read-only command actually surfaces.
type giCounts struct {
	MessageCount, EditCount, ReplyCount, CommandCount, ForwardedCount, InlineBotCount int64
	MediaMix                                                                          map[string]int64
}

// parseGIBucketSnapshot mirrors giservice's own applyBucketSnapshot — same
// field-naming contract (message_count/edit_count/reply_count/
// command_count/forwarded_count/inline_bot_count/kind:<message_kind>),
// duplicated for the same cross-module reason as groupIntelWindowBucket.
func parseGIBucketSnapshot(snap map[string]string) giCounts {
	c := giCounts{MediaMix: map[string]int64{}}
	for field, raw := range snap {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			continue // defensive only — every field this script writes is HINCRBY'd, always an integer string
		}
		switch {
		case field == "message_count":
			c.MessageCount = n
		case field == "edit_count":
			c.EditCount = n
		case field == "reply_count":
			c.ReplyCount = n
		case field == "command_count":
			c.CommandCount = n
		case field == "forwarded_count":
			c.ForwardedCount = n
		case field == "inline_bot_count":
			c.InlineBotCount = n
		case strings.HasPrefix(field, "kind:"):
			c.MediaMix[strings.TrimPrefix(field, "kind:")] = n
		}
	}
	return c
}

// formatPeakHour picks the single busiest hour-of-week bucket (0-167,
// matching shared/groupintel.ExtractHourOfWeek's own encoding) — a full
// 168-value histogram has no readable one-line rendering, so this surfaces
// only the peak, not the whole distribution.
func formatPeakHour(lang locale.Lang, hours map[int]int64) string {
	if len(hours) == 0 {
		return locale.TPlain(lang, "cmd.groupintel_no_data")
	}
	bestHour, bestCount := 0, int64(-1)
	for h, n := range hours {
		if n > bestCount {
			bestHour, bestCount = h, n
		}
	}
	day := bestHour / 24
	hourOfDay := bestHour % 24
	// Weekday name comes from enumwords' "weekday" catalog
	// (config/locale/enums.yaml), not a locale.T()-only word list — moved
	// there 2026-08-18 at explicit user request, same reasoning as
	// calendar.go's month names: one catalog for both parsing a typed
	// weekday and displaying one, not two lists that could drift apart.
	dayName, _ := enumwords.DisplayWord("weekday", string(lang), strconv.Itoa(day))
	return locale.T(lang, "cmd.groupintel_peak_hour", dayName, hourOfDay, bestCount)
}

// topMediaKinds returns up to 3 highest-count media-kind labels, for a
// one-line summary rather than dumping the full MediaMix map.
func topMediaKinds(mix map[string]int64) []string {
	type kv struct {
		kind  string
		count int64
	}
	kvs := make([]kv, 0, len(mix))
	for k, v := range mix {
		if v > 0 {
			kvs = append(kvs, kv{k, v})
		}
	}
	sort.Slice(kvs, func(i, j int) bool {
		if kvs[i].count != kvs[j].count {
			return kvs[i].count > kvs[j].count
		}
		return kvs[i].kind < kvs[j].kind // stable tie-break, deterministic output
	})
	if len(kvs) > 3 {
		kvs = kvs[:3]
	}
	out := make([]string, len(kvs))
	for i, e := range kvs {
		out[i] = e.kind
	}
	return out
}

func renderGroupIntel(lang locale.Lang, windowBucket string, c giCounts, contributors int64, peakHour string) string {
	mediaLine := strings.Join(topMediaKinds(c.MediaMix), ", ")
	if mediaLine == "" {
		mediaLine = locale.TPlain(lang, "cmd.groupintel_no_data")
	}
	return locale.T(lang, "cmd.groupintel_report",
		windowBucket, c.MessageCount, c.EditCount, contributors,
		c.ReplyCount, c.CommandCount, c.ForwardedCount, c.InlineBotCount,
		mediaLine, peakHour,
	)
}

package msganalyzer

import (
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

// isExempt and matchFilter used to each cost their own Mongo query (plus,
// briefly, their own separate Redis caches) on every single text message.
// At the user's request ("همشون رو داخل یه چیزی می‌ذاریم... با یه
// ریکوئست کل اطلاعات یه گروه رو می‌تونیم بگیریم"), exemptions and
// filters now live inside the same per-group settings document/snapshot
// every call site here already fetches once (handle()'s `settings :=
// a.resolveSettings(...)`, AnalyzeWithSettings' own settings parameter) —
// so both are now pure, zero-I/O map lookups on a value the caller
// already has in hand. No ctx, no *Analyzer receiver, no store of any
// kind needed anymore.

// isExempt reports whether userID is exempt from message-analyzer's
// automated Rule Engine actions in this group (Rose's Approvals /
// DigiAnti's معاف — phase 3G).
func isExempt(settings groupsettings.Settings, userID int64) bool {
	_, ok := settings.Exemptions[strconv.FormatInt(userID, 10)]
	return ok
}

// isVIP reports whether userID has VIP status in this group (plan 089
// Phase 2, DigiAnti's اعضای ویژه) — same Rule-Engine immunity as isExempt,
// checked at every call site isExempt is (see VIPEntry's own doc comment
// for why this is a separate list rather than reusing Exemptions).
func isVIP(settings groupsettings.Settings, userID int64) bool {
	_, ok := settings.VIPs[strconv.FormatInt(userID, 10)]
	return ok
}

// isGroupAdmin reports whether userID is one of the group's real Telegram
// admins (groupsettings.Snapshot.Admins, kept in sync by action-worker's
// admin_reconcile_sweep — see adminreconcile.go). Same Rule-Engine
// immunity as isExempt/isVIP: "قفل فحش روی ادمین ها ... هم کار میکنه"
// (2026-08-29 live bug report) traced to this exact gap — every other
// competing bot this project studied treats admins as always exempt from
// locks ("Locks do not affect your admins"), but message-analyzer's
// pipeline never had admin-roster data at all: resolveSettings only ever
// forwarded Snapshot.Settings, dropping Snapshot.Admins on the floor.
// Checked wherever isExempt/isVIP are (handle/handleMedia), not inside
// AnalyzeWithSettings, since that pure function's signature is
// settings-only and used only by its own test — the two NATS consumers
// are the actual live enforcement path.
func isGroupAdmin(admins []groupsettings.Admin, userID int64) bool {
	now := time.Now()
	for _, a := range admins {
		if a.UserID != userID {
			continue
		}
		// An expired admin is not immune (fix-court category 1).
		return a.ExpiresAt == nil || !now.After(*a.ExpiresAt)
	}
	return false
}

// snapshotImmune is the shared three-state producer gate for a fetched
// snapshot, in the boolean shape this package's call sites use: true
// means "do not punish" — the user is immune (VIP, exempt, or
// non-expired admin/creator of this group) OR immunity is unknown
// (nil/degraded/default snapshot, zero target). Only a checked
// not-immune user returns false, so a degraded snapshot with default
// anti-spam-on settings and empty immunity lists can never produce a
// punitive action.
func snapshotImmune(snap *groupsettings.Snapshot, userID int64) bool {
	return groupsettings.ProducerImmunityInSnapshot(snap, 0, userID, time.Now()).State != groupsettings.ImmunityNotImmune
}

// matchFilter checks text against every blocked word/phrase configured for
// a group (DigiAnti's کلمات فیلتر), returning the matched trigger — a
// filter match means the message gets deleted, never replied to (see
// groupsettings.FilterEntry's own doc comment for the original,
// incorrect auto-reply design this replaced). Both text and trigger pass
// through groupsettings.NormalizeFilterText first, so Persian/Arabic glyph
// variants, tatweel, diacritics, zero-width joiners, and exaggerated repeated
// letters cannot bypass the substring match.
func matchFilter(settings groupsettings.Settings, text string) (trigger string, found bool) {
	if text == "" {
		return "", false
	}
	normalizedText := groupsettings.NormalizeFilterText(text)
	relaxedText := ""
	for trig := range settings.Filters {
		normalizedTrigger := groupsettings.NormalizeFilterText(trig)
		if normalizedTrigger != "" && strings.Contains(normalizedText, normalizedTrigger) {
			return trig, true
		}
		if groupsettings.FilterTriggerAllowsRelaxedMatch(trig) {
			if relaxedText == "" {
				relaxedText = groupsettings.NormalizeFilterMatchText(text)
			}
			relaxedTrigger := groupsettings.NormalizeFilterMatchText(trig)
			if relaxedTrigger != "" && strings.Contains(relaxedText, relaxedTrigger) {
				return trig, true
			}
		}
	}
	return "", false
}

func matchMediaFilter(settings groupsettings.Settings, fileUniqueID string) (groupsettings.MediaFilterEntry, bool) {
	if fileUniqueID == "" {
		return groupsettings.MediaFilterEntry{}, false
	}
	entry, ok := settings.MediaFilters[fileUniqueID]
	return entry, ok
}

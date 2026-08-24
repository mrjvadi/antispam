package cmdhandler

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// TestManualModerationActions_ExcludesBulkAndRangeActions locks in the
// user's own call (2026-08-18): "بعضی از کامند ها نیازی به یاد گیری نیست
// مثل purge چون برای حذف تعدادی پیام هست".
//
// A purge deletes a range of messages and sweeps up whatever else was in
// it — innocent conversation included — and expresses no judgement about
// any individual. Learning from it would teach the system that ordinary
// chat is spam, which is the worst possible false-positive source: it
// would poison both this group's blacklist suggestions and, via the
// universal miner, every other group's.
func TestManualModerationActions_ExcludesBulkAndRangeActions(t *testing.T) {
	for _, action := range []models.ActionType{
		models.ActionPurge,
		models.ActionDelete,
	} {
		if manualModerationActions[action] {
			t.Errorf("%q must never be a learning signal — it acts on a message range, not on a person", action)
		}
	}
}

// TestManualModerationActions_ExcludesReversals guards the other
// direction: a reversal means the bot was WRONG, and is mined separately
// as the false-positive signal. Counting it here would invert its meaning
// and teach the system that exonerated content was spam.
func TestManualModerationActions_ExcludesReversals(t *testing.T) {
	for _, action := range []models.ActionType{
		models.ActionUnban,
		models.ActionUnlock, // unmute — see models' own doc comment
	} {
		if manualModerationActions[action] {
			t.Errorf("%q is a reversal (the bot was wrong) and must never count as evidence of bad content", action)
		}
	}
}

// TestManualModerationActions_IncludesPersonScopedActions pins the
// positive half, so a future refactor cannot quietly empty the map and
// silently switch learning off.
func TestManualModerationActions_IncludesPersonScopedActions(t *testing.T) {
	for _, action := range []models.ActionType{
		models.ActionBan,
		models.ActionMute,
		models.ActionKick,
		models.ActionWarn,
	} {
		if !manualModerationActions[action] {
			t.Errorf("%q is a judgement about a person and should be a learning signal", action)
		}
	}
}

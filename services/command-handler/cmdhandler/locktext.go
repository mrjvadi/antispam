package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/botregistry"
	"github.com/mrjvadi/antispamV2/shared/enumwords"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// lockAllWords/lockNameWords used to be hand-maintained fa/en maps
// directly in this file — replaced 2026-08-18 at explicit user request
// ("بعد که میخوایم زبان اضافه کنیم خیلی به هم ریخته میشه"): a hardcoded
// map here meant every future language needed a Go source edit. Both now
// come from settings/enums.json (shared/enumwords) — "lock_scope.all" for
// the whole-group qualifier, "lock_name.<key>" for each lockToggles entry
// (deliberately a separate, fixed catalog rather than derived from
// /panel's button labels — those are free to be multi-word/reformatted
// for readability without this parsing breaking, and a stable short word
// is easier to type/recall than an exact label match anyway).

// isLockAllWord reports whether word is the explicit whole-group
// qualifier. An empty argument never matches: bare "قفل"/"باز" must never
// close or reopen a group accidentally; admins must type "قفل گروه" or
// "باز کردن گروه" ("lock group"/"unlock group").
func isLockAllWord(word string) bool {
	value, ok := enumwords.Resolve("lock_scope", word)
	return ok && value == "all"
}

// resolveLockToggleWord looks up a single typed word against the
// lock_name catalog and, if recognized, returns the matching lockToggles
// entry.
func resolveLockToggleWord(word string) (*panelToggle, bool) {
	key, ok := enumwords.Resolve("lock_name", word)
	if !ok {
		return nil, false
	}
	// Every lock table, not just the top-level one. When the locks page
	// grew sub-sections (2026-08-22) the text and service locks moved into
	// their own slices, and a lookup that only scanned lockToggles silently
	// stopped resolving «قفل لینک», «قفل هشتگ», «قفل سرویس» and eleven
	// others — the typed form of exactly the locks people type most.
	// findToggle already searches all of them, so reuse it rather than
	// keeping a second list that can fall behind again.
	if toggle, _, _ := findToggle(key); toggle != nil {
		return toggle, true
	}
	return nil, false
}

// topicQualifierSuffixes (2026-08-18, explicit user request — "یک تاپیک
// تبلیغات آزاده ولی تو تاپیک دیگه نیست") mark "قفل <name> این تاپیک"/
// "unlock <name> topic" as a per-topic override instead of a group-wide
// change. Checked as a trailing phrase so the lock name itself still
// resolves via resolveLockToggleWord's normal single-word lookup once the
// qualifier is stripped.
var topicQualifierSuffixes = []string{"این تاپیک", "این‌تاپیک", "topic", "here"}

// splitTopicQualifier strips a trailing topic-qualifier phrase from args,
// reporting whether one was present. Safe to compare against
// strings.ToLower(trimmed) and slice the original by the same byte
// length: every suffix here is either plain ASCII (case-folds without
// changing byte length) or Persian (no case folding at all).
func splitTopicQualifier(args string) (remainder string, topicScoped bool) {
	trimmed := strings.TrimSpace(args)
	lowered := strings.ToLower(trimmed)
	for _, suffix := range topicQualifierSuffixes {
		if strings.HasSuffix(lowered, suffix) {
			return strings.TrimSpace(trimmed[:len(trimmed)-len(suffix)]), true
		}
	}
	return trimmed, false
}

// handleLockNameCommandForTopic mirrors handleLockNameCommand but writes
// into TopicOverrides[topicID][toggle.Key] instead of the group-wide
// field. Deliberately skips the delete-capability pre-check
// handleLockNameCommand does before enabling a lock (that check exists to
// auto-disable a newly-enabled GROUP-WIDE lock the bot can't actually
// enforce anywhere; a per-topic override being unenforceable isn't
// materially different from any other setting the bot temporarily can't
// act on, and isn't worth duplicating that whole branch for).
func (h *Handler) handleLockNameCommandForTopic(ctx context.Context, event models.CommandEvent, toggle *panelToggle, locked bool, topicID int64) {
	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		if s.TopicOverrides == nil {
			s.TopicOverrides = map[int64]map[string]bool{}
		}
		if s.TopicOverrides[topicID] == nil {
			s.TopicOverrides[topicID] = map[string]bool{}
		}
		s.TopicOverrides[topicID][toggle.Key] = locked
	})
	if err != nil {
		h.log.Error("lock-by-name (topic): settings update failed", logger.Error(err),
			logger.Int64("group_id", event.ChatID), logger.Int64("topic_id", topicID), logger.String("key", toggle.Key))
		return
	}

	lang := locale.Lang(after.Settings.Language)
	label := toggle.Label(lang)
	key := "cmd.locktopic_off"
	if locked {
		key = "cmd.locktopic_on"
	}
	confirm := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, key, label)}
	h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)
	h.cleanupCommandMessage(ctx, event)

	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID,
		ActorID: event.UserID,
		Action:  "locktopic",
		Reason:  fmt.Sprintf("topic %d: %s -> %v", topicID, toggle.Key, locked),
	})
}

// resolveLockCommand classifies what follows the lock/unlock verb. A group
// qualifier authorizes the whole-group action, a known lock name selects one
// setting, and empty/unknown text is rejected. Keeping this decision in one
// pure helper makes the "bare قفل does nothing" safety rule directly testable.
func resolveLockCommand(args string) (toggle *panelToggle, groupWide, ok bool) {
	if isLockAllWord(args) {
		return nil, true, true
	}
	toggle, ok = resolveLockToggleWord(args)
	return toggle, false, ok
}

// handleLockNameCommand implements "قفل <نام قفل>"/"lock <name>" (turn one
// specific lock on) and "آزاد <نام قفل>"/"unlock <name>" (turn it back
// off) — the actual feature behind a real bug found 2026-08-13: locks
// could previously only be toggled via /panel's buttons, and typing
// "قفل هشتگ" as plain text (a Persian trigger word needs no "/" prefix)
// used to silently close the WHOLE group instead, discarding "هشتگ"
// entirely (see handler.go's own dispatch site for the full story).
// locked reports which direction this call applies (true = enable this
// lock, false = disable it) so the confirmation text matches.
func (h *Handler) handleLockNameCommand(ctx context.Context, event models.CommandEvent, toggle *panelToggle, locked bool) {
	before, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		h.log.Error("lock-by-name: settings read failed", logger.Error(err),
			logger.Int64("group_id", event.ChatID), logger.String("key", toggle.Key))
		return
	}

	if locked && toggleRequiresDelete(toggle.Key) && h.bots != nil {
		candidates, candidateErr := h.bots.CandidateActionBots(ctx, event.ChatID, botregistry.CapDelete)
		if candidateErr != nil {
			h.log.Error("lock-by-name: delete capability check failed", logger.Error(candidateErr),
				logger.Int64("group_id", event.ChatID), logger.String("key", toggle.Key))
			return
		}
		if len(candidates) == 0 {
			if toggle.Get(before.Settings) {
				if _, updateErr := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
					toggle.Set(s, false)
				}); updateErr != nil {
					h.log.Error("lock-by-name: failed to disable unusable lock", logger.Error(updateErr),
						logger.Int64("group_id", event.ChatID), logger.String("key", toggle.Key))
					return
				}
			}
			lang := locale.Lang(before.Settings.Language)
			label := toggle.Label(lang)
			confirm := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage,
				Reason: locale.T(lang, "cmd.lock_disabled_no_delete_permission", label)}
			h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)
			h.cleanupCommandMessage(ctx, event)
			return
		}
	}

	// "قفل فوروارد" special case (2026-08-29, forwardlockmode.go): show the
	// 3-mode inline picker instead of toggling straight on, deferring the
	// actual enable until an admin picks a mode. Placed AFTER the
	// delete-capability check above (so a bot that can't actually enforce
	// the lock still gets the existing "no delete permission" message, not
	// a picker promising a lock it can't enforce) and BEFORE the
	// already-on short-circuit below (so an admin can retype
	// "قفل فوروارد" to change an already-active lock's mode, rather than
	// being told it's already on and getting no picker at all). Every
	// other toggle, and فوروارد's own unlock direction, fall straight
	// through to the unchanged code below — see
	// wantsForwardLockModePicker's own doc comment.
	if wantsForwardLockModePicker(toggle.Key, locked) {
		h.publishForwardLockModePicker(ctx, event, locale.Lang(before.Settings.Language))
		h.cleanupCommandMessage(ctx, event)
		return
	}

	if toggle.Get(before.Settings) == locked {
		lang := locale.Lang(before.Settings.Language)
		label := toggle.Label(lang)
		key := "cmd.lock_name_already_off"
		if locked {
			key = "cmd.lock_name_already_on"
		}
		confirm := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, key, label)}
		h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)
		h.cleanupCommandMessage(ctx, event)
		return
	}

	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		toggle.Set(s, locked)
	})
	if err != nil {
		h.log.Error("lock-by-name: settings update failed", logger.Error(err),
			logger.Int64("group_id", event.ChatID), logger.String("key", toggle.Key))
		return
	}

	lang := locale.Lang(after.Settings.Language)
	label := toggle.Label(lang)
	key := "cmd.lock_name_off"
	if locked {
		key = "cmd.lock_name_on"
	}
	confirm := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, key, label)}
	h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)

	cleanup := models.ActionRequest{
		GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID,
		Action: models.ActionDelete, Reason: "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}

func toggleRequiresDelete(key string) bool {
	switch key {
	// "tabchi" joins this list 2026-08-18: like botjoin/botadder it bans a
	// person rather than deleting a message, so requiring delete rights
	// before it can be enabled would refuse a lock the bot can in fact
	// enforce.
	case "botjoin", "botadder", "tabchi", "share_patterns", "honeypot", "welcome", "captcha", "skip_verified", "forced_add", "goodbye":
		return false
	default:
		return true
	}
}

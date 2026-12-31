package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// paneladvreport.go makes «گزارش تخلف» a real control instead of the static
// guidance screen it used to be (paneladvanced.go's renderAdvInfoRoute).
//
// The «گزارش» reply-command itself (report.go) has existed and worked for a
// long time — what did not exist was any configuration for it: it always
// ran, and always notified by @-mentioning every human admin in the group.
// DigiAnti's own equivalent screen has a master switch plus two independent
// notification modes, so this screen exposes exactly those three, backed by
// three new groupsettings fields of the same names.
//
// Defaults, and why they are not all "off": ReportEnabled and
// ReportTagAdmins describe behavior that is ALREADY live in every group, so
// they are *bool and resolve nil-as-true (see their own doc comments) —
// shipping them as plain false-by-default bools would have switched off a
// working command for every group on deploy, which is the exact opposite of
// what this project's opt-in rule is for. ReportNotifyOwner is the one
// genuinely new behavior (a DM to the group's creator) and it IS plainly
// off by default, for every existing group, until an admin presses it here.
//
// Writes go straight through h.settings.UpdateSettings + an audit entry
// rather than parseSettingsCommand: these three fields have no typed
// «تنظیم …» command to stay in sync with, the same situation
// paneladvpermissions.go is in.

// reportToggleKey names one of this screen's three switches in a callback.
const (
	reportToggleMaster      = "toggle"
	reportToggleTagAdmins   = "tag"
	reportToggleNotifyOwner = "owner"
)

func (h *Handler) renderReportViolationEditScreen(lang locale.Lang, settings groupsettings.Settings) (text, markup string) {
	enabled := settings.ReportViolationEnabled()
	tagAdmins := settings.ReportTagAdminsEnabled()

	body := locale.T(lang, "cmd.panel_adv_info_report_violation",
		onOffLabel(lang, enabled), onOffLabel(lang, tagAdmins), onOffLabel(lang, settings.ReportNotifyOwner))

	rows := [][]inlineButton{{advToggleButton(lang, "cmd.panel_adv_report_master", panelAdvReportPrefix+reportToggleMaster, enabled)}}
	// The two notification modes only mean anything while reporting is on —
	// hidden rather than shown-and-inert when the master switch is off, the
	// same "don't render a button that can't do anything" rule
	// paneladvtextlength.go's stepper row already follows.
	if enabled {
		rows = append(rows,
			[]inlineButton{advToggleButton(lang, "cmd.panel_adv_report_tag_admins", panelAdvReportPrefix+reportToggleTagAdmins, tagAdmins)},
			[]inlineButton{advToggleButton(lang, "cmd.panel_adv_report_notify_owner", panelAdvReportPrefix+reportToggleNotifyOwner, settings.ReportNotifyOwner)},
		)
	}
	rows = append(rows, advInfoBack(lang))
	return body, marshalKeyboard(rows)
}

// advToggleButton renders one labelled on/off button with this panel's
// shared toggle styling — the same style/icon pair every advCellToggle and
// paneladvpermissions.go button already uses, so a boolean switch looks
// identical wherever it appears.
func advToggleButton(lang locale.Lang, labelKey, callbackData string, on bool) inlineButton {
	return inlineButton{
		Text:              locale.TPlain(lang, labelKey),
		CallbackData:      callbackData,
		Style:             toggleButtonStyle(on),
		IconCustomEmojiID: toggleIconCustomEmojiID(on),
	}
}

// handleReportEditRoute applies one press from renderReportViolationEditScreen.
func (h *Handler) handleReportEditRoute(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, data string) (text, markup, toast string, handled bool) {
	key := strings.TrimPrefix(data, panelAdvReportPrefix)

	before, err := h.settings.Get(ctx, targetGroupID)
	if err != nil {
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}

	var field string
	var newValue bool
	var mutate func(*groupsettings.Settings)
	switch key {
	case reportToggleMaster:
		newValue = !before.Settings.ReportViolationEnabled()
		field = "report_enabled"
		mutate = func(s *groupsettings.Settings) { s.ReportEnabled = &newValue }
	case reportToggleTagAdmins:
		newValue = !before.Settings.ReportTagAdminsEnabled()
		field = "report_tag_admins"
		mutate = func(s *groupsettings.Settings) { s.ReportTagAdmins = &newValue }
	case reportToggleNotifyOwner:
		newValue = !before.Settings.ReportNotifyOwner
		field = "report_notify_owner"
		mutate = func(s *groupsettings.Settings) { s.ReportNotifyOwner = newValue }
	default:
		return "", "", "", false
	}

	after, err := h.settings.UpdateSettings(ctx, targetGroupID, mutate)
	if err != nil {
		h.log.Error("panel: report settings update failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: targetGroupID, ActorID: actorID,
		Action:   "settings_change:" + field,
		Reason:   fmt.Sprintf("panel: %s -> %v", field, newValue),
		Metadata: map[string]any{"field": field, "new": newValue, "version": after.Version, "source": "panel"},
	}); err != nil {
		return "", "", auditFailureText(lang), true
	}

	text, markup = h.renderReportViolationEditScreen(lang, after.Settings)
	return text, markup, locale.TPlain(lang, "cmd.panel_adv_report_updated"), true
}

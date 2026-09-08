package cmdhandler

import (
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
)

// paneladvreport_test.go covers the two capabilities built 2026-09-03 on top
// of the "make these buttons real" pass: «گزارش تخلف»'s new settings
// (paneladvreport.go + report.go) and «حداقل طول متن» (paneladvtextlength.go
// + rules.ShortTextRule). Same convention as paneladvedit_test.go: only pure
// render/helper functions are exercised — this package has no in-memory
// groupsettings fake, so the write paths are covered by build+vet+the rest of
// the suite.

// TestReportSettingsDefaultToTodaysLiveBehavior is the important one: this
// pass added fields to a command that has been running unconditionally in
// every production group for a long time. A group that has never touched
// these settings must keep reporting exactly as before — and the one
// genuinely new behavior (DMing the owner) must be off.
func TestReportSettingsDefaultToTodaysLiveBehavior(t *testing.T) {
	// A pre-existing group's document: none of the three keys was ever
	// written, so they decode to their zero values.
	var untouched groupsettings.Settings
	if !untouched.ReportViolationEnabled() {
		t.Error("an untouched group must still have reporting enabled — nil ReportEnabled means 'keep today's behavior'")
	}
	if !untouched.ReportTagAdminsEnabled() {
		t.Error("an untouched group must still tag admins — nil ReportTagAdmins means 'keep today's behavior'")
	}
	if untouched.ReportNotifyOwner {
		t.Error("the owner DM is new behavior and must ship off for every existing group")
	}

	// A brand-new group gets the same answers.
	fresh := groupsettings.DefaultSettings()
	if !fresh.ReportViolationEnabled() || !fresh.ReportTagAdminsEnabled() || fresh.ReportNotifyOwner {
		t.Errorf("DefaultSettings report defaults = (%v, %v, %v), want (true, true, false)",
			fresh.ReportViolationEnabled(), fresh.ReportTagAdminsEnabled(), fresh.ReportNotifyOwner)
	}

	// And an explicit false really does turn each off (the pointer isn't
	// collapsing back to the nil default).
	off := false
	explicit := groupsettings.Settings{ReportEnabled: &off, ReportTagAdmins: &off}
	if explicit.ReportViolationEnabled() || explicit.ReportTagAdminsEnabled() {
		t.Error("an explicit false must switch reporting/tagging off")
	}
}

// TestReportEditScreenHidesModesWhileReportingIsOff pins the screen shape:
// the master switch is always there; the two notification modes only appear
// while reporting is actually on.
func TestReportEditScreenHidesModesWhileReportingIsOff(t *testing.T) {
	h := testRedesignHandler()

	_, defaultMarkup := h.renderReportViolationEditScreen(locale.Fa, groupsettings.Settings{})
	defaultKB := decodePanelMarkup(t, defaultMarkup)
	for _, key := range []string{reportToggleMaster, reportToggleTagAdmins, reportToggleNotifyOwner} {
		if !hasCallback(defaultKB, panelAdvReportPrefix+key) {
			t.Errorf("default (reporting on) screen missing toggle %q", key)
		}
	}

	off := false
	_, offMarkup := h.renderReportViolationEditScreen(locale.Fa, groupsettings.Settings{ReportEnabled: &off})
	offKB := decodePanelMarkup(t, offMarkup)
	if !hasCallback(offKB, panelAdvReportPrefix+reportToggleMaster) {
		t.Error("off screen must still offer the master toggle — otherwise reporting can never be turned back on")
	}
	for _, key := range []string{reportToggleTagAdmins, reportToggleNotifyOwner} {
		if hasCallback(offKB, panelAdvReportPrefix+key) {
			t.Errorf("off screen must not offer notification mode %q — it would do nothing", key)
		}
	}
}

// TestReportGroupNoticeHonorsTagAdminsMode pins the enforcement half: the
// tag-admins mode mentions every human admin except the reporter, and the
// untagged mode sends a notice that needs no admin list at all.
func TestReportGroupNoticeHonorsTagAdminsMode(t *testing.T) {
	admins := []chatAdmin{
		{UserID: 11, Name: "Owner", Status: "creator"},
		{UserID: 22, Name: "Mod", Status: "administrator"},
		{UserID: 33, Name: "TheBot", Status: "administrator", IsBot: true},
	}

	t.Run("default settings tag every human admin but the reporter", func(t *testing.T) {
		notice, ok := reportGroupNotice(locale.Fa, groupsettings.Settings{}, admins, 22)
		if !ok {
			t.Fatal("reportGroupNotice ok = false, want true")
		}
		if !strings.Contains(notice, "tg://user?id=11") {
			t.Error("notice must mention the owner")
		}
		if strings.Contains(notice, "tg://user?id=22") {
			t.Error("notice must not mention the reporter themselves")
		}
		if strings.Contains(notice, "tg://user?id=33") {
			t.Error("notice must not mention bot admins")
		}
	})

	t.Run("tagging off: a notice with no mentions at all", func(t *testing.T) {
		off := false
		notice, ok := reportGroupNotice(locale.Fa, groupsettings.Settings{ReportTagAdmins: &off}, admins, 22)
		if !ok {
			t.Fatal("reportGroupNotice ok = false, want true — an untagged notice never depends on the admin list")
		}
		if strings.Contains(notice, "tg://user?id=") {
			t.Errorf("untagged notice must contain no mentions, got %q", notice)
		}
	})

	t.Run("tagging on but nobody to tag: no notice", func(t *testing.T) {
		onlyBots := []chatAdmin{{UserID: 33, Name: "TheBot", IsBot: true}}
		if _, ok := reportGroupNotice(locale.Fa, groupsettings.Settings{}, onlyBots, 22); ok {
			t.Error("reportGroupNotice ok = true with nobody to tag, want false — the command's long-standing silent no-op")
		}
	})
}

// TestReportOwnerIDPicksTheCreator pins owner resolution for the DM mode.
func TestReportOwnerIDPicksTheCreator(t *testing.T) {
	admins := []chatAdmin{
		{UserID: 22, Status: "administrator"},
		{UserID: 11, Status: "creator"},
	}
	if got := reportOwnerID(admins); got != 11 {
		t.Errorf("reportOwnerID = %d, want 11", got)
	}
	if got := reportOwnerID([]chatAdmin{{UserID: 22, Status: "administrator"}}); got != 0 {
		t.Errorf("reportOwnerID with no creator = %d, want 0", got)
	}
	if got := reportOwnerID([]chatAdmin{{UserID: 33, Status: "creator", IsBot: true}}); got != 0 {
		t.Errorf("reportOwnerID must not DM a bot 'creator', got %d", got)
	}
}

// TestMessageLinkOnlyForSupergroups pins that no dead link is ever built.
func TestMessageLinkOnlyForSupergroups(t *testing.T) {
	url, ok := messageLink(-1001234567890, 42)
	if !ok || url != "https://t.me/c/1234567890/42" {
		t.Errorf("messageLink(supergroup) = (%q, %v), want the /c/ deep link", url, ok)
	}
	if _, ok := messageLink(-987654, 42); ok {
		t.Error("messageLink must refuse a basic-group id — no such link exists")
	}
	if _, ok := messageLink(-1001234567890, 0); ok {
		t.Error("messageLink must refuse a zero message id")
	}
}

// TestMinTextLengthShipsOffAndIsIndependentOfMax pins the screen half of
// «حداقل طول متن»: the enable button is always there, the stepper only once
// a group actually set a minimum, and neither half of the screen disturbs
// the other.
func TestMinTextLengthShipsOffAndIsIndependentOfMax(t *testing.T) {
	h := testRedesignHandler()

	if groupsettings.DefaultSettings().MinTextLength != nil {
		t.Error("MinTextLength must be nil (check disabled) for a brand-new group")
	}

	_, offMarkup := h.renderTextLengthEditScreen(locale.Fa, groupsettings.Settings{})
	offKB := decodePanelMarkup(t, offMarkup)
	if !hasCallback(offKB, panelAdvTextLengthPrefix+"min:toggle") {
		t.Error("text-length screen must always offer the min-length enable button")
	}
	if hasCallback(offKB, panelAdvTextLengthPrefix+"min:inc") {
		t.Error("unset min-length must not show a stepper")
	}

	min := 5
	_, minOnMarkup := h.renderTextLengthEditScreen(locale.Fa, groupsettings.Settings{MinTextLength: &min})
	minOnKB := decodePanelMarkup(t, minOnMarkup)
	if !hasCallback(minOnKB, panelAdvTextLengthPrefix+"min:inc") || !hasCallback(minOnKB, panelAdvTextLengthPrefix+"min:dec") {
		t.Error("configured min-length must show its stepper")
	}
	// The max half is still untouched/off in this same screen.
	if hasCallback(minOnKB, panelAdvTextLengthPrefix+"inc") {
		t.Error("setting a minimum must not switch the maximum on")
	}
}

// TestSetMinTextLengthMirrorsSetMaxTextLength pins the command half: same
// grammar, same "0/off clears it" convention, routed as a settings command.
func TestSetMinTextLengthMirrorsSetMaxTextLength(t *testing.T) {
	if !isSettingsCommand("setmintextlength") {
		t.Fatal("setmintextlength must route as a settings command")
	}

	field, _, newVal, mutate, err := parseSettingsCommand("setmintextlength", "5", groupsettings.Settings{})
	if err != nil {
		t.Fatalf("parseSettingsCommand(setmintextlength, 5) = %v, want nil", err)
	}
	if field != "min_text_length" || newVal != "5" {
		t.Errorf("field/newVal = %q/%q, want min_text_length/5", field, newVal)
	}
	var s groupsettings.Settings
	mutate(&s)
	if s.MinTextLength == nil || *s.MinTextLength != 5 {
		t.Fatalf("MinTextLength after mutate = %v, want 5", s.MinTextLength)
	}

	_, _, _, clear, err := parseSettingsCommand("setmintextlength", "off", s)
	if err != nil {
		t.Fatalf("parseSettingsCommand(setmintextlength, off) = %v, want nil", err)
	}
	clear(&s)
	if s.MinTextLength != nil {
		t.Errorf("MinTextLength after 'off' = %v, want nil (check disabled)", s.MinTextLength)
	}

	if _, _, _, _, err := parseSettingsCommand("setmintextlength", "not-a-number", groupsettings.Settings{}); err == nil {
		t.Error("parseSettingsCommand(setmintextlength, not-a-number) = nil error, want an error")
	}
}

package cmdhandler

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/enumwords"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// htmlTagPattern strips any HTML tag for the plain-text/file rendering
// below — cmd.currentsettings_header/none_active are authored for
// rich-message HTML (a <b> around the title, <br> line breaks) and
// reused here rather than duplicated as a second locale key per
// language; a generic tag-strip is more robust than special-casing
// "<b>"/"</b>" literally if that header's markup ever changes.
var htmlTagPattern = regexp.MustCompile(`<[^>]+>`)

// htmlBRPattern matches every "<br>" spelling (with/without the closing
// slash, with/without a space before it) so stripHTML can turn each one
// into a real newline before the generic tag-strip below would
// otherwise just delete it and silently glue two lines together.
var htmlBRPattern = regexp.MustCompile(`(?i)<br\s*/?>`)

func stripHTML(s string) string {
	s = htmlBRPattern.ReplaceAllString(s, "\n")
	return htmlUnescape(htmlTagPattern.ReplaceAllString(s, ""))
}

// currentsettings.go implements "تنظیمات" — deliberately separate from
// /backup (2026-08-29, explicit user correction: "دستورات تنظیمات رو
// میزنی باید متن باشه نه فایل جیسون... یعنی فقط اون چیزی که الان فعال
// هست رو میای میزنی"). /backup's JSON blob is a machine-restorable
// snapshot of the ENTIRE settings document (for /restore); this command
// shows a human-readable table of only the group's currently ACTIVE
// locks and each one's configured enforcement action.
//
// "جدول داخل متن تلگرام" + "خیلی شیک" + "سرچ کن تو سایت پیدا کن این جدول
// تلگرام رو" (2026-08-29, three-part follow-up): the FIRST answer here —
// that Telegram's Bot API has no table element at all — was wrong. It's
// true for plain sendMessage's HTML parse mode, but Bot API 10.1 added
// Rich Messages (sendRichMessage), whose InputRichMessage "html" field
// accepts a genuine <table>/<tr>/<th>/<td> with bordered/striped/
// colspan/rowspan/align — confirmed LIVE against this project's own
// self-hosted Bot API server (a raw sendRichMessage call returned the
// documented "rich message must be non-empty" validation error, not
// "method not found"), not just assumed from documentation. See
// models.ActionSendRichMessage and telegramClient.sendRichMessageResult
// for the transport side. This is a REAL table now, one per /panel
// section, not a monospace <pre> approximation.

// currentSettingsSection groups one toggle table under one bold heading —
// a flat 60-row list read worse than the same rows split by the exact
// sections /panel itself already uses, each as its own small table.
type currentSettingsSection struct {
	labelKey string
	toggles  []panelToggle
}

// currentSettingsSections lists every table findToggle itself searches,
// MINUS ownerToggles: those are bot-owner/fleet decisions (tabchi's own
// doc comment), not something this group's admin configures, so they
// don't belong in "این گروه الان چی روشنه؟".
func currentSettingsSections() []currentSettingsSection {
	return []currentSettingsSection{
		{"cmd.currentsettings_section_locks", lockToggles},
		{"cmd.currentsettings_section_forward", forwardLockToggles},
		{"cmd.currentsettings_section_media", mediaLockToggles},
		{"cmd.currentsettings_section_text", textLockToggles},
		{"cmd.currentsettings_section_service", serviceLockToggles},
		{"cmd.currentsettings_section_advanced", advToggles},
	}
}

// actionEmoji gives each enforcement action a one-glyph indicator next to
// its word in the action column — plain hardcoded Unicode, deliberately
// NOT this project's {emoji:name} placeholder system: that can resolve
// to a <tg-emoji> custom-emoji tag for a premium id, which needs its own
// bot-side asset registration this table has no reason to depend on.
func actionEmoji(mode string) string {
	switch mode {
	case "delete":
		return "🗑"
	case "warn":
		return "⚠️"
	case "mute":
		return "🔇"
	case "ban":
		return "🚫"
	case "kick":
		return "👢"
	default:
		return "•"
	}
}

// activeLocksInSection returns one (name, emoji, action) row per
// currently-enabled lock in toggles, in table order — a stable order
// rather than alphabetical, so a row's position roughly matches where an
// admin would find the same toggle in /panel.
func activeLocksInSection(lang locale.Lang, settings groupsettings.Settings, toggles []panelToggle) [][3]string {
	var rows [][3]string
	for _, t := range toggles {
		if !t.Get(settings) {
			continue
		}
		name := locale.TPlain(lang, t.LabelKey)
		mode, action := "", ""
		if lockSupportsMode(t.Key) {
			mode = currentLockMode(settings, t.Key)
			if word, ok := enumwords.DisplayWord("lock_mode", string(lang), mode); ok {
				action = word
			} else {
				action = mode
			}
		}
		rows = append(rows, [3]string{name, actionEmoji(mode), action})
	}
	return rows
}

// hasAnyActiveLock reports whether renderCurrentSettingsTable/
// renderCurrentSettingsPlainText would have anything at all to show.
func hasAnyActiveLock(lang locale.Lang, settings groupsettings.Settings) bool {
	for _, sec := range currentSettingsSections() {
		if len(activeLocksInSection(lang, settings, sec.toggles)) > 0 {
			return true
		}
	}
	return false
}

// currentSettingsLockHeader/ActionHeader are the two-column table's
// header-row labels — kept as locale keys so the table reads correctly
// in every shipped language, not just Persian.
const (
	currentSettingsLockHeaderKey   = "cmd.currentsettings_col_lock"
	currentSettingsActionHeaderKey = "cmd.currentsettings_col_action"
)

// renderCurrentSettingsTable builds the real, Bot-API-10.1 rich-message
// HTML: a bold title, a divider matching this bot's own visual language
// elsewhere (e.g. cmd.invitelinks_header's "─── ❖ ───"), then one bold
// section heading plus one genuine bordered/striped <table> per
// non-empty section — sent via ActionSendRichMessage, never
// ActionSendMessage (whose plain HTML parse mode would render <table>
// as literal text).
func renderCurrentSettingsTable(lang locale.Lang, settings groupsettings.Settings) string {
	if !hasAnyActiveLock(lang, settings) {
		return locale.T(lang, "cmd.currentsettings_none_active")
	}

	lockHeader := htmlEscape(locale.TPlain(lang, currentSettingsLockHeaderKey))
	actionHeader := htmlEscape(locale.TPlain(lang, currentSettingsActionHeaderKey))

	// Each logical line-group is its own <p> — confirmed live against
	// this project's own self-hosted Bot API server that a bare "\n"
	// between two chunks of HTML does NOT start a new paragraph block
	// (everything merges into one run of text); only real <p> boundaries
	// do. A <table> needs no wrapping <p> — it's already its own block
	// type.
	parts := []string{"<p>" + locale.T(lang, "cmd.currentsettings_header") + "</p>"}
	for _, sec := range currentSettingsSections() {
		rows := activeLocksInSection(lang, settings, sec.toggles)
		if len(rows) == 0 {
			continue
		}

		var tableRows []string
		tableRows = append(tableRows, "<tr><th>"+lockHeader+"</th><th>"+actionHeader+"</th></tr>")
		for _, r := range rows {
			action := "—"
			if r[2] != "" {
				action = r[1] + " " + htmlEscape(r[2])
			}
			tableRows = append(tableRows, "<tr><td>"+htmlEscape(r[0])+"</td><td>"+action+"</td></tr>")
		}
		table := "<table bordered striped>" + strings.Join(tableRows, "") + "</table>"
		parts = append(parts, "<p>"+locale.T(lang, sec.labelKey)+"</p>"+table)
	}
	return strings.Join(parts, "")
}

// renderCurrentSettingsPlainText is the same layout with no HTML/table
// at all — used for the .txt file fallback (a plain padded list), where
// a real <table> tag would just show up as literal characters instead
// of being rendered.
func renderCurrentSettingsPlainText(lang locale.Lang, settings groupsettings.Settings) string {
	if !hasAnyActiveLock(lang, settings) {
		return stripHTML(locale.T(lang, "cmd.currentsettings_none_active"))
	}

	parts := []string{stripHTML(locale.T(lang, "cmd.currentsettings_header"))}
	for _, sec := range currentSettingsSections() {
		rows := activeLocksInSection(lang, settings, sec.toggles)
		if len(rows) == 0 {
			continue
		}
		var lines []string
		for _, r := range rows {
			if r[2] == "" {
				lines = append(lines, r[0]+": —")
				continue
			}
			lines = append(lines, r[0]+": "+r[1]+" "+r[2])
		}
		parts = append(parts, stripHTML(locale.T(lang, sec.labelKey))+"\n"+strings.Join(lines, "\n"))
	}
	return strings.Join(parts, "\n\n")
}

// richMessageTextLimit is Bot API 10.1's own documented cap for
// InputRichMessage (32,768 UTF-8 characters) — 8x sendMessage's plain
// 4,096, so the .txt-file fallback below is far less likely to ever
// actually trigger than it was for /backup's plain-text table.
const richMessageTextLimit = 32768

// handleCurrentSettingsCommand sends the table as a real rich message,
// falling back to an uploaded .txt file only if a genuinely huge active-
// lock count ever pushed it past richMessageTextLimit — the same
// fallback shape /backup's JSON export uses (models.ActionSendDocument),
// reused rather than duplicated.
func (h *Handler) handleCurrentSettingsCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	snap, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}

	html := renderCurrentSettingsTable(lang, snap.Settings)
	if len(html) <= richMessageTextLimit {
		reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendRichMessage, Reason: html}
		h.publishBestEffort(ctx, reply.ActionSubject(), reply)
		h.cleanupCommandMessage(ctx, event)
		return
	}

	plain := renderCurrentSettingsPlainText(lang, snap.Settings)
	if len(plain) > models.MaxDocumentContentBytes {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.backup_too_large"))
		return
	}
	doc := models.ActionRequest{
		GroupID: event.ChatID, Action: models.ActionSendDocument,
		Reason:           locale.T(lang, "cmd.currentsettings_file_caption"),
		DocumentContent:  []byte(plain),
		DocumentFilename: fmt.Sprintf("settings_%d.txt", event.ChatID),
	}
	h.publishBestEffort(ctx, doc.ActionSubject(), doc)
	h.cleanupCommandMessage(ctx, event)
}

package cmdhandler

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/antispamV2/shared/enumwords"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// htmlTagPattern strips any HTML tag for the plain-text/file rendering
// below — cmd.currentsettings_header/none_active are authored for
// HTML-parse-mode Telegram messages (a <b> around the title) and reused
// here rather than duplicated as a second locale key per language; a
// generic tag-strip is more robust than special-casing "<b>"/"</b>"
// literally if that header's markup ever changes.
var htmlTagPattern = regexp.MustCompile(`<[^>]+>`)

func stripHTML(s string) string {
	return htmlUnescape(htmlTagPattern.ReplaceAllString(s, ""))
}

// currentsettings.go implements "تنظیمات" — deliberately separate from
// /backup (2026-08-29, explicit user correction: "دستورات تنظیمات رو
// میزنی باید متن باشه نه فایل جیسون... یعنی فقط اون چیزی که الان فعال
// هست رو میای میزنی"). /backup's JSON blob is a machine-restorable
// snapshot of the ENTIRE settings document (for /restore); this command
// shows a human-readable, plain-text table of only the group's currently
// ACTIVE locks and each one's configured enforcement action — the same
// two facts /panel's «تنظیمات پیشرفته» status header already surfaces,
// just as one flat list instead of a live nested menu.
//
// "جدول داخل متن تلگرام" (a table inside the Telegram text) is built as
// a monospace <pre> block with hand-padded columns: the Bot API's HTML
// parse mode has no real <table> element (only a fixed tag allowlist),
// so a padded-column <pre> block is the standard, and only, way any
// Telegram bot renders a table-like layout in a text message.

// currentSettingsToggleTables lists every table findToggle itself
// searches, MINUS ownerToggles: those are bot-owner/fleet decisions
// (tabchi's own doc comment), not something this group's admin
// configures, so they don't belong in "این گروه الان چی روشنه؟".
func currentSettingsToggleTables() [][]panelToggle {
	return [][]panelToggle{lockToggles, textLockToggles, serviceLockToggles, advToggles}
}

// activeLocksWithModes returns one row per currently-enabled lock, in
// table order (lockToggles, then textLockToggles, then
// serviceLockToggles, then advToggles) — a stable, predictable order
// rather than alphabetical, so a row's position in this list roughly
// matches where an admin would find the same toggle in /panel.
func activeLocksWithModes(lang locale.Lang, settings groupsettings.Settings) [][2]string {
	var rows [][2]string
	for _, table := range currentSettingsToggleTables() {
		for _, t := range table {
			if !t.Get(settings) {
				continue
			}
			name := locale.TPlain(lang, t.LabelKey)
			action := ""
			if lockSupportsMode(t.Key) {
				mode := currentLockMode(settings, t.Key)
				if word, ok := enumwords.DisplayWord("lock_mode", string(lang), mode); ok {
					action = word
				} else {
					action = mode
				}
			}
			rows = append(rows, [2]string{name, action})
		}
	}
	return rows
}

// padDisplay right-pads s with spaces up to width display columns,
// counting runes (not bytes) — good enough for the Persian/English
// mixed labels this table actually has; Telegram's own font rendering,
// not this function, is the real limit on how perfectly a monospace
// block full of RTL glyphs lines up.
func padDisplay(s string, width int) string {
	n := utf8.RuneCountInString(s)
	if n >= width {
		return s
	}
	return s + strings.Repeat(" ", width-n)
}

// renderCurrentSettingsTable builds the plain-text (HTML-escaped for the
// surrounding <pre>) table for a normal-sized Telegram message.
func renderCurrentSettingsTable(lang locale.Lang, settings groupsettings.Settings) string {
	rows := activeLocksWithModes(lang, settings)
	if len(rows) == 0 {
		return locale.T(lang, "cmd.currentsettings_none_active")
	}

	nameWidth := 0
	for _, r := range rows {
		if n := utf8.RuneCountInString(r[0]); n > nameWidth {
			nameWidth = n
		}
	}
	nameWidth += 2 // at least a two-space gutter before the action column

	var lines []string
	for _, r := range rows {
		action := r[1]
		if action == "" {
			lines = append(lines, htmlEscape(r[0]))
			continue
		}
		lines = append(lines, htmlEscape(padDisplay(r[0], nameWidth)+action))
	}

	header := locale.T(lang, "cmd.currentsettings_header")
	return header + "\n<pre>" + strings.Join(lines, "\n") + "</pre>"
}

// renderCurrentSettingsPlainText is the same table with no HTML at
// all — used for the .txt file fallback, where escaping/<pre> would
// just show up as literal characters instead of being rendered.
func renderCurrentSettingsPlainText(lang locale.Lang, settings groupsettings.Settings) string {
	rows := activeLocksWithModes(lang, settings)
	if len(rows) == 0 {
		return stripHTML(locale.T(lang, "cmd.currentsettings_none_active"))
	}

	nameWidth := 0
	for _, r := range rows {
		if n := utf8.RuneCountInString(r[0]); n > nameWidth {
			nameWidth = n
		}
	}
	nameWidth += 2

	var lines []string
	for _, r := range rows {
		if r[1] == "" {
			lines = append(lines, r[0])
			continue
		}
		lines = append(lines, padDisplay(r[0], nameWidth)+r[1])
	}
	return stripHTML(locale.T(lang, "cmd.currentsettings_header")) + "\n\n" + strings.Join(lines, "\n")
}

// handleCurrentSettingsCommand sends the table as a normal text message,
// falling back to an uploaded .txt file only if a genuinely huge active-
// lock count ever pushed it past Telegram's per-message text limit — the
// same fallback shape /backup's JSON export uses (models.ActionSendDocument),
// reused rather than duplicated.
func (h *Handler) handleCurrentSettingsCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	snap, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}

	text := renderCurrentSettingsTable(lang, snap.Settings)
	if len(text) <= telegramTextLimit {
		reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text}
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

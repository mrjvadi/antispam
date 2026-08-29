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
// shows a human-readable table of only the group's currently ACTIVE
// locks and each one's configured enforcement action.
//
// "جدول داخل متن تلگرام" + "خیلی شیک" (2026-08-29 follow-up, with the
// user's own reference list of every tag Telegram's Bot API HTML parse
// mode actually supports): the Bot API has no real <table> element in
// that list, so the table itself is still a monospace <pre> block with
// hand-padded columns — the standard, and only, way any Telegram bot
// renders a table-like layout in a text message. What changed for
// "شیک": grouped into one bold-headed <pre> block per /panel section
// (لیست تخت یک‌جا read worse than the same rows split the way /panel
// already splits them) plus a one-glyph action indicator per row
// (actionEmoji) instead of a bare action word.

// currentSettingsSection groups one toggle table under one bold heading —
// 2026-08-29 redesign ("باید داخل جدول باشه و همچنین خیلی شیک"): a flat
// 60-row list read worse than the same rows split by the exact sections
// /panel itself already uses, each as its own small table.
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
		{"cmd.currentsettings_section_text", textLockToggles},
		{"cmd.currentsettings_section_service", serviceLockToggles},
		{"cmd.currentsettings_section_advanced", advToggles},
	}
}

// actionEmoji gives each enforcement action a one-glyph indicator inside
// the monospace table — plain hardcoded Unicode, deliberately NOT this
// project's {emoji:name} placeholder system: that can resolve to a
// <tg-emoji> custom-emoji tag for a premium id, and Telegram's parser
// does not honor nested entities inside <pre>/<code> — a tag landing
// there would show up as literal angle-bracket text instead of an icon.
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

// renderCurrentSettingsTable builds the polished, per-section HTML
// version for a normal-sized Telegram message: a bold title, a divider
// matching this bot's own visual language elsewhere (e.g.
// cmd.invitelinks_header's "─── ❖ ───"), then one bold section heading
// plus one monospace <pre> table per non-empty section.
func renderCurrentSettingsTable(lang locale.Lang, settings groupsettings.Settings) string {
	if !hasAnyActiveLock(lang, settings) {
		return locale.T(lang, "cmd.currentsettings_none_active")
	}

	parts := []string{locale.T(lang, "cmd.currentsettings_header")}
	for _, sec := range currentSettingsSections() {
		rows := activeLocksInSection(lang, settings, sec.toggles)
		if len(rows) == 0 {
			continue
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
			if r[2] == "" {
				lines = append(lines, htmlEscape(r[0]))
				continue
			}
			lines = append(lines, htmlEscape(padDisplay(r[0], nameWidth))+r[1]+" "+htmlEscape(r[2]))
		}
		parts = append(parts, locale.T(lang, sec.labelKey)+"\n<pre>"+strings.Join(lines, "\n")+"</pre>")
	}
	return strings.Join(parts, "\n\n")
}

// renderCurrentSettingsPlainText is the same layout with no HTML at
// all — used for the .txt file fallback, where escaping/<pre> would
// just show up as literal characters instead of being rendered.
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
		nameWidth := 0
		for _, r := range rows {
			if n := utf8.RuneCountInString(r[0]); n > nameWidth {
				nameWidth = n
			}
		}
		nameWidth += 2

		var lines []string
		for _, r := range rows {
			if r[2] == "" {
				lines = append(lines, r[0])
				continue
			}
			lines = append(lines, padDisplay(r[0], nameWidth)+r[1]+" "+r[2])
		}
		parts = append(parts, stripHTML(locale.T(lang, sec.labelKey))+"\n"+strings.Join(lines, "\n"))
	}
	return strings.Join(parts, "\n\n")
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

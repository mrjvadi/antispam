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
// shows a human-readable summary of only the group's currently ACTIVE
// locks and each one's configured enforcement action.
//
// "جدول داخل متن تلگرام" + "خیلی شیک" + "سرچ کن تو سایت پیدا کن این جدول
// تلگرام رو" (2026-08-29, three-part follow-up) originally landed this as
// a real <table> sent via a claimed "Bot API 10.1 Rich Messages"
// (sendRichMessage) endpoint. Reverted 2026-09-06, found live: the
// self-hosted Bot API server (lukaszraczylo/tdlib-telegram-bot-api-docker
// — this project's actual runtime dependency, not a test-only stand-in)
// does answer sendRichMessage with its own validation error rather than
// "method not found," so it recognizes the method — but the message it
// actually delivers has no real content at all: reading it back over
// genuine MTProto (a real Telegram client's own protocol, not this HTTP
// layer) showed empty text, id and sender present, body gone. There is no
// "rich_message"/table content type anywhere in Telegram's actual,
// publicly-specified message schema; every real client (and MTProto
// itself) has nothing to render such a reply as, so every admin who ran
// /currentsettings was getting a silently blank message. Back to plain
// ActionSendMessage HTML (<b> for headings, real "\n" for line breaks —
// standard Telegram HTML parse mode has no <table>/<p>/<br> at all,
// exactly the limitation the 2026-08-29 note incorrectly believed it had
// found a way around), same proven mechanism every other command in this
// package already uses successfully.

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

// htmlBRToNewline turns cmd.currentsettings_header/_none_active/_section_*'s
// "<br>" line breaks (authored for the now-reverted rich-message path,
// see this file's own top comment) into real "\n" — the only line-break
// spelling standard Telegram HTML parse mode understands — while leaving
// any other tag (their "<b>...</b>" title) untouched, since <b> IS one of
// the small set of tags that mode actually supports.
func htmlBRToNewline(s string) string {
	return htmlBRPattern.ReplaceAllString(s, "\n")
}

// renderCurrentSettingsHTML builds the plain-sendMessage-safe HTML body:
// a bold title (from the locale catalog), then one bold section heading
// plus one "name: emoji action" line per active lock, per non-empty
// section — the exact same rows renderCurrentSettingsPlainText's .txt
// fallback lists, just kept as real Telegram messages instead of an
// upload for the common case. No <table>/<p> — see this file's own top
// comment for why those never worked here.
func renderCurrentSettingsHTML(lang locale.Lang, settings groupsettings.Settings) string {
	if !hasAnyActiveLock(lang, settings) {
		return htmlBRToNewline(locale.T(lang, "cmd.currentsettings_none_active"))
	}

	parts := []string{htmlBRToNewline(locale.T(lang, "cmd.currentsettings_header"))}
	for _, sec := range currentSettingsSections() {
		rows := activeLocksInSection(lang, settings, sec.toggles)
		if len(rows) == 0 {
			continue
		}
		lines := make([]string, 0, len(rows))
		for _, r := range rows {
			if r[2] == "" {
				lines = append(lines, r[0]+": —")
				continue
			}
			lines = append(lines, r[0]+": "+r[1]+" "+r[2])
		}
		parts = append(parts, htmlBRToNewline(locale.T(lang, sec.labelKey))+"\n"+strings.Join(lines, "\n"))
	}
	return strings.Join(parts, "\n\n")
}

// renderCurrentSettingsPlainText is the same layout with no HTML at all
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

// handleCurrentSettingsCommand sends the summary as a plain HTML message,
// falling back to an uploaded .txt file only if a genuinely huge active-
// lock count ever pushed it past telegramTextLimit (backup.go's own
// 4,096-char sendMessage constant, reused rather than duplicated) — the
// same fallback shape /backup's JSON export uses (models.ActionSendDocument).
func (h *Handler) handleCurrentSettingsCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	snap, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}

	html := renderCurrentSettingsHTML(lang, snap.Settings)
	if len(html) <= telegramTextLimit {
		reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: html}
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

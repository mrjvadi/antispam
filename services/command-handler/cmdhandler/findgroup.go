// Package cmdhandler's findgroup.go: "/findgroup <query>" — the group-search
// counterpart of finduser.go. A root admin currently can only browse ALL
// groups page by page (superpanel.go's renderSuperAdminGroupPicker) or look
// up groups for one specific user (/finduser); there was no way to jump
// straight to a group by name. This matches a free-text query against every
// known group's live Telegram chat title (h.getChatTitle, the same
// resolution renderSuperAdminGroupPicker's resolveGroupLabel already uses)
// with a plain case-insensitive substring test — no fuzzy matching, no new
// search index, since this fleet's group count doesn't warrant one (see this
// file's own doc note below on cost).
//
// Known limitation: this fetches (or hits the getChatTitle cache for) every
// group's title on each search, same O(groups) shape /finduser's live
// getChatMember fallback already accepts for a manual support action. Fine
// at this fleet's current size; would need a persisted title index (kept in
// sync on every rename) if the fleet grows by an order of magnitude.
package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// findGroupResultsPageSize mirrors superAdminGroupsPageSize — same row/page
// shape as renderSuperAdminGroupPicker, just over a filtered set.
const findGroupResultsPageSize = superAdminGroupsPageSize

func (h *Handler) handleFindGroupCommand(ctx context.Context, event models.CommandEvent) {
	botID, lang, ok := h.globalCommandPreamble(ctx, event)
	if !ok {
		return
	}
	query := strings.TrimSpace(event.Args)
	if query == "" {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.superpanel_findgroup_usage"))
		return
	}

	text, markup := h.renderFindGroupResults(ctx, lang, query)
	send := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text, ReplyMarkup: markup, BotID: botID}
	h.publishBestEffort(ctx, send.ActionSubject(), send)
}

// renderFindGroupResults matches query (case-insensitive substring) against
// every known group's live chat title, then renders the same
// superAdminGroupRow picker shape renderSuperAdminGroupPicker uses — each
// row opens the group's full panel exactly like the plain group browser.
//
// The per-group title fetches run concurrently (parallelDo, parallel.go)
// rather than one after another. This is the widest fan-out in the whole
// package — one uncached live getChat per group in the entire fleet — so
// the old sequential loop cost fleetSize × up to the 10s http.Client
// timeout on a single JetStream processing slot, which passes
// CMD_ACK_WAIT (30s) at only four unreachable groups and gets the message
// redelivered mid-search. Results are still emitted in group-id order:
// titles are collected into a slice indexed by input position and the
// substring filter then walks that slice in order, so the rendered page is
// byte-for-byte what the loop produced.
func (h *Handler) renderFindGroupResults(ctx context.Context, lang locale.Lang, query string) (text, markup string) {
	needle := strings.ToLower(query)

	groupIDs := h.listAllKnownGroupIDs(ctx)
	titles := make([]string, len(groupIDs))
	parallelDo(len(groupIDs), telegramFanoutConcurrency, func(i int) {
		if title, err := h.getChatTitle(ctx, groupIDs[i]); err == nil {
			titles[i] = title
		}
	})

	var matches []int64
	var matchTitles []string
	for i, groupID := range groupIDs {
		title := titles[i]
		if strings.TrimSpace(title) == "" {
			continue
		}
		if strings.Contains(strings.ToLower(title), needle) {
			matches = append(matches, groupID)
			matchTitles = append(matchTitles, title)
		}
	}

	rows := make([][]inlineButton, 0, len(matches)+1)
	for i, id := range matches {
		if i >= findGroupResultsPageSize {
			break
		}
		// The title is already in hand from the search pass above, and a
		// match by definition has a non-empty one — so this builds the row
		// superAdminGroupRow would have built (resolveGroupLabel returns
		// the live title whenever it is non-empty) without spending a
		// second getChat call per row re-fetching what was just fetched.
		rows = append(rows, []inlineButton{{
			Text: matchTitles[i], CallbackData: fmt.Sprintf("%s%d:home", panelCallbackPrefixPV, id),
		}})
	}
	rows = append(rows, []inlineButton{{
		Text: locale.TPlain(lang, "cmd.panel_close"), CallbackData: superPanelCloseRoute,
		Style: navButtonStyle("close"), IconCustomEmojiID: navButtonIconCustomEmojiID("close"),
	}})

	if len(matches) == 0 {
		return locale.T(lang, "cmd.superpanel_findgroup_empty", query), marshalKeyboard(rows)
	}
	return locale.T(lang, "cmd.superpanel_findgroup_header", query), marshalKeyboard(rows)
}

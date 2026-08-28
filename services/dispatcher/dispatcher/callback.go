package dispatcher

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// ── Callback query ─────────────────────────────────────────────────────────────

// panelCallbackPrefix identifies a /panel inline-keyboard button press —
// callback_data in this form never goes through the normal command
// resolver, since it references an existing message rather than being a
// freshly typed command. panelCallbackPrefixPV is the same thing for a
// panel session opened from a private chat (see command-handler/
// panelpv.go) — the "pnv:<group_id>:..." shape carries which group is
// being managed, since a PV chat has no implicit group context the way an
// in-group panel message does. Routing here is identical either way: the
// PanelCallbackEvent shape doesn't change, command-handler is the one that
// tells the two apart by looking at Data's prefix.
const panelCallbackPrefix = "pnl:"
const panelCallbackPrefixPV = "pnv:"

// superPanelCallbackPrefix is /superpanel's own callback scheme (see
// command-handler/superpanel.go) — a bot-owner/developer surface, not a
// group one, but routed through the exact same PanelCallbackEvent/
// SubjectPanelCallback plumbing as pnl:/pnv: above; command-handler alone
// tells all three apart by Data's prefix.
const superPanelCallbackPrefix = "sap:"

// settingsUICallbackPrefix is Plan 020's own new callback namespace
// (§Events: "set:<domain>:<key>:<op>"), first used by the shared/settingsui
// Policy Editor component (plan 064) wired into 3 in-group-only /panel
// pilot pages behind SETTINGSUI_PILOT_ENABLED (plan 066) — routed through
// the exact same PanelCallbackEvent/SubjectPanelCallback plumbing as
// pnl:/pnv:/sap: above, additive: this prefix previously matched nothing
// at all, so recognizing it now cannot change behavior for any existing
// button. Deliberately NOT given its own "pnv:"-style private-chat variant
// — command-handler's rewriteMarkupForPV/parsePVCallback only know how to
// carry group context through "pnl:"-prefixed callback_data, so this
// pilot's home-menu entry point is never rendered in a private-chat panel
// (see cmdhandler/panelpv.go's own renderHome(..., false) call sites).
const settingsUICallbackPrefix = "set:"

// joinGateCallbackPrefix identifies a captcha/forced-join/join-request
// verify-button press — data format "jg:<gate>:<target_user_id>[:<choice>]",
// e.g. "jg:captcha:123" (button mode) or "jg:captcha:123:a1b2" (a
// digits/math/multi_choice option), except "join_request" which is
// "jg:join_request:<group_id>:<user_id>" (see routeCallbackQuery).
const joinGateCallbackPrefix = "jg:"

// helpCallbackPrefix identifies a /help button press (data format
// "hlp:<route>") — plan 082's standalone /help command. Routed through the
// exact same PanelCallbackEvent/SubjectPanelCallback plumbing as pnl:/pnv:/
// sap:/set: above; command-handler tells it apart by Data's prefix and
// gates it at CanBan (PermBan), not CanManageSettings, matching /help's own
// PermBan registry tier rather than /panel's stricter one.
const helpCallbackPrefix = "hlp:"

// langCallbackPrefix is the private-chat language picker shown on the very
// first /start ("lng:<code>"). Routed through the same PanelCallbackEvent
// as every other inline keyboard here — it needs the same two things
// (which bot owns the message, so it can be edited in place; and the
// callback id, so the spinner stops) and nothing else.
const langCallbackPrefix = "lng:"

// revealCallbackPrefix identifies a profanity-notice "see what they
// actually said" button press (data format "rvl:<message_id>") — a
// message deleted for matching ProfanityRule (message-analyzer's
// ProfanityRule) posts a group-visible notice with this button; pressing
// it answers with a toast only the presser sees, after re-checking they
// are actually an admin (see command-handler/profanityreveal.go's
// handleRevealCallback). Routed through the exact same
// PanelCallbackEvent/SubjectPanelCallback plumbing as pnl:/pnv:/sap:/set:/
// hlp:/lng: above, but via its own dedicated `if` below rather than
// folded into that combined condition — this prefix previously matched
// nothing at all, so recognizing it now cannot change behavior for any
// existing button, and the existing combined check is left untouched.
const revealCallbackPrefix = "rvl:"

// forwardLockCallbackPrefix identifies a "قفل فوروارد" mode-picker button
// press (data format "fwl:<mode>", mode one of "all"/"channel"/"user"/
// "cancel") — command-handler's own new inline keyboard, posted in
// response to a bare "قفل فوروارد" instead of toggling BlockForwarded
// straight on (see command-handler/forwardlockmode.go). Routed through the
// exact same PanelCallbackEvent/SubjectPanelCallback plumbing as
// pnl:/pnv:/sap:/set:/hlp:/lng:/rvl: above, via its own dedicated `if`
// below rather than folded into the combined condition — same "previously
// matched nothing at all, so recognizing it now cannot change behavior for
// any existing button" reasoning as revealCallbackPrefix's own addition.
const forwardLockCallbackPrefix = "fwl:"

// buildRevealCallbackEvent turns a raw "rvl:"-prefixed callback query into
// the PanelCallbackEvent routeCallbackQuery publishes for it. Factored out
// as a pure function (no Publish call) so this mapping is unit-testable
// without a live NATS JetStream — routeCallbackQuery's own d.pub is a
// concrete *publisher.Publisher with no test double in this codebase (see
// joingate_test.go's noopDispatcher, which works around the same
// constraint for the jg: branch by only exercising rejection paths that
// never reach Publish).
func buildRevealCallbackEvent(updateID int64, cq *rawCallbackQuery) models.PanelCallbackEvent {
	var botID int64
	if cq.Message.From != nil {
		// cq.Message.From is the message's own sender — for a message
		// with an inline keyboard, that's always the bot that sent it,
		// which is also the only bot Telegram will let answer this
		// callback.
		botID = cq.Message.From.ID
	}
	return models.PanelCallbackEvent{
		UpdateID:        updateID,
		ChatID:          cq.Message.Chat.ID,
		MessageID:       cq.Message.MessageID,
		UserID:          cq.From.ID,
		Username:        cq.From.Username,
		FirstName:       cq.From.FirstName,
		CallbackQueryID: cq.ID,
		Data:            cq.Data,
		Date:            time.Now().Unix(),
		BotID:           botID,
		LanguageCode:    cq.From.LanguageCode,
	}
}

// buildForwardLockModeCallbackEvent mirrors buildRevealCallbackEvent
// exactly, for the "fwl:"-prefixed callback query instead — the two
// prefixes need identical PanelCallbackEvent shapes (an edit-capable
// message needs the same BotID either way), but are kept as separate
// small functions rather than one shared helper, matching this file's own
// existing precedent of one dedicated builder per isolated prefix.
func buildForwardLockModeCallbackEvent(updateID int64, cq *rawCallbackQuery) models.PanelCallbackEvent {
	var botID int64
	if cq.Message.From != nil {
		botID = cq.Message.From.ID
	}
	return models.PanelCallbackEvent{
		UpdateID:        updateID,
		ChatID:          cq.Message.Chat.ID,
		MessageID:       cq.Message.MessageID,
		UserID:          cq.From.ID,
		Username:        cq.From.Username,
		FirstName:       cq.From.FirstName,
		CallbackQueryID: cq.ID,
		Data:            cq.Data,
		Date:            time.Now().Unix(),
		BotID:           botID,
		LanguageCode:    cq.From.LanguageCode,
	}
}

func (d *Dispatcher) routeCallbackQuery(ctx context.Context, updateID int64, cq *rawCallbackQuery) error {
	if cq.Message == nil {
		return nil
	}

	// A button press is also a group-membership sighting — not a DM
	// session (superpanel/panel-PV callbacks live in a private chat,
	// which is never a real group).
	if cq.Message.Chat.Type != "private" {
		d.recordGroupMember(ctx, cq.Message.Chat, &cq.From)
	}

	if strings.HasPrefix(cq.Data, panelCallbackPrefix) || strings.HasPrefix(cq.Data, panelCallbackPrefixPV) || strings.HasPrefix(cq.Data, superPanelCallbackPrefix) || strings.HasPrefix(cq.Data, settingsUICallbackPrefix) || strings.HasPrefix(cq.Data, helpCallbackPrefix) || strings.HasPrefix(cq.Data, langCallbackPrefix) {
		var botID int64
		if cq.Message.From != nil {
			// cq.Message.From is the message's own sender — for a message
			// with an inline keyboard, that's always the bot that sent it,
			// which is also the only bot Telegram will let edit it.
			botID = cq.Message.From.ID
		}
		evt := models.PanelCallbackEvent{
			UpdateID:        updateID,
			ChatID:          cq.Message.Chat.ID,
			MessageID:       cq.Message.MessageID,
			UserID:          cq.From.ID,
			Username:        cq.From.Username,
			FirstName:       cq.From.FirstName,
			CallbackQueryID: cq.ID,
			Data:            cq.Data,
			Date:            time.Now().Unix(),
			BotID:           botID,
			LanguageCode:    cq.From.LanguageCode,
		}
		return d.pub.Publish(ctx, models.SubjectPanelCallback, evt)
	}

	if strings.HasPrefix(cq.Data, revealCallbackPrefix) {
		return d.pub.Publish(ctx, models.SubjectPanelCallback, buildRevealCallbackEvent(updateID, cq))
	}

	if strings.HasPrefix(cq.Data, forwardLockCallbackPrefix) {
		return d.pub.Publish(ctx, models.SubjectPanelCallback, buildForwardLockModeCallbackEvent(updateID, cq))
	}

	if rest, ok := strings.CutPrefix(cq.Data, joinGateCallbackPrefix); ok {
		parts := strings.Split(rest, ":")

		// Strict shape validation (plan 012 §12 Phase C item 3 — "callback
		// data بعد از parse هیچ trailing byte نداشته باشد"): a callback_data
		// value this dispatcher never generated (forged via a raw Bot API
		// call, not a real button press) must not silently have its extra
		// segments dropped — reject the whole event instead of parsing a
		// truncated prefix of it.
		gate := ""
		if len(parts) > 0 {
			gate = parts[0]
		}
		switch gate {
		case models.JoinGateJoinRequest:
			if len(parts) != 3 { // "jg:join_request:<group_id>:<user_id>"
				d.log.Warn("dispatcher: join_request callback has the wrong number of parts",
					logger.Int("got", len(parts)), logger.Int("want", 3))
				return nil
			}
		case models.JoinGateCaptcha, models.JoinGateForcedJoin:
			if len(parts) < 2 || len(parts) > 3 { // "jg:<gate>:<user_id>[:<choice_token>]"
				d.log.Warn("dispatcher: join-gate callback has the wrong number of parts",
					logger.String("gate", gate), logger.Int("got", len(parts)))
				return nil
			}
		default:
			d.log.Warn("dispatcher: unrecognized join-gate name in callback data", logger.String("gate", gate))
			return nil
		}

		var botID int64
		if cq.Message.From != nil {
			botID = cq.Message.From.ID
		}
		evt := models.JoinGateCallbackEvent{
			Gate:            gate,
			MessageID:       cq.Message.MessageID,
			UserID:          cq.From.ID,
			CallbackQueryID: cq.ID,
			BotID:           botID,
			Date:            time.Now().Unix(),
		}
		if gate == models.JoinGateJoinRequest {
			// "jg:join_request:<group_id>:<user_id>" — this prompt was DM'd
			// to the user (see events-manager's join-request consumer), so
			// cq.Message.Chat.ID is the user's own private chat, not the
			// target group; the group travels explicitly in the data.
			fmt.Sscanf(parts[1], "%d", &evt.ChatID)
			fmt.Sscanf(parts[2], "%d", &evt.TargetUserID)
		} else {
			// "jg:<gate>:<user_id>[:<choice_token>]" — captcha button/
			// forced_join prompts posted directly in the group.
			evt.ChatID = cq.Message.Chat.ID
			fmt.Sscanf(parts[1], "%d", &evt.TargetUserID)
			if len(parts) == 3 {
				evt.Choice = parts[2]
			}
		}
		return d.pub.Publish(ctx, models.SubjectJoinGateCallback, evt)
	}

	// Treat callback data as a command if it matches
	cmd, args := parseCommand(cq.Data)
	if id, ok := commands.ResolveForGroup(ctx, d.redis, cq.Message.Chat.ID, cmd); ok {
		evt := models.CommandEvent{
			TextEvent: models.TextEvent{
				UpdateID:  updateID,
				MessageID: cq.Message.MessageID,
				ChatID:    cq.Message.Chat.ID,
				UserID:    cq.From.ID,
				Username:  cq.From.Username,
				Text:      cq.Data,
				Date:      time.Now().Unix(),
			},
			Command:      string(id),
			Args:         args,
			LanguageCode: cq.From.LanguageCode,
		}
		return d.pub.Publish(ctx, models.SubjectCommand, evt)
	}
	return nil
}

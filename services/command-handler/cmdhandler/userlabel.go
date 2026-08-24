package cmdhandler

import (
	"context"
	"strconv"
	"strings"
)

// userlabel.go resolves the display name that moderation messages put in
// their "%[2]s" slot.
//
// The settings/ catalog was reworked 2026-08-21 so every message naming a
// user renders them as a real mention — <a href="tg://user?id=%[1]d">%[2]s</a>
// — instead of a bare numeric id. That added a second argument to ~40
// templates whose call sites still passed only the id, which Go's fmt
// reports inline: "%!s(BADINDEX)", "%!d(string=Mr Javadi)". This file is
// the missing argument.
//
// Falling back to the numeric id is deliberate and not a placeholder: it
// renders exactly what these messages showed before they had a name slot,
// so an unresolvable user degrades to the old behavior rather than to
// something broken.

// userLabel returns a human label for a user in a group — their name, else
// @username, else their id as text.
//
// Backed by getChatMemberInfo, which is Redis-cached (chatMemberCacheTTL),
// so repeated mentions of the same user in one group cost one Telegram
// call, not one per message. Any lookup failure falls through to the id.
func (h *Handler) userLabel(ctx context.Context, groupID, userID int64) string {
	if groupID != 0 {
		if info, err := h.getChatMemberInfo(ctx, groupID, userID); err == nil {
			if name := strings.TrimSpace(info.FirstName + " " + info.LastName); name != "" {
				return name
			}
			if info.Username != "" {
				return "@" + info.Username
			}
		}
	}
	return strconv.FormatInt(userID, 10)
}

// userLabelFrom builds the same label from identity already in hand,
// without any lookup — used where the event itself carries the user's
// name, so a Telegram round trip would be pure waste.
func userLabelFrom(userID int64, firstName, username string) string {
	if name := strings.TrimSpace(firstName); name != "" {
		return name
	}
	if u := strings.TrimSpace(username); u != "" {
		return "@" + u
	}
	return strconv.FormatInt(userID, 10)
}

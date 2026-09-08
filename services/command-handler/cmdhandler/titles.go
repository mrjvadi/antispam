package cmdhandler

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// titles.go resolves what a person is called, and who is allowed to decide
// it (2026-08-22, corrected 2026-08-23).
//
// Resolution order:
//
//  1. The root admin's own standing — automatic and unsettable. The bot's
//     owner is "ادمین اصلی" everywhere, without anyone typing it.
//  2. A global title. Set by the bot's owner, stored once per user (see
//     mongostore/globaltitles.go), and it outranks whatever a group calls
//     the person: the point of a fleet-wide title is that it holds
//     everywhere, so letting one group quietly shadow it would make it
//     fleet-wide in name only.
//  3. That group's own title.
//
// Nothing here is a permission. A title is a label; the capability system
// is groupsettings' permission bits, and the two are deliberately separate
// so that renaming somebody can never grant them anything.

// resolveTitle returns a user's display title in a group, and whether they
// have one at all.
//
// Fails soft at every step: a lookup that errors is treated as "no title
// from this source" and logged, because a missing label must never stop
// /info or /id from rendering the rest of the card.
func (h *Handler) resolveTitle(ctx context.Context, lang locale.Lang, groupID, userID int64) (string, bool) {
	if h.isRootSuperAdmin(userID) {
		return locale.TPlain(lang, "cmd.title_root_admin"), true
	}

	if title, found := h.globalTitle(ctx, userID); found {
		return title, true
	}

	if title, found, err := h.settings.GetUserTitle(ctx, groupID, userID); err != nil {
		h.log.Warn("titles: group title lookup failed", logger.Error(err),
			logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
	} else if found && title != "" {
		return title, true
	}
	return "", false
}

// globalTitle reads a user's fleet-wide title, if any.
//
// Cache-aside layer added 2026-09-08 (Bucket A audit follow-up): resolveTitle
// calls this on every /info and /id invocation (info.go), both public,
// member-triggerable commands — not a narrow admin-only surface — while a
// fleet-wide title only ever changes at a super admin's deliberate whim
// (SetGlobalTitle). See shared/redisstore/globaltitlecache.go's own doc
// comment for the TTL and invalidation reasoning.
func (h *Handler) globalTitle(ctx context.Context, userID int64) (string, bool) {
	if h.redis != nil {
		if cached, found, err := h.redis.GetGlobalTitleCache(ctx, userID); err == nil && found {
			return cached, cached != ""
		}
	}
	if h.mongo == nil {
		return "", false
	}
	title, found, err := h.mongo.GetGlobalTitle(ctx, userID)
	if err != nil {
		h.log.Warn("titles: global title lookup failed", logger.Error(err),
			logger.Int64("user_id", userID))
		return "", false
	}
	if h.redis != nil {
		if err := h.redis.SetGlobalTitleCache(ctx, userID, title); err != nil {
			h.log.Warn("titles: set global title cache failed", logger.Error(err),
				logger.Int64("user_id", userID))
		}
	}
	return title, found
}

// mayTitleTarget reports whether actor may set target's title here.
//
// Who may name whom (2026-08-23, corrected — an earlier reading had the
// root admin governing *group* admins, which is not what was asked):
//
//   - The root admin names anyone, including the bot's own super admins.
//     They are the only tier above those, so nobody else can.
//   - A group's owner names that group's admins. The owner is the one
//     person whose standing in the group is not itself delegated.
//   - A group's admins name ordinary members — the people they actually
//     work with day to day.
//   - Nobody rewrites the root admin's standing.
//
// A title on someone who holds authority reads as a statement of rank, so
// each tier may only label the tier below it. Letting peers retitle each
// other turns a cosmetic field into a way to misrepresent who runs things.
func (h *Handler) mayTitleTarget(ctx context.Context, groupID, actorID, targetID int64) (bool, string) {
	if h.isRootSuperAdmin(targetID) {
		return false, "cmd.settitle_denied_root"
	}
	if h.isRootSuperAdmin(actorID) {
		return true, ""
	}

	// A bot super admin outranks every group, so only the root — handled
	// above — may name one.
	if super, err := h.isSuperAdmin(ctx, targetID); err != nil {
		h.log.Warn("titles: super-admin check failed — denying", logger.Error(err),
			logger.Int64("user_id", targetID))
		return false, "cmd.panel_error"
	} else if super {
		return false, "cmd.settitle_denied_botadmin"
	}

	targetIsAdmin, err := h.settings.IsAdmin(ctx, groupID, targetID)
	if err != nil {
		h.log.Warn("titles: admin check failed — denying", logger.Error(err),
			logger.Int64("group_id", groupID), logger.Int64("user_id", targetID))
		// Denying on an unreadable admin list is the safe direction: the
		// cost is one refused title, against silently letting an admin
		// retitle a peer.
		return false, "cmd.panel_error"
	}
	if !targetIsAdmin {
		// An ordinary member — any admin of this group may name them.
		return true, ""
	}

	// Target is a group admin, so this is the owner's call.
	if h.isGroupOwner(ctx, groupID, actorID) {
		return true, ""
	}
	return false, "cmd.settitle_denied_admin"
}

// isGroupOwner reports whether userID is this group's creator, asked of
// Telegram rather than of our own admin table.
//
// Our table records permission bits, not Telegram standing, and a group's
// creator is frequently absent from it entirely (they never needed to be
// granted anything). Asking Telegram is one cached call and is the only
// answer that cannot be stale in the direction that matters.
func (h *Handler) isGroupOwner(ctx context.Context, groupID, userID int64) bool {
	if groupID >= 0 {
		return false
	}
	info, err := h.getChatMemberInfo(ctx, groupID, userID)
	if err != nil {
		h.log.Warn("titles: owner check failed", logger.Error(err),
			logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
		return false
	}
	return info.Status == "creator"
}

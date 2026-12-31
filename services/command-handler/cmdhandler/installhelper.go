// installhelper.go implements /installhelper (نصب ربات کمکی, 2026-08-31
// explicit user request): a group-admin command (gated at the same
// PermManageAdmins tier as /promote — see shared/commands' own
// commands.InstallHelper doc comment) that brings the userbot-pool
// fleet's always-on "helper" account into the group the command was
// typed in, and — when this bot itself already has promote rights here —
// grants it admin immediately, so a group never needs a second manual
// step to get useful moderation power out of it.
package cmdhandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/userbotagent"
)

// helperAccountType is the "/userbotlogin type" value every group-facing
// userbot feature in this package targets. Named "helper" (2026-08-31,
// explicit user request: "میخوام این 16cdbf63 تایپش بشه helper... هر
// چیزی که تایپش هلپر بود باید به دستور من گوش بده" — this account's slot
// should be named/typed "helper", so anything targeting that name is what
// listens to my commands) — it describes what the account actually IS to
// anyone reading logs/config, not an arbitrary leftover technical name.
//
// 2026-09-01 explicit user correction: type is a non-unique category —
// many accounts can share it at once — so this is no longer a single
// hardcoded slot name (the old userbotHelperSlot/userbotPurgeSlot/
// userbotPingSlot constants, one per call site). resolveHelperSlot below
// looks up every slot currently carrying this type and picks one.
const helperAccountType = "helper"

// defaultHelperAdminTitle is the fallback custom admin title stamped on a
// helper account's promote when it has no stored fleet tag of its own
// (pgstore.GetFleetAccountTag, bots.custom_title) — mirrors events-manager's
// own eventsmanager.helperAdminTitle constant. Duplicated rather than
// imported: services in this project never import each other's packages
// (see resolveHelperSlot's own duplication for the same reason).
const defaultHelperAdminTitle = "Helper"

// errNoHelperAccount is resolveHelperSlot's found=false turned into a
// plain error for call sites (delegatePurgeToUserbot in purge.go,
// relayPingToUserbot's own analog in action-worker/worker.go, and this
// file's own handleInstallHelperCommand/jointolink.go's
// handleJoinToLinkCommand) that already have an established "the userbot
// call failed" fallback path and want this case to enter that exact same
// path, not a new one.
var errNoHelperAccount = errors.New("cmdhandler: no account currently typed \"helper\"")

// resolveHelperSlot resolves a live "helper"-typed account's slot
// dynamically (FindUserbotSlotsByType) rather than a hardcoded slot name,
// since many accounts can now genuinely share that type. Picks the first
// slot returned — this project has no load-balancing concept yet, and
// building one is out of scope here.
func (h *Handler) resolveHelperSlot(ctx context.Context) (slot string, err error) {
	slots, err := h.pg.FindUserbotSlotsByType(ctx, helperAccountType)
	if err != nil {
		return "", err
	}
	if len(slots) == 0 {
		return "", errNoHelperAccount
	}
	return slots[0], nil
}

// userbotJoinTimeout bounds how long /installhelper (and /jointolink)
// wait for the userbot's own real MTProto join to complete — a real
// Telegram join is the single most flood-sensitive call that account
// makes (see agentpolicy.go's own comment on this), so it can legitimately
// take a few seconds; 30s matches purge.go's own delegatePurgeToUserbot
// timeout for the same "real network call to a separate process" reason.
const userbotJoinTimeout = 30 * time.Second

// userbotCallTimeout bounds a userbot call made from a handler that still
// runs SYNCHRONOUSLY on its NATS processing goroutine (delegatePurgeToUserbot
// in purge.go, launchUserbotContainer in userbotlogin.go) — unlike
// userbotJoinTimeout's own callers, which are all detached continuations
// now (finishInstallHelper/finishJoinAllBots) and so no longer race the ack
// deadline at all.
//
// 2026-09-03 concurrency audit: both of those calls previously used 30s —
// exactly equal to CMD_ACK_WAIT (config.go). An inner timeout equal to the
// outer ack deadline breaches it by construction on every slow path:
// JetStream concludes the consumer died and redelivers the same command
// mid-flight. 20s keeps the invariant "no single inner call exceeds ~2/3 of
// AckWait", which is the cheaper half of the fix — raising AckWait instead
// would just make a genuinely dead consumer take twice as long to detect.
const userbotCallTimeout = 20 * time.Second

// joinInviteResult mirrors agent.go's "join_invite" op response shape
// exactly (group_id/title/is_admin) — kept as its own small type here
// rather than importing services/userbot-pool (services depend on shared,
// never on each other; the two communicate only through
// shared/userbotagent's JSON payloads).
type joinInviteResult struct {
	GroupID int64  `json:"group_id"`
	Title   string `json:"title"`
	IsAdmin bool   `json:"is_admin"`
}

func (h *Handler) handleInstallHelperCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)

	slot, err := h.resolveHelperSlot(ctx)
	if err != nil {
		h.log.Warn("installhelper: resolving helper account failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
		h.replyInstallHelper(ctx, event, lang, "cmd.installhelper_join_failed")
		return
	}

	// Prefer joining via the group's own public @username
	// (client.JoinPublicUsername, userbot-pool's "join_username" op) over
	// generating an invite link, whenever the group has one. Found live
	// 2026-09-09: for an already-public group, a freshly created
	// createChatInviteLink came back INVITE_HASH_EXPIRED on the very
	// first join attempt, every single time (not a "link went stale"
	// problem — the mechanism itself is unreliable here) — a public
	// group's own username is a simpler, always-available join path that
	// sidesteps invite-link generation, and whatever quirk is in it,
	// entirely. getChatUsername failing or returning "" (private group)
	// falls back to the original invite-link flow unchanged.
	op, payload := "join_invite", map[string]string{"invite": ""}
	if username, err := h.getChatUsername(ctx, event.ChatID); err != nil {
		h.log.Warn("installhelper: checking for a public username failed — falling back to an invite link",
			logger.Error(err), logger.Int64("group_id", event.ChatID))
	} else if username != "" {
		op, payload = "join_username", map[string]string{"username": username}
	}

	if op == "join_invite" {
		// createInviteLink (telegram.go) is a direct, synchronous Bot-API
		// call — the same "runs straight from command-handler, not
		// through action-worker" precedent /newlink already established,
		// needed here because the freshly created link's URL must be in
		// hand before the next step (asking the userbot to join it) can
		// even begin.
		link, err := h.createInviteLink(ctx, event.ChatID, "install-helper", 0, 0, false)
		if err != nil {
			h.log.Warn("installhelper: creating invite link failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
			h.replyInstallHelper(ctx, event, lang, "cmd.installhelper_link_failed")
			return
		}
		payload = map[string]string{"invite": link}
	}

	// Everything past this point is detached — same fix, and for the same
	// reason, as /joinallbots' own handleJoinAllBotsCommand → finishJoinAllBots
	// split (joinallbots.go): the remaining steps are a real MTProto join
	// (userbotJoinTimeout, 30s — already equal to CMD_ACK_WAIT on its own),
	// then a live getChatAdministrators call, then two more datastore round
	// trips. Run synchronously here that is comfortably past 30s in the bad
	// case, at which point JetStream assumes this consumer died and
	// redelivers the command message before handler.go's own `_ = msg.Ack()`
	// ever runs — a second helper join fired at Telegram, and a fresh
	// backlog for every other command queued behind this one.
	//
	// Nothing below needs to complete before the ack: every reply this
	// command makes already goes out asynchronously through
	// replyInstallHelper's own publishBestEffort, so the admin sees exactly
	// the same messages, in the same order, whichever goroutine sends them.
	go h.finishInstallHelper(ctx, event, lang, op, payload, slot)
}

// finishInstallHelper is handleInstallHelperCommand's own continuation,
// split out so the command handler itself can return (and get acked)
// immediately — see that function's own doc comment for why. The behavior
// from here down, including every log line, audit-log write, locale key and
// early return, is unchanged from when this ran inline — op/payload is the
// only thing that varies between the invite-link and public-username join
// paths (see the caller's own doc comment for why one is preferred).
func (h *Handler) finishInstallHelper(ctx context.Context, event models.CommandEvent, lang locale.Lang, op string, payload map[string]string, slot string) {
	respPayload, err := userbotagent.Call(ctx, h.js, slot, op, payload, userbotJoinTimeout)
	if err != nil {
		h.log.Warn("installhelper: userbot join failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
		h.replyInstallHelper(ctx, event, lang, "cmd.installhelper_join_failed")
		return
	}
	var joined joinInviteResult
	if jsonErr := json.Unmarshal(respPayload, &joined); jsonErr != nil {
		// The join itself already succeeded (Call only returns a non-nil
		// error for an actual op failure — see userbotagent.Call's own
		// comment) — a response we can't parse is a shape-drift bug, not a
		// reason to tell the admin the join failed when it didn't.
		h.log.Warn("installhelper: parsing join_invite response failed — join itself succeeded", logger.Error(jsonErr), logger.Int64("group_id", event.ChatID))
	}

	canPromote, err := h.apiBotCanPromoteHere(ctx, event)
	if err != nil {
		h.log.Warn("installhelper: checking this bot's own promote rights failed — asking admin to promote manually",
			logger.Error(err), logger.Int64("group_id", event.ChatID))
	}

	if !canPromote {
		if err := h.auditRequired(ctx, pgstore.AuditEntry{
			GroupID: event.ChatID, ActorID: event.UserID, Action: "installhelper",
			Reason: "helper bot joined — this bot has no promote rights here, manual promotion needed",
		}); err != nil {
			h.replyAndCleanup(ctx, event, auditFailureText(lang))
			return
		}
		h.replyInstallHelper(ctx, event, lang, "cmd.installhelper_joined_manual")
		return
	}

	// The join_invite response carries what the join itself found
	// (group/title/is_admin), not the account's own numeric Telegram user
	// id — GetUserbotIDInGroup reads that back from the exact same
	// RecordGroupMembership row the join just wrote (shared/pgstore/
	// userbothelper.go), rather than extending that op's payload for this
	// one caller's convenience.
	userbotID, found, err := h.pg.GetUserbotIDInGroup(ctx, event.ChatID)
	if err != nil || !found {
		h.log.Warn("installhelper: could not resolve the userbot's own user id — asking admin to promote manually",
			logger.Error(err), logger.Int64("group_id", event.ChatID))
		if err := h.auditRequired(ctx, pgstore.AuditEntry{
			GroupID: event.ChatID, ActorID: event.UserID, Action: "installhelper",
			Reason: "helper bot joined — could not resolve its user id, manual promotion needed",
		}); err != nil {
			h.replyAndCleanup(ctx, event, auditFailureText(lang))
			return
		}
		h.replyInstallHelper(ctx, event, lang, "cmd.installhelper_joined_manual")
		return
	}

	// 2026-09-01 explicit user request: an account's own stored fleet tag
	// (set via "/userbotlogin type <uuid> <name>") must land in its admin
	// custom title whenever THIS bot promotes it — not just on the passive
	// auto-detect path (eventsmanager.handleUserbotJoin already did this;
	// this manual, on-purpose /installhelper path had been missed). A
	// lookup failure is treated the same as "no tag set" — best-effort,
	// same fail-soft posture as apiBotCanPromoteHere above, since a
	// promote with the wrong title is far better than skipping it.
	title := defaultHelperAdminTitle
	if tag, found, err := h.pg.GetFleetAccountTag(ctx, userbotID); err != nil {
		h.log.Warn("installhelper: looking up stored custom tag failed — using default",
			logger.Error(err), logger.Int64("group_id", event.ChatID), logger.Int64("user_id", userbotID))
	} else if found {
		title = tag
	}

	// Same async ActionPromote path /promote itself publishes (see
	// permissions.go's mapCommandToAction and action-worker's own
	// case models.ActionPromote) — no BotID pin, so action-worker picks
	// any candidate bot present in the group, exactly like every other
	// moderation action this package publishes.
	promoteReq := models.ActionRequest{
		GroupID:     event.ChatID,
		UserID:      userbotID,
		Action:      models.ActionPromote,
		CustomTitle: title,
		Reason:      fmt.Sprintf("cmd:installhelper by admin:%d", event.UserID),
	}
	h.publishBestEffort(ctx, promoteReq.ActionSubject(), promoteReq)

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, TargetID: userbotID, ActorID: event.UserID, Action: "installhelper",
		Reason: "helper bot joined and promoted",
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return
	}
	h.replyInstallHelper(ctx, event, lang, "cmd.installhelper_joined_promoted")
}

// apiBotCanPromoteHere answers "does THIS Bot-API bot itself already have
// promote rights in this group" — reusing getChatAdministrators
// (telegram.go), the exact same live Telegram lookup /reloadadmins already
// derives every admin's real permission bits from, rather than inventing a
// second way to ask Telegram the same question. event.BotLabel resolves
// to this bot's own numeric id via resolveBotIDFromLabel, the same
// resolution /userbotlogin's own replyDM and every other BotLabel-aware
// handler in this package already relies on.
func (h *Handler) apiBotCanPromoteHere(ctx context.Context, event models.CommandEvent) (bool, error) {
	botID, ok := resolveBotIDFromLabel(event.BotLabel)
	if !ok {
		return false, fmt.Errorf("no bot label on event — cannot resolve this bot's own id")
	}
	admins, err := h.getChatAdministrators(ctx, event.ChatID)
	if err != nil {
		return false, err
	}
	for _, a := range admins {
		if a.UserID == botID {
			return a.Status == "administrator" && a.CanPromoteMembers, nil
		}
	}
	return false, nil
}

func (h *Handler) replyInstallHelper(ctx context.Context, event models.CommandEvent, lang locale.Lang, key string) {
	reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, key)}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)
	h.cleanupCommandMessage(ctx, event)
}

// userbotlogin.go relays a super admin's answer during a
// services/userbot-pool (or services/userbot-login) account's interactive
// MTProto login back to that service (Plan 090, 2026-08-30 explicit user
// request: no terminal for login — the service DMs the admin over the
// normal action-queue path, see userbotpool/natsauth.go, and blocks on
// shared/userbotlogin's KV relay for the reply this command writes), plus
// "new"/"run" (2026-08-30, same day, two explicit follow-up requests):
// "new" allocates a fresh account slot and, in one step, asks
// services/orchestrator to actually launch a userbot-login container for
// it — see orchestratorsvc's own package doc comment for why that launch
// is a separate, Docker-socket-isolated service rather than something
// done here directly. "run" repeats just the launch for an existing slot
// (e.g. after a container crashed), without generating a new one.
package cmdhandler

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/userbotagent"
	"github.com/mrjvadi/antispamV2/shared/userbotlogin"
)

// orchestratorInboxSlot must match orchestratorsvc's own inboxSlot
// constant — the two are independent modules with no shared package to
// define this once, so it's a plain literal on both sides, same as this
// project's other cross-service NATS-subject-name conventions.
const orchestratorInboxSlot = "orchestrator"

// handleUserbotloginCommand handles six shapes of "/userbotlogin ...":
//
//   - "" (no args) — the usage card.
//   - "new" — allocate a fresh account slot and launch its container in
//     one step.
//   - "run <slot>" — (re-)launch the container for an existing slot,
//     without generating a new one.
//   - "type <uuid|name> <type>" — set an already-logged-in account's type
//     (its capability category — non-unique, many accounts can share one
//     type at once, see userbotTypes' own doc comment) — see
//     handleUserbotloginType's own doc comment. Deliberately its own
//     verb, not a bare "<slot> <value>" two-argument form, so it can
//     never be confused with the relay case immediately below.
//   - "name <uuid|name> <name>" — set (or rename) an already-logged-in
//     account's own unique, human-assigned label — see
//     handleUserbotloginName's own doc comment. Also its own verb, for
//     the same reason as "type" above.
//   - "<slot> <value>" — the original relay: slot identifies which
//     account is waiting, value is whatever that account's natsauth.go is
//     currently blocked asking for (phone, code, or 2FA password — this
//     command has no way to know which, and doesn't need to:
//     shared/userbotlogin's relay is a single-slot mailbox, so whichever
//     question is actually pending consumes it).
//
// DM-only, gated on isSuperAdmin inside the handler itself — same pattern
// as /global* in globaladmin.go — not the generic per-group permission
// gate, since this has no group context at all.
func (h *Handler) handleUserbotloginCommand(ctx context.Context, event models.CommandEvent) {
	botID, has := resolveBotIDFromLabel(event.BotLabel)
	if !has {
		return
	}
	lang := locale.DefaultLang

	allowed, err := h.isSuperAdmin(ctx, event.UserID)
	if err != nil || !allowed {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.panel_no_permission"))
		return
	}

	args := strings.TrimSpace(event.Args)

	if args == "" {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.userbotlogin_usage"))
		return
	}
	if strings.EqualFold(args, "new") {
		h.handleUserbotloginNew(ctx, event.ChatID, botID, lang, "")
		return
	}
	// "new <name>" — an explicit, meaningful slot instead of a random
	// one (2026-08-31 explicit user request: "بیا داخل /userbotlogin این
	// کامند نوع هم بتونیم تعیین کنیم" — let this command's [account] type
	// be specifiable too — the same day "helper" became this fleet's own
	// named always-on account instead of an arbitrary generated id).
	if rest, ok := cutPrefixFold(args, "new "); ok {
		h.handleUserbotloginNew(ctx, event.ChatID, botID, lang, strings.TrimSpace(rest))
		return
	}
	if rest, ok := strings.CutPrefix(args, "run "); ok {
		h.handleUserbotloginRun(ctx, event.ChatID, botID, lang, strings.TrimSpace(rest))
		return
	}
	// "type <uuid|name> <type>" — deliberately its own verb (not a bare
	// two-argument form) so it can never be mistaken for the relay case
	// below, which already owns every other "<slot> <value>" shape.
	if rest, ok := cutPrefixFold(args, "type "); ok {
		fields := strings.Fields(rest)
		if len(fields) != 2 {
			h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.userbotlogin_type_usage"))
			return
		}
		h.handleUserbotloginType(ctx, event.ChatID, botID, lang, fields[0], fields[1])
		return
	}
	// "name <uuid|name> <name>" — same reasoning, its own verb so it can
	// never collide with either "type" above or the bare relay form below.
	// Split on just the first space (like the bare relay form below), not
	// strings.Fields, since a human-assigned name may itself contain
	// spaces (e.g. "Music Bot 3").
	if rest, ok := cutPrefixFold(args, "name "); ok {
		identifier, name, ok := strings.Cut(strings.TrimSpace(rest), " ")
		name = strings.TrimSpace(name)
		if !ok || identifier == "" || name == "" {
			h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.userbotlogin_name_usage"))
			return
		}
		h.handleUserbotloginName(ctx, event.ChatID, botID, lang, identifier, name)
		return
	}

	slot, value, ok := strings.Cut(args, " ")
	if !ok || slot == "" || value == "" {
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.userbotlogin_answer_usage"))
		return
	}
	// "<slot> close" (2026-09-08 explicit user request) — its own reserved
	// value in this same slot-first shape, not a seventh top-level verb
	// like "new"/"run"/"type"/"name": the admin already knows this exact
	// "/userbotlogin <slot> ..." form from every question this command
	// itself asks (see natsauth.go's phoneQuestion/codeQuestion/
	// passwordQuestion), so closing a stuck one this same way is the
	// smallest possible thing to remember. See handleUserbotloginClose's
	// own doc comment for why stopping the container (not just relaying
	// a value) is what actually ends the retry loop.
	if strings.EqualFold(value, "close") {
		h.handleUserbotloginClose(ctx, event.ChatID, botID, lang, slot)
		return
	}

	if err := userbotlogin.PublishReply(ctx, h.js, slot, value); err != nil {
		h.log.Warn("userbotlogin: publish reply failed", logger.Error(err))
		h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.userbotlogin_answer_failed"))
		return
	}
	h.replyDM(ctx, event.ChatID, botID, locale.T(lang, "cmd.userbotlogin_answer_sent"))
}

// handleUserbotloginNew allocates a fresh account slot and launches it in
// one step — a separate confirm-then-run round trip (the original design)
// added a copy-paste step with no real benefit to the admin, so "new" now
// does both. customSlot, when non-empty ("new <name>"), is used verbatim
// instead of a random one — validated with the exact same character rule
// orchestratorsvc's own validateLaunch enforces server-side, so a bad name
// is rejected here with a clear reason instead of failing one hop later
// with a generic "policy rejected" error.
func (h *Handler) handleUserbotloginNew(ctx context.Context, chatID, botID int64, lang locale.Lang, customSlot string) {
	slot := newAccountSlot()
	if customSlot != "" {
		if err := validateAccountSlotName(customSlot); err != nil {
			h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_new_failed", err.Error()))
			return
		}
		slot = customSlot
	}
	if err := h.launchUserbotContainer(ctx, slot); err != nil {
		h.log.Warn("userbotlogin: orchestrator launch failed", logger.Error(err), logger.String("slot", slot))
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_new_failed", err.Error()))
		return
	}
	h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_new_done", slot))
}

// validateAccountSlotName mirrors orchestratorsvc's own validateLaunch
// exactly (same maxSlotLength, same allowed character set) — the two
// packages can't share a helper (services depend on shared, never on each
// other), so this is a deliberate, tracked duplicate: any admin-typed
// slot name gets rejected here, before ever reaching the Docker-socket
// service, with a message naming the actual problem.
func validateAccountSlotName(slot string) error {
	const maxSlotLength = 64
	if len(slot) > maxSlotLength {
		return fmt.Errorf("slot name is too long (%d chars, max %d)", len(slot), maxSlotLength)
	}
	for _, r := range slot {
		isAllowed := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '.' || r == '-'
		if !isAllowed {
			return fmt.Errorf("slot name contains a character not allowed in a container name: %q", r)
		}
	}
	return nil
}

// userbotTypes is the fixed set of recognized "/userbotlogin type" values —
// each name a defined role with its own capability set, not an arbitrary
// label (2026-09-01 explicit user correction). Exactly one exists today:
// "helper" — this fleet's always-on account that joins groups, delegates
// large purges (cmdhandler/purge.go's userbotPurgeSlot), answers /ping
// (action-worker's userbotPingSlot), and joins arbitrary invite links
// on request (installhelper.go/jointolink.go's userbotHelperSlot) — add a
// new entry here only once a real, distinct capability set for it exists
// elsewhere in the codebase, not speculatively ahead of one.
var userbotTypes = map[string]bool{
	"helper": true,
}

// knownUserbotTypesList renders userbotTypes for an error message — a
// plain comma-joined list, not a locale-formatted one, since type names
// are identifiers (like "helper"), not translatable text.
func knownUserbotTypesList() string {
	names := make([]string, 0, len(userbotTypes))
	for name := range userbotTypes {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// cutPrefixFold is strings.CutPrefix, case-insensitively on the prefix
// only — "New helper", "NEW helper", and "new helper" all match "new ",
// and the returned rest keeps its own original case (a slot name like
// "Helper" should stay exactly as typed, not get silently lowercased).
func cutPrefixFold(s, prefix string) (rest string, ok bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return "", false
	}
	return s[len(prefix):], true
}

// handleUserbotloginClose asks services/orchestrator (the only service
// with the Docker socket — see that package's own doc comment) to stop
// whichever running container currently carries USERBOT_ACCOUNT_ID=slot,
// however it was started (an orchestrator-launched login container or one
// of the fixed docker-compose services). This is deliberately NOT just
// userbotlogin.PublishReply with some reserved sentinel value: every
// container in this fleet (including these) runs with an
// "unless-stopped"-shaped restart policy, so a login stuck asking for a
// phone/code the admin can't currently answer would otherwise just keep
// restarting and re-asking every time NatsAuthenticator's own ask()
// eventually times out (10 minutes) — relaying a value, even a special
// one, doesn't touch that loop at all. Actually stopping the container
// does: Docker's SIGTERM cancels this project's own service ctx
// (bootstrap.Run's standard shutdown path), which unblocks
// shared/userbotlogin.WaitForReply immediately if a question was pending,
// AND an explicitly-stopped "unless-stopped" container is the one case
// Docker's own restart policy promises not to bring back on its own — the
// loop actually ends, not just runs one iteration faster.
func (h *Handler) handleUserbotloginClose(ctx context.Context, chatID, botID int64, lang locale.Lang, slot string) {
	payload := map[string]string{"slot": slot}
	raw, err := userbotagent.Call(ctx, h.js, orchestratorInboxSlot, "stop_userbot", payload, userbotCallTimeout)
	if err != nil {
		h.log.Warn("userbotlogin close: orchestrator stop failed", logger.Error(err), logger.String("slot", slot))
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_close_failed", slot, err.Error()))
		return
	}
	var resp struct {
		Stopped        bool     `json:"stopped"`
		ContainerNames []string `json:"container_names"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		h.log.Warn("userbotlogin close: malformed orchestrator response", logger.Error(err), logger.String("slot", slot))
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_close_failed", slot, err.Error()))
		return
	}
	if !resp.Stopped {
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_close_not_running", slot))
		return
	}
	h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_close_done", slot, strings.Join(resp.ContainerNames, "، ")))
}

// handleUserbotloginRun (re-)launches the container for an already-known
// slot — e.g. its container crashed, or "new" reported a failure and the
// admin wants to retry the exact same slot rather than allocating another.
func (h *Handler) handleUserbotloginRun(ctx context.Context, chatID, botID int64, lang locale.Lang, slot string) {
	if slot == "" {
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_run_usage"))
		return
	}
	if err := h.launchUserbotContainer(ctx, slot); err != nil {
		h.log.Warn("userbotlogin: orchestrator launch failed", logger.Error(err), logger.String("slot", slot))
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_run_failed", slot, err.Error()))
		return
	}
	h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_run_done", slot))
}

// handleUserbotloginType sets an already-logged-in account's type — its
// capability category (see userbotTypes' own doc comment) — identified by
// identifier, which may be either the account's real slot/UUID or its
// separately-assigned name (FindUserbotSlotByNameOrUUID resolves either
// form to the underlying slot).
//
// 2026-09-01 explicit user correction, replacing two earlier passes' wrong
// premise: "UUID شناسه هست... Type نوع اکانت هست شاید ۱۰۰ تا از یه نوع
// باشه" — UUID is the permanent identity, type is a non-unique category
// (many accounts can share one type at once). There is therefore no
// "holder" to evict, nothing to rename, and no container to stop or
// relaunch — this account keeps running exactly as it already was, under
// its own permanent slot/UUID, for its entire time in this function; only
// its type column changes. The whole previous "retire the old holder to a
// freshly generated slot" swap mechanism (GetUserbotSession on the target
// type name, stopUserbotContainer + RenameUserbotSlot + relaunch) is gone
// because the premise it was built on — that a type could only ever have
// one holder — was itself wrong.
//
// The sequence:
//
//  1. Validate newType against userbotTypes — reject an unrecognized type
//     with a clear error naming the real options, same as before.
//  2. Resolve identifier to a slot (FindUserbotSlotByNameOrUUID) and
//     confirm that slot has a completed login (GetUserbotSession,
//     UserID != 0) — there is nothing real to type otherwise.
//  3. SetUserbotType — a plain UPDATE, no uniqueness concern at all.
//  4. Best-effort: stamp the type's own tag onto the account's
//     bots.custom_title (SetFleetAccountTag) — the type name IS the
//     admin-tag for now, capitalized to match the one tag already in
//     production use — so events-manager's handleUserbotJoin picks it up
//     on this account's next group join instead of the hardcoded
//     "Helper" default.
func (h *Handler) handleUserbotloginType(ctx context.Context, chatID, botID int64, lang locale.Lang, identifier, newType string) {
	newType = strings.ToLower(strings.TrimSpace(newType))
	if !userbotTypes[newType] {
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_type_unknown", newType, knownUserbotTypesList()))
		return
	}

	slot, found, err := h.pg.FindUserbotSlotByNameOrUUID(ctx, identifier)
	if err != nil {
		h.log.Warn("userbotlogin type: resolving identifier failed", logger.Error(err), logger.String("identifier", identifier))
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_type_failed", identifier, err.Error()))
		return
	}
	if !found {
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_type_not_found", identifier))
		return
	}

	session, sessionFound, err := h.pg.GetUserbotSession(ctx, slot)
	if err != nil {
		h.log.Warn("userbotlogin type: looking up session failed", logger.Error(err), logger.String("slot", slot))
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_type_failed", identifier, err.Error()))
		return
	}
	if !sessionFound || session.UserID == 0 {
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_type_not_found", identifier))
		return
	}

	if err := h.pg.SetUserbotType(ctx, slot, newType); err != nil {
		h.log.Warn("userbotlogin type: setting type failed", logger.Error(err), logger.String("slot", slot), logger.String("type", newType))
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_type_failed", identifier, err.Error()))
		return
	}

	// Best-effort: a failure here doesn't undo the type change that
	// already succeeded, it just leaves the account on whatever tag (or
	// the "Helper" fallback) it already had.
	tag := strings.ToUpper(newType[:1]) + newType[1:]
	if err := h.pg.SetFleetAccountTag(ctx, session.UserID, tag); err != nil {
		h.log.Warn("userbotlogin type: storing custom tag failed", logger.Error(err), logger.Int64("user_id", session.UserID), logger.String("tag", tag))
	}

	h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_type_done", slot, newType))
}

// validateAccountName is /userbotlogin name's own light validation — name
// (db/migrations/032_userbot_name_type.sql) is a human-facing label, never
// a Docker container name the way slot is, so it only needs to be
// non-empty and within a sane length, not restricted to
// validateAccountSlotName's container-safe character set.
func validateAccountName(name string) error {
	const maxNameLength = 64
	if name == "" {
		return fmt.Errorf("name must not be empty")
	}
	if utf8.RuneCountInString(name) > maxNameLength {
		return fmt.Errorf("name is too long (max %d characters)", maxNameLength)
	}
	return nil
}

// handleUserbotloginName sets (or renames) an already-logged-in account's
// own unique, human-assigned label — identifier resolves the same way
// handleUserbotloginType's does (real slot/UUID or an existing name), so
// an admin who already named an account can rename it again by its
// current name instead of having to remember its raw UUID. Unlike type,
// name carries a real per-account uniqueness constraint
// (pgstore.ErrUserbotNameTaken), surfaced here as a clear "already taken"
// reply rather than a raw constraint error.
func (h *Handler) handleUserbotloginName(ctx context.Context, chatID, botID int64, lang locale.Lang, identifier, name string) {
	if err := validateAccountName(name); err != nil {
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_name_failed", identifier, err.Error()))
		return
	}

	slot, found, err := h.pg.FindUserbotSlotByNameOrUUID(ctx, identifier)
	if err != nil {
		h.log.Warn("userbotlogin name: resolving identifier failed", logger.Error(err), logger.String("identifier", identifier))
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_name_failed", identifier, err.Error()))
		return
	}
	if !found {
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_name_not_found", identifier))
		return
	}

	if err := h.pg.SetUserbotName(ctx, slot, name); err != nil {
		if errors.Is(err, pgstore.ErrUserbotNameTaken) {
			h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_name_taken", name))
			return
		}
		if errors.Is(err, sql.ErrNoRows) {
			h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_name_not_found", identifier))
			return
		}
		h.log.Warn("userbotlogin name: setting name failed", logger.Error(err), logger.String("slot", slot), logger.String("name", name))
		h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_name_failed", identifier, err.Error()))
		return
	}

	h.replyDM(ctx, chatID, botID, locale.T(lang, "cmd.userbotlogin_name_done", slot, name))
}

// launchUserbotContainer asks services/orchestrator (the one service with
// the Docker socket mounted in) to launch a userbot-login container for
// slot. A container create+start round trip is a few seconds at most —
// well within what blocking this single command handler is fine for.
func (h *Handler) launchUserbotContainer(ctx context.Context, slot string) error {
	payload := map[string]string{"slot": slot}
	_, err := userbotagent.Call(ctx, h.js, orchestratorInboxSlot, "launch_userbot_login", payload, userbotCallTimeout)
	return err
}

// newAccountSlot generates a short, human-typeable account identifier —
// 8 hex characters (4 random bytes) rather than a full 36-character UUID,
// which is needlessly long to read back and retype/copy on a phone for
// what is, in practice, a handful of accounts a human will ever manage at
// once. Collision odds at that scale (1 in ~4 billion per pair) are not a
// real concern here.
func newAccountSlot() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Package userbotpool is services/userbot-pool — Plan 090 Phase 0: a single
// real Telegram USER account (MTProto, via github.com/gotd/td), logged in
// once via a dedicated throwaway phone number (never personal — see the
// plan's own Context section for why), that can join a group by invite
// link — something a Bot-API bot can never do on its own, since Telegram
// always requires a human admin to add a bot manually.
//
// Phase 0 scope, deliberately: ONE account, ONE configured group (via
// USERBOT_TARGET_INVITE), no multi-account load-balanced pool. The
// interactive login itself (2026-08-30, explicit user request) needs no
// terminal: the service DMs the fleet's super admins asking for phone/
// code/password over the exact same action-queue path any other reply
// uses, and blocks on shared/userbotlogin's KV relay for the answer —
// see natsauth.go. The session itself is stored AES-256-GCM encrypted in
// Postgres (dbsession.go), not a local file, so a redeploy on a different
// host or a lost volume never means a real re-login.
package userbotpool

import (
	"fmt"
	"strconv"
	"strings"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
)

// Config is loaded once at startup from environment variables — same
// convention as every other service's LoadConfig (see e.g.
// services/nsfw-model/nsfwmodel/config.go).
type Config struct {
	// APIID/APIHash come from https://my.telegram.org — "API development
	// tools" — shared across every account in the pool (Phase 0 has one).
	APIID   int
	APIHash string
	// AccountSlot identifies this account within the pool — a stable
	// operator-assigned label (not the Telegram user ID, which isn't
	// known until after first login) keying both the encrypted session
	// row (db/migrations/029_userbot_sessions.sql) and the login-relay
	// exchange (shared/userbotlogin) for this specific process instance.
	AccountSlot string
	// SessionEncKeyHex is the AES-256 key (32 bytes, hex-encoded — 64
	// hex chars) protecting the session at rest. Generate with
	// `openssl rand -hex 32`, same convention as this project's existing
	// GROUPINTEL_HMAC_KEY.
	SessionEncKeyHex string
	// TargetInvite is the single group this Phase 0 pilot joins on
	// startup — a plain t.me invite link/hash. Later phases replace this
	// with a real "which group needs a userbot next" trigger.
	TargetInvite string
	// AdminIDs are who natsauth.go DMs when this account needs
	// phone/code/password during login — reuses the exact same
	// SUPER_ADMIN_IDS env var command-handler's own root/bootstrap
	// authorization tier reads, rather than inventing a second list of
	// the same people.
	AdminIDs []int64
	// NotifyBotID is which of the fleet's own Bot-API bots natsauth.go's
	// proactive DM (asking for phone/code/password) sends from — parsed
	// from BOT_TOKENS/BOT_TOKEN's own first token (every bot token's own
	// prefix, up to the first ":", IS its numeric id — no API call
	// needed). Deliberately explicit rather than omitted: found live on
	// the 2026-08-30 first real login attempt — a models.ActionRequest
	// with no BotID falls to action-worker's CANDIDATE selection, which
	// requires a bot already recorded as a member of that chat
	// (botregistry.RecordGroupMembership) — a private DM the fleet has
	// never sent anything to before has no such candidate, so the
	// message silently never went out ("no eligible action bot for
	// group", retried forever). Pinning a real BotID skips candidate
	// selection entirely, the same way every /global* command's own
	// replyDM already does via resolveBotIDFromLabel.
	NotifyBotID int64
}

// LoadConfig reads and validates Config from the environment. APIID/APIHash,
// the encryption key, and at least one admin ID are required — a userbot
// that can neither decrypt a session nor ask anyone for a new one can't do
// anything, so failing loudly here (not fail-open) is correct: unlike a
// locale catalog or a lock definition, there is no safe degraded mode for
// "no Telegram account configured at all."
func LoadConfig() (Config, error) {
	apiID := sharedcfg.Int("USERBOT_API_ID", 0)
	apiHash := sharedcfg.Env("USERBOT_API_HASH", "")
	encKey := sharedcfg.Env("USERBOT_SESSION_ENC_KEY", "")
	slot := sharedcfg.Env("USERBOT_ACCOUNT_ID", "default")
	targetInvite := sharedcfg.Env("USERBOT_TARGET_INVITE", "")
	adminIDs := parseAdminIDs(sharedcfg.Env("SUPER_ADMIN_IDS", ""))
	rawTokens := sharedcfg.Env("BOT_TOKENS", sharedcfg.Env("BOT_TOKEN", ""))
	firstToken, _, _ := strings.Cut(rawTokens, ",")
	notifyBotID, ok := parseBotIDFromToken(firstToken)

	if apiID == 0 || apiHash == "" {
		return Config{}, fmt.Errorf("userbotpool: USERBOT_API_ID and USERBOT_API_HASH are required (get them from https://my.telegram.org)")
	}
	if encKey == "" {
		return Config{}, fmt.Errorf("userbotpool: USERBOT_SESSION_ENC_KEY is required (generate with `openssl rand -hex 32`)")
	}
	if len(adminIDs) == 0 {
		return Config{}, fmt.Errorf("userbotpool: SUPER_ADMIN_IDS must list at least one admin to ask for login credentials")
	}
	if !ok {
		return Config{}, fmt.Errorf("userbotpool: could not parse a bot id from BOT_TOKENS/BOT_TOKEN — needed to send the login DM")
	}

	return Config{
		APIID:            apiID,
		APIHash:          apiHash,
		AccountSlot:      slot,
		SessionEncKeyHex: encKey,
		TargetInvite:     targetInvite,
		AdminIDs:         adminIDs,
		NotifyBotID:      notifyBotID,
	}, nil
}

// parseBotIDFromToken mirrors cmdhandler's own resolveBotIDFromToken — a
// bot token's own numeric prefix (up to the first ":") IS its id, so no
// API call is needed. Duplicated rather than imported for the same
// reason as parseAdminIDs below.
func parseBotIDFromToken(token string) (int64, bool) {
	idStr, _, ok := strings.Cut(token, ":")
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// parseAdminIDs mirrors cmdhandler's own parseSuperAdminIDs (comma-
// separated numeric IDs) — duplicated rather than imported, since pulling
// in the whole command-handler package for one helper isn't worth the
// coupling.
func parseAdminIDs(raw string) []int64 {
	var ids []int64
	for _, s := range strings.Split(raw, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if id, err := strconv.ParseInt(s, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

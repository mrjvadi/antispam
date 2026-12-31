package userbotpool

import (
	"context"

	"github.com/go-faster/errors"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/botregistry"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/publisher"
)

// Service is the Phase 0 pilot: on Start, restore (or interactively
// create, via natsauth.go's DM-relay flow — never a terminal) a session,
// connect, join the one configured group, self-check admin status,
// announce if not admin, and register into the existing
// shared/botregistry exactly like a Bot-API action bot does on join —
// so it is transparently visible to botregistry.CandidateActionBots with
// zero schema change.
//
// Config is loaded lazily, inside Start (not accepted as a NewService
// argument) — deliberately: work.go (the monolith entrypoint the real
// Docker image actually builds, see plan 090's own "wiring" checklist)
// constructs every service's Service value unconditionally at binary
// startup regardless of which one SERVICE actually selects, so eagerly
// calling LoadConfig() here would make USERBOT_API_ID/USERBOT_API_HASH/
// USERBOT_SESSION_ENC_KEY/SUPER_ADMIN_IDS effectively required for EVERY
// service in the fleet the moment this one gets wired into that map —
// group-intelligence is this codebase's one existing exception to that
// rule, and its own comment already flags why: "every other service in
// this monolith doesn't need it." This service is not meant to be a
// second such exception.
type Service struct {
	bots *botregistry.Store
	pg   *pgstore.Store
	js   jetstream.JetStream
	pub  *publisher.Publisher
	// settings resolves a group's own /setlanguage choice (Settings.Language)
	// so every group-facing message this account sends (the promote-me
	// announcement, the "ping_reply" agent op) speaks that group's
	// configured language instead of always Persian — 2026-08-31 explicit
	// user request. Nil-safe (resolveLanguage below), same convention as
	// action-worker's own w.settings — a Service built without one (unit
	// tests) just always falls back to locale.DefaultLang.
	settings *groupsettings.Store
	log      *logger.Logger
	// gate overrides agentgate.go's production gate deps field by field
	// in tests; nil in production.
	gate *agentGateDeps
}

func NewService(bots *botregistry.Store, pg *pgstore.Store, js jetstream.JetStream, pub *publisher.Publisher, settings *groupsettings.Store, log *logger.Logger) *Service {
	return &Service{bots: bots, pg: pg, js: js, pub: pub, settings: settings, log: log}
}

// resolveLanguage answers which locale.Lang chatID's group is configured
// for — mirrors action-worker's own ActionPing handler exactly (worker.go):
// locale.DefaultLang unless a live groupsettings.Get succeeds AND the group
// actually has a non-empty Language set. Used everywhere in this package a
// message is sent into a specific, already-known group (the promote-me
// announcement in joinAndRegister, the "ping_reply" agent op) so that text
// speaks the group's own configured language instead of always Persian.
func (s *Service) resolveLanguage(ctx context.Context, chatID int64) locale.Lang {
	lang := locale.DefaultLang
	if s.settings != nil {
		if snap, err := s.settings.Get(ctx, chatID); err == nil && snap.Settings.Language != "" {
			lang = locale.Lang(snap.Settings.Language)
		}
	}
	return lang
}

func (s *Service) Name() string { return "userbot-pool" }

// Start connects the account (logging in interactively via NATS-relayed
// admin DMs if no valid session exists yet — see natsauth.go) and, if
// TargetInvite is configured, joins it once. Phase 0 has no queue/retry
// loop for new joins — see the plan's later phases for that — so this
// simply blocks keeping the MTProto connection alive until ctx is
// cancelled, exactly like every other service's Start(ctx) in this
// project.
func (s *Service) Start(ctx context.Context) error {
	cfg, err := LoadConfig()
	if err != nil {
		return errors.Wrap(err, "config")
	}

	storage, err := NewDBSessionStorage(s.pg, cfg.AccountSlot, cfg.SessionEncKeyHex)
	if err != nil {
		return errors.Wrap(err, "session storage")
	}

	tgClient := telegram.NewClient(cfg.APIID, cfg.APIHash, telegram.Options{
		SessionStorage: storage,
	})

	return tgClient.Run(ctx, func(ctx context.Context) error {
		if err := s.ensureAuthorized(ctx, tgClient, cfg); err != nil {
			return errors.Wrap(err, "authorize")
		}

		client, err := newClient(ctx, tgClient)
		if err != nil {
			return err
		}
		s.log.Info("userbot-pool: authorized", logger.Int64("user_id", client.SelfID()))
		if err := storage.RecordOwner(ctx, client.SelfID()); err != nil {
			s.log.Warn("userbot-pool: recording session owner failed (non-fatal)", logger.Error(err))
		}

		// shared/botregistry.RecordGroupMembership (called by joinAndRegister
		// below and by agent.go's join_invite op) writes into
		// bot_group_permissions, whose bot_id column has a foreign key
		// against bots(id) — found live the first time a real group join
		// was attempted: "violates foreign key constraint
		// bot_group_permissions_bot_id_fkey", since nothing had ever
		// inserted this account's row into bots (that table is normally
		// populated by gateway's botmanager for real Bot-API tokens only).
		// No real token/hash exists for a userbot, so tokenHash/mode are
		// placeholders — this row exists purely to satisfy the FK and to
		// make IsKnownBot recognize this account as "one of ours".
		if err := s.pg.UpsertBotRegistry(ctx, client.SelfID(), "userbot-"+cfg.AccountSlot, client.Username(), "userbot", "userbot", ""); err != nil {
			s.log.Warn("userbot-pool: bots-table registration failed — group joins will fail their FK check", logger.Error(err))
		}

		if cfg.TargetInvite != "" {
			if _, _, _, _, err := s.joinAndRegister(ctx, client, cfg.TargetInvite); err != nil {
				s.log.Error("userbot-pool: join target invite failed", logger.Error(err))
			}
		}
		s.ensureSupportGroupJoined(ctx, client, cfg)

		// Generic remote-control channel (agent.go) — runs regardless of
		// TargetInvite, since ops like "join_invite" are themselves how a
		// group gets added once this exists.
		go s.runAgentLoop(ctx, client, cfg.AccountSlot)

		<-ctx.Done()
		return nil
	})
}

// ensureAuthorized checks the restored session first — a valid one skips
// login entirely, every subsequent restart. Only when there is truly no
// session yet does it run the login flow against NatsAuthenticator, which
// asks for phone/code/password by DMing the configured admins and
// blocking on shared/userbotlogin's KV relay for each answer — no
// terminal, no stdin, ever, matching this being a long-running unattended
// process from the start.
//
// RunAuthFlow (authflow.go), not the library's own auth.NewFlow(...).Run —
// see that file's doc comment for the live incident this replaced: a
// single mistyped code used to abort the whole login and force restarting
// from the phone number again.
func (s *Service) ensureAuthorized(ctx context.Context, tgClient *telegram.Client, cfg Config) error {
	status, err := tgClient.Auth().Status(ctx)
	if err != nil {
		return errors.Wrap(err, "auth status")
	}
	if status.Authorized {
		return nil
	}

	s.log.Info("userbot-pool: no valid session — starting interactive login via admin DM relay",
		logger.String("slot", cfg.AccountSlot))
	authenticator := NewNatsAuthenticator(s.js, s.pub, cfg.AccountSlot, cfg.AdminIDs, cfg.NotifyBotID)
	return RunAuthFlow(ctx, tgClient.Auth(), authenticator, s.log)
}

// joinAndRegister is the Phase 0 core sequence: join (or resolve, if
// already a member) → check admin → announce if not → RecordGroupMembership.
// Capability flags passed to RecordGroupMembership start as exactly what
// IsAdmin found — true for all four (ban/mute/delete/restrict) when admin,
// false otherwise; Phase 0 does not yet parse Telegram's real
// per-capability admin-rights payload (channels.getParticipant's
// AdminRights breakdown) the same known gap events-manager.handleBotAdded
// already has for Bot-API bots — worth closing for both together in a
// later pass.
//
// The single implementation shared with agent.go's "join_invite" op (which
// just calls this and shapes the response) — the two used to duplicate
// this sequence independently, and only one of the two copies converted
// the bare MTProto channel ID JoinByInvite returns into this project's
// -100-prefixed chat_id convention before persisting it, which is what
// produced the stray duplicate group rows found live 2026-08-31.
func (s *Service) joinAndRegister(ctx context.Context, client *Client, targetInvite string) (groupID int64, title string, channel *tg.InputChannel, isAdmin bool, err error) {
	return s.joinAndRegisterVia(ctx, client, func() (int64, string, *tg.InputChannel, error) {
		return client.JoinOrResolve(ctx, targetInvite)
	})
}

// joinAndRegisterByUsername mirrors joinAndRegister exactly, except the
// join itself goes through client.JoinPublicUsername (channels.joinChannel
// on a resolved public username) instead of a private invite-hash link —
// see that method's own doc comment for why /installhelper now prefers
// this path whenever the target group has a username. Every step past the
// join itself (admin check, promote-me announcement, DB registration,
// roster sync) is identical, so both entry points share joinAndRegisterVia
// rather than duplicating that sequence a second time.
func (s *Service) joinAndRegisterByUsername(ctx context.Context, client *Client, username string) (groupID int64, title string, channel *tg.InputChannel, isAdmin bool, err error) {
	return s.joinAndRegisterVia(ctx, client, func() (int64, string, *tg.InputChannel, error) {
		return client.JoinPublicUsername(ctx, username)
	})
}

// joinAndRegisterVia is joinAndRegister/joinAndRegisterByUsername's shared
// body — join is whichever MTProto join call the caller already selected;
// everything from here down (admin check, promote-me, group_members/
// bot_group_permissions registration, roster sync) is identical regardless
// of which mechanism actually put this account in the group.
func (s *Service) joinAndRegisterVia(ctx context.Context, client *Client, join func() (int64, string, *tg.InputChannel, error)) (groupID int64, title string, channel *tg.InputChannel, isAdmin bool, err error) {
	rawGroupID, title, channel, err := join()
	if err != nil {
		return 0, "", nil, false, errors.Wrap(err, "join group")
	}
	groupID = chatIDFromChannelID(rawGroupID)
	s.log.Info("userbot-pool: joined group", logger.Int64("group_id", groupID))

	isAdmin, err = client.IsAdmin(ctx, channel)
	if err != nil {
		return 0, "", nil, false, errors.Wrap(err, "check admin status")
	}
	if !isAdmin {
		lang := s.resolveLanguage(ctx, groupID)
		if sendErr := client.SendMessage(ctx, channel, locale.T(lang, "cmd.userbot_promote_me")); sendErr != nil {
			s.log.Error("userbot-pool: promote-me announcement failed", logger.Error(sendErr))
		}
	}

	// groups(id) is bot_group_permissions' other foreign key parent —
	// found live the first time a real group join was attempted: nothing
	// had ever UpsertGroup'd this chat_id, since that's normally done by
	// events-manager reacting to a Bot-API "bot added" update, which never
	// fires for a real user account joining.
	if err := s.pg.UpsertGroup(ctx, groupID, title, ""); err != nil {
		return 0, "", nil, false, errors.Wrap(err, "upsert group")
	}
	if err := s.bots.RecordGroupMembership(ctx, client.SelfID(), groupID, isAdmin, isAdmin, isAdmin, isAdmin); err != nil {
		return 0, "", nil, false, errors.Wrap(err, "record group membership")
	}
	s.log.Info("userbot-pool: registered in botregistry",
		logger.Int64("user_id", client.SelfID()), logger.Int64("group_id", groupID), logger.Bool("is_admin", isAdmin))

	// Full roster sync (2026-08-31 explicit user request: "وقتی user bot
	// وارد گروه میشه کل ممبر ها رو داخل دیتابیس ذخیره میکنه که اگه یه وقتی
	// یه کاربر داخل گروه یوزرنیم یه کاربر دیگه رو زد اون رو پاک نکنه" — when
	// the userbot joins a group, save the full member list, so a real
	// member's @username mention doesn't get wrongly deleted). A real
	// MTProto account can enumerate a group's complete membership via
	// channels.getParticipants; the Bot API never could (see
	// shared/pgstore/store.go's own doc comment above UpsertGroupMember:
	// "no Telegram API hands over a full member list, only individual
	// sightings"). This call is only the data-population half — teaching
	// message-analyzer's MentionRule to actually consult group_members
	// before flagging a mention is a separate, later change.
	//
	// Fire-and-forget: a large group means thousands of members, each
	// needing two Postgres round trips, which must never delay the join
	// confirmation / promote-me message an admin is waiting to see. Its own
	// context.Background()-derived context, not this call's ctx — ctx is
	// scoped to the join itself and may already be cancelled by the time a
	// big roster finishes syncing.
	go s.syncGroupRoster(context.Background(), client, channel, groupID)

	return groupID, title, channel, isAdmin, nil
}

// syncGroupRoster is joinAndRegister's fire-and-forget roster population —
// see the call site's doc comment for why. Best-effort throughout: any
// failure here is a nice-to-have gap in mention-lock accuracy, never a
// reason to alarm on (logged at Warn, not Error).
func (s *Service) syncGroupRoster(ctx context.Context, client *Client, channel *tg.InputChannel, groupID int64) {
	members, err := client.ListMembers(ctx, channel, 0)
	if err != nil {
		s.log.Warn("userbot-pool: roster sync — list members failed",
			logger.Int64("group_id", groupID), logger.Error(err))
		return
	}
	synced := 0
	for _, m := range members {
		if err := s.pg.UpsertUser(ctx, m.UserID, m.Username, m.FirstName, m.LastName, m.IsBot); err != nil {
			s.log.Warn("userbot-pool: roster sync — upsert user failed",
				logger.Int64("group_id", groupID), logger.Int64("user_id", m.UserID), logger.Error(err))
			continue
		}
		if err := s.pg.UpsertGroupMember(ctx, groupID, m.UserID); err != nil {
			s.log.Warn("userbot-pool: roster sync — upsert group member failed",
				logger.Int64("group_id", groupID), logger.Int64("user_id", m.UserID), logger.Error(err))
			continue
		}
		synced++
	}
	s.log.Info("userbot-pool: roster sync complete",
		logger.Int64("group_id", groupID), logger.Int("synced", synced), logger.Int("total", len(members)))
}

// supportGroupInvite is this project's own support group — every userbot
// account joins it unconditionally on every startup (2026-08-31, explicit
// user request: "این گروه پشتیبانی هست ... user bot ها همیشه باید اینجا
// جوین باشن و api bot رو هم اضافه کن بهش" — this is the support group,
// userbots must always be joined here, and add the API bot too), alongside
// whatever cfg.TargetInvite is configured per deployment. Fixed and
// hardcoded rather than an env var: unlike TargetInvite (a per-environment
// test group), this is the one project-wide constant every deployment
// joins the same real group for.
const supportGroupInvite = "https://t.me/+d1rppYV6ivA1ZWNk"

// ensureSupportGroupJoined joins supportGroupInvite (idempotent — see
// Client.JoinOrResolve) and brings the fleet's own Bot-API bot in with it,
// so support staff always find both a real account and the bot itself
// there. Best-effort throughout: a support-group hiccup must never block
// this account's actual startup.
func (s *Service) ensureSupportGroupJoined(ctx context.Context, client *Client, cfg Config) {
	_, _, channel, _, err := s.joinAndRegister(ctx, client, supportGroupInvite)
	if err != nil {
		s.log.Error("userbot-pool: join support group failed", logger.Error(err))
		return
	}
	if cfg.NotifyBotID <= 0 {
		return
	}
	username, ok, err := s.pg.GetBotUsername(ctx, cfg.NotifyBotID)
	if err != nil {
		s.log.Warn("userbot-pool: resolve api bot username failed", logger.Error(err))
		return
	}
	if !ok {
		s.log.Warn("userbot-pool: api bot has no recorded username — cannot invite it to the support group",
			logger.Int64("bot_id", cfg.NotifyBotID))
		return
	}
	if err := client.InviteUserByUsername(ctx, channel, username); err != nil {
		s.log.Warn("userbot-pool: adding api bot to support group failed", logger.Error(err))
		return
	}
	s.log.Info("userbot-pool: api bot is in the support group", logger.String("username", username))
}

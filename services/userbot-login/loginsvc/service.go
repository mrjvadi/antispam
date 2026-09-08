// Package loginsvc is services/userbot-login's whole job (2026-08-30
// explicit user request: "یه سرویس بساز که فقط کارش گرفتن شماره و سیو
// کردن سشن باشه" — build a service whose only job is taking the phone
// number and saving the session, as its own service, not another file
// bolted onto services/userbot-pool). It runs the interactive phone →
// code → (optional 2FA) login for one account slot and saves the
// resulting session — nothing else: no group joining, no agent loop.
//
// Why a whole separate module instead of a second file in
// services/userbot-pool: decoupling "get this account logged in" (a
// fragile, interactive, one-time step that depends on an admin actually
// being reachable and responsive) from "keep this account's pool member
// running" (a long-lived, unattended process) means a login retry never
// disturbs an already-authorized pool member sharing the same slot, and
// restarting the pool member later never re-triggers an interactive flow
// it has no way to complete unattended anyway. Once this service's login
// succeeds, services/userbot-pool's own Service (same account slot) picks
// up the now-authorized session from the same DB row on its own next
// start — its ensureAuthorized's Status check skips login entirely — so
// this service's job is simply done at that point; nothing needs to
// explicitly hand off between the two processes.
//
// Every actual piece of login logic — session storage, the admin-DM-relay
// authenticator, the retry-tolerant auth flow — is reused from
// services/userbot-pool/userbotpool (exported there for exactly this),
// not reimplemented here.
package loginsvc

import (
	"context"
	"time"

	"github.com/go-faster/errors"
	"github.com/gotd/td/telegram"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/services/userbot-pool/userbotpool"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/userbotagent"
)

// LoginService is deliberately the smallest thing that can log an account
// in and persist the result. See the package doc comment for why it's a
// separate service rather than a mode of services/userbot-pool.
type LoginService struct {
	pg  *pgstore.Store
	js  jetstream.JetStream
	pub *publisher.Publisher
	log *logger.Logger
}

func NewLoginService(pg *pgstore.Store, js jetstream.JetStream, pub *publisher.Publisher, log *logger.Logger) *LoginService {
	return &LoginService{pg: pg, js: js, pub: pub, log: log}
}

func (s *LoginService) Name() string { return "userbot-login" }

// Start loads the same USERBOT_* config userbotpool.Service does (lazily,
// for the exact same "don't make every service in the monolith require
// these env vars" reason documented on userbotpool.Config/LoadConfig),
// authorizes the account, then just idles — this process's actual job is
// finished the moment the login succeeds, but it stays up rather than
// exiting so restart:unless-stopped doesn't treat a successful login as a
// crash loop.
func (s *LoginService) Start(ctx context.Context) error {
	cfg, err := userbotpool.LoadConfig()
	if err != nil {
		return errors.Wrap(err, "config")
	}

	storage, err := userbotpool.NewDBSessionStorage(s.pg, cfg.AccountSlot, cfg.SessionEncKeyHex)
	if err != nil {
		return errors.Wrap(err, "session storage")
	}

	tgClient := telegram.NewClient(cfg.APIID, cfg.APIHash, telegram.Options{
		SessionStorage: storage,
	})

	return tgClient.Run(ctx, func(ctx context.Context) error {
		status, err := tgClient.Auth().Status(ctx)
		if err != nil {
			return errors.Wrap(err, "auth status")
		}
		if status.Authorized {
			s.log.Info("userbot-login: session already authorized — nothing to do",
				logger.String("slot", cfg.AccountSlot))
			<-ctx.Done()
			return nil
		}

		s.log.Info("userbot-login: starting interactive login via admin DM relay",
			logger.String("slot", cfg.AccountSlot))
		authenticator := userbotpool.NewNatsAuthenticator(s.js, s.pub, cfg.AccountSlot, cfg.AdminIDs, cfg.NotifyBotID)
		if err := userbotpool.RunAuthFlow(ctx, tgClient.Auth(), authenticator, s.log); err != nil {
			return errors.Wrap(err, "authorize")
		}

		self, err := tgClient.Self(ctx)
		if err != nil {
			s.log.Warn("userbot-login: session saved but resolving self failed (non-fatal)", logger.Error(err))
			<-ctx.Done()
			return nil
		}
		s.log.Info("userbot-login: session saved", logger.String("slot", cfg.AccountSlot), logger.Int64("user_id", self.ID))
		if err := storage.RecordOwner(ctx, self.ID); err != nil {
			s.log.Warn("userbot-login: recording session owner failed (non-fatal)", logger.Error(err))
		}

		// Closes the real gap found live 2026-08-31: this package's own
		// doc comment above already assumed "services/userbot-pool's own
		// Service (same account slot) picks up the now-authorized session
		// on its own next start" — but nothing had ever actually started
		// that next process. A slot could finish login here and then just
		// sit authorized, with nothing ever actually running as it —
		// "لاگین شد ولی الان جواب نمیده" (it logged in, but now it's not
		// responding), exactly as reported. Ask orchestrator (the one
		// service with the Docker socket) to bring the real, long-lived
		// userbot-pool agent up for this same slot — best-effort: a
		// failure here is worth a log line for an operator, never a
		// reason to treat a genuinely successful login as failed.
		if _, err := userbotagent.Call(ctx, s.js, "orchestrator", "launch_userbot_pool",
			map[string]string{"slot": cfg.AccountSlot}, 30*time.Second); err != nil {
			s.log.Warn("userbot-login: launching the live userbot-pool agent failed — session is saved, but nothing is running it yet",
				logger.String("slot", cfg.AccountSlot), logger.Error(err))
		} else {
			s.log.Info("userbot-login: live userbot-pool agent launched for this slot", logger.String("slot", cfg.AccountSlot))
		}

		<-ctx.Done()
		return nil
	})
}

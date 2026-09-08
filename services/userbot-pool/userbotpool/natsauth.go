package userbotpool

import (
	"context"
	"fmt"
	"time"

	"github.com/go-faster/errors"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/userbotlogin"
)

// NatsAuthenticator implements auth.UserAuthenticator (2026-08-30, explicit
// user request: the interactive login must never need a terminal — the
// service should ask for phone/code/password by DMing the fleet's super
// admins itself, over the exact same action-queue path any other bot
// reply uses (models.ActionRequest + inf.Pub, no command-handler
// involvement for the OUTBOUND question), then block on
// shared/userbotlogin's KV relay for the answer, which arrives once an
// admin runs command-handler's own /userbotlogin <slot> <value>.
//
// This account must already exist — SignUp/AcceptTermsOfService refuse,
// same as gotd/td's own internal "noSignUp" convenience embed (unexported,
// so replicated here rather than imported).
type NatsAuthenticator struct {
	js       jetstream.JetStream
	pub      *publisher.Publisher
	slot     string
	adminIDs []int64
	botID    int64
	timeout  time.Duration
}

func NewNatsAuthenticator(js jetstream.JetStream, pub *publisher.Publisher, slot string, adminIDs []int64, botID int64) *NatsAuthenticator {
	return &NatsAuthenticator{js: js, pub: pub, slot: slot, adminIDs: adminIDs, botID: botID, timeout: 10 * time.Minute}
}

// ask DMs every configured super admin with question, then blocks for
// whichever one replies first via /userbotlogin. BotID is pinned
// explicitly (Config.NotifyBotID) — see that field's own doc comment for
// why an unset BotID here silently never sends anything at all.
func (a *NatsAuthenticator) ask(ctx context.Context, question string) (string, error) {
	for _, adminID := range a.adminIDs {
		req := models.ActionRequest{GroupID: adminID, Action: models.ActionSendMessage, Reason: question, BotID: a.botID}
		// Best-effort, matching every other unsolicited-notification publish
		// in this project (see cmdhandler.publishBestEffort's own doc
		// comment) — a delivery failure to one admin must never block
		// asking the others or abort the login attempt outright.
		_ = a.pub.Publish(ctx, req.ActionSubject(), req)
	}
	return userbotlogin.WaitForReply(ctx, a.js, a.slot, a.timeout)
}

// Message templates use [square-bracket] placeholders, never <angle
// brackets> — found live on the first real login attempt: this project's
// send pipeline defaults to parse_mode=HTML, so a literal "<شماره>" gets
// parsed as an (invalid, unsupported) HTML start tag and Telegram rejects
// the whole message with a 400, silently dropping the DM the admin was
// waiting on.
func (a *NatsAuthenticator) Phone(ctx context.Context) (string, error) {
	return a.ask(ctx, a.phoneQuestion())
}

func (a *NatsAuthenticator) phoneQuestion() string {
	return fmt.Sprintf(
		"🔐 دستیار آنلاین «%s» نیاز به ورود اولیه داره.\nشماره تلفن (با کد کشور، مثلاً +98912...) رو با این دستور بفرست:\n/userbotlogin %s [شماره]",
		a.slot, a.slot,
	)
}

func (a *NatsAuthenticator) Code(ctx context.Context, sentCode *tg.AuthSentCode) (string, error) {
	return a.ask(ctx, a.codeQuestion())
}

// codeQuestion is a plain method, not a closure over sentCode — every
// retry (see authflow.go's signInWithRetries) re-asks with the exact same
// wording regardless of which AuthSentCode triggered the first ask; the
// hash/phone identifying which code is expected is authflow.go's state,
// not something this question text needs to repeat.
func (a *NatsAuthenticator) codeQuestion() string {
	return fmt.Sprintf(
		"کدی که تلگرام برای دستیار «%s» فرستاد رو بفرست:\n/userbotlogin %s [کد]",
		a.slot, a.slot,
	)
}

func (a *NatsAuthenticator) Password(ctx context.Context) (string, error) {
	return a.ask(ctx, a.passwordQuestion())
}

func (a *NatsAuthenticator) passwordQuestion() string {
	return fmt.Sprintf(
		"دستیار «%s» رمز دومرحله‌ای (2FA) داره. رمز رو بفرست:\n/userbotlogin %s [رمز]",
		a.slot, a.slot,
	)
}

// askAgain sends prefix (a short "that was wrong" notice) immediately
// followed by question as one message, then waits for the reply exactly
// like ask() — used by authflow.go's retry loops so a wrong code/password
// gets a clearly different message than the original ask, not a silent
// repeat that looks like nothing happened.
func (a *NatsAuthenticator) askAgain(ctx context.Context, prefix, question string) (string, error) {
	return a.ask(ctx, "❌ "+prefix+"\n\n"+question)
}

// notifyError sends a one-off, best-effort informational DM with no wait —
// used by authflow.go when a retry needs to explain itself (e.g. a code
// expiring and a fresh one being requested) without that explanation being
// the thing WaitForReply is blocking on.
func (a *NatsAuthenticator) notifyError(ctx context.Context, text string) {
	for _, adminID := range a.adminIDs {
		req := models.ActionRequest{GroupID: adminID, Action: models.ActionSendMessage, Reason: "⚠️ " + text, BotID: a.botID}
		_ = a.pub.Publish(ctx, req.ActionSubject(), req)
	}
}

func (a *NatsAuthenticator) AcceptTermsOfService(ctx context.Context, tos tg.HelpTermsOfService) error {
	return &auth.SignUpRequired{TermsOfService: tos}
}

func (a *NatsAuthenticator) SignUp(ctx context.Context) (auth.UserInfo, error) {
	return auth.UserInfo{}, errors.New("userbotpool: sign-up is not supported — this phone number must already have a real Telegram account")
}

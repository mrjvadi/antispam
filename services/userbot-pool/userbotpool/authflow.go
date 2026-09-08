package userbotpool

import (
	"context"

	"github.com/go-faster/errors"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// maxCodeAttempts/maxPasswordAttempts/maxCodeResends cap RunAuthFlow's retry
// loops so a persistently wrong admin (or a compromised/confused DM
// exchange) can't hold a login open forever; five wrong entries in a row is
// already generous for a value a human just received/knows.
const (
	maxCodeAttempts     = 5
	maxPasswordAttempts = 5
	maxCodeResends      = 3
)

// RunAuthFlow replaces the library's own auth.NewFlow(...).Run(...) with a
// version that retries just the failed STEP instead of the whole flow.
//
// Found live (2026-08-30): gotd/td's Flow.Run calls each UserAuthenticator
// method exactly once — Code() is asked once, SignIn() is tried once, and
// on PHONE_CODE_INVALID (a human simply mistyping the code) Run returns the
// error immediately. That error propagates out of Service.Start, which
// tgClient.Run treats as fatal, so the ENTIRE process exits and Docker
// restarts it — throwing away the phone number, the sent code, all of it,
// forcing the admin to start over from scratch on a single typo. This
// reimplements the same phone → code → (optional) password sequence using
// auth.Client's lower-level SendCode/SignIn/Password calls directly, so a
// wrong code or password re-asks only that one step.
//
// Exported and a free function, not a *Service method — reused as-is by
// services/userbot-login's LoginService, the dedicated "just log this
// account in and save the session" service (2026-08-30 explicit user
// request, its own module so it has no dependency on this service's
// group-join/agent-loop code), so the retry logic isn't duplicated between
// the two.
func RunAuthFlow(ctx context.Context, authClient *auth.Client, a *NatsAuthenticator, log *logger.Logger) error {
	phone, err := a.Phone(ctx)
	if err != nil {
		return errors.Wrap(err, "get phone")
	}

	sentCode, hash, err := sendCodeWithFloodWait(ctx, authClient, phone)
	if err != nil {
		return errors.Wrap(err, "send code")
	}
	if sentCode == nil {
		// *tg.AuthSentCodeSuccess or similar — already authorized, or a
		// signup path this account (an existing, pre-registered number)
		// should never hit. Nothing more to do either way.
		return nil
	}

	for resend := 0; ; resend++ {
		signedIn, needPassword, err := signInWithRetries(ctx, authClient, a, phone, hash, sentCode, log)
		if err == nil {
			if needPassword {
				return passwordWithRetries(ctx, authClient, a, log)
			}
			_ = signedIn
			return nil
		}
		if !tgerr.Is(err, "PHONE_CODE_EXPIRED") || resend >= maxCodeResends {
			return err
		}
		log.Info("userbot-pool: code expired, requesting a new one", logger.Int("resend", resend+1))
		a.notifyError(ctx, "کد قبلی منقضی شد. یه کد جدید فرستاده شد؛ دوباره بفرست:\n/userbotlogin "+a.slot+" [کد]")
		sentCode, hash, err = sendCodeWithFloodWait(ctx, authClient, phone)
		if err != nil {
			return errors.Wrap(err, "resend code")
		}
		if sentCode == nil {
			return nil
		}
	}
}

// sendCodeWithFloodWait calls SendCode, sleeping and retrying on FLOOD_WAIT
// (gotd/td's own tgerr.FloodWait — same helper client.go's withFloodWait
// uses) instead of failing outright. Returns (nil, "", nil) when Telegram
// reports the account is already authorized or a variant RunAuthFlow's
// caller doesn't need to act on.
func sendCodeWithFloodWait(ctx context.Context, authClient *auth.Client, phone string) (*tg.AuthSentCode, string, error) {
	for {
		sentCode, err := authClient.SendCode(ctx, phone, auth.SendCodeOptions{})
		if err != nil {
			isFlood, waitErr := tgerr.FloodWait(ctx, err)
			if isFlood {
				continue
			}
			return nil, "", waitErr
		}
		switch s := sentCode.(type) {
		case *tg.AuthSentCode:
			return s, s.PhoneCodeHash, nil
		default:
			// *tg.AuthSentCodeSuccess (already authorized) or anything else
			// — no code to ask for.
			return nil, "", nil
		}
	}
}

// signInWithRetries asks for the code up to maxCodeAttempts times, re-asking
// (with an explicit "that was wrong" notice) on PHONE_CODE_INVALID/
// PHONE_CODE_EMPTY instead of aborting. Returns needPassword=true if
// Telegram wants 2FA next — the caller still owns asking for it.
func signInWithRetries(ctx context.Context, authClient *auth.Client, a *NatsAuthenticator, phone, hash string, sentCode *tg.AuthSentCode, log *logger.Logger) (signedIn, needPassword bool, err error) {
	for attempt := 0; attempt < maxCodeAttempts; attempt++ {
		var code string
		if attempt == 0 {
			code, err = a.Code(ctx, sentCode)
		} else {
			code, err = a.askAgain(ctx, "کد اشتباه بود، دوباره بفرست", a.codeQuestion())
		}
		if err != nil {
			return false, false, errors.Wrap(err, "get code")
		}

		_, signInErr := authClient.SignIn(ctx, phone, code, hash)
		switch {
		case signInErr == nil:
			return true, false, nil
		case errors.Is(signInErr, auth.ErrPasswordAuthNeeded):
			return false, true, nil
		case tgerr.Is(signInErr, "PHONE_CODE_INVALID", "PHONE_CODE_EMPTY"):
			log.Info("userbot-pool: wrong code, re-asking", logger.Int("attempt", attempt+1))
			continue
		case tgerr.Is(signInErr, "PHONE_CODE_EXPIRED"):
			return false, false, signInErr // bubble up so RunAuthFlow resends a fresh code
		default:
			if isFlood, waitErr := tgerr.FloodWait(ctx, signInErr); isFlood {
				attempt-- // a flood wait is Telegram throttling us, not a wrong answer — doesn't burn an attempt
				continue
			} else if waitErr != signInErr {
				return false, false, waitErr // ctx cancelled during the wait
			}
			return false, false, errors.Wrap(signInErr, "sign in")
		}
	}
	return false, false, errors.Errorf("gave up after %d wrong code attempts", maxCodeAttempts)
}

// passwordWithRetries mirrors signInWithRetries for the 2FA step.
func passwordWithRetries(ctx context.Context, authClient *auth.Client, a *NatsAuthenticator, log *logger.Logger) error {
	for attempt := 0; attempt < maxPasswordAttempts; attempt++ {
		var password string
		var err error
		if attempt == 0 {
			password, err = a.Password(ctx)
		} else {
			password, err = a.askAgain(ctx, "رمز اشتباه بود، دوباره بفرست", a.passwordQuestion())
		}
		if err != nil {
			return errors.Wrap(err, "get password")
		}

		_, pwErr := authClient.Password(ctx, password)
		switch {
		case pwErr == nil:
			return nil
		case errors.Is(pwErr, auth.ErrPasswordInvalid), tgerr.Is(pwErr, "PASSWORD_HASH_INVALID"):
			log.Info("userbot-pool: wrong 2FA password, re-asking", logger.Int("attempt", attempt+1))
			continue
		default:
			if isFlood, waitErr := tgerr.FloodWait(ctx, pwErr); isFlood {
				attempt--
				continue
			} else if waitErr != pwErr {
				return waitErr
			}
			return errors.Wrap(pwErr, "sign in with password")
		}
	}
	return errors.Errorf("gave up after %d wrong password attempts", maxPasswordAttempts)
}

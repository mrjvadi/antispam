package eventsmanager

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

// joinGateCallbackDedupTTL mirrors panel.go's panelCallbackDedupTTL
// reasoning — Telegram never reuses a callback_query_id, so a plain claim
// only needs to outlive a redelivery window.
const joinGateCallbackDedupTTL = 10 * time.Minute

// captchaChoiceCount is how many buttons a digits/math/multi_choice
// challenge presents — one correct, the rest distractors.
const captchaChoiceCount = 4

// captchaChoiceTTL bounds how long an issued option token stays valid in
// Redis — generous enough to cover any reasonable CaptchaKickSecs, since a
// token that expires before the kick timer would let a correct-but-late
// tap fail with a confusing "expired" error instead of the real timeout.
const captchaChoiceTTL = 24 * time.Hour

type joinGateButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data"`
}

type joinGateKeyboard struct {
	InlineKeyboard [][]joinGateButton `json:"inline_keyboard"`
}

// joinGateMarkup builds a single-button inline keyboard whose
// callback_data encodes both which gate it answers and which user it's
// for — dispatcher's jg: prefix parsing depends on this exact shape.
func joinGateMarkup(gate string, userID int64, label string) string {
	rows := [][]joinGateButton{{{Text: label, CallbackData: fmt.Sprintf("jg:%s:%d", gate, userID)}}}
	b, _ := json.Marshal(joinGateKeyboard{InlineKeyboard: rows})
	return string(b)
}

// choiceOption is one button in a digits/math/multi_choice challenge.
type choiceOption struct {
	Label   string
	Correct bool
}

// choiceMarkup lays every option out one per row and issues each an opaque
// per-option token stored server-side (shared/redisstore SetCaptchaChoice)
// instead of putting the option's own value in callback_data — plan 008
// §9.1: "answer یا secret challenge نباید در callback data قابل جعل قرار
// گیرد". Options are not shuffled by the caller; buildChallenge already
// randomizes correct-option position.
func (m *Manager) choiceMarkup(ctx context.Context, groupID, userID int64, options []choiceOption) string {
	rows := make([][]joinGateButton, 0, len(options))
	for _, opt := range options {
		token := randomToken()
		if m.redis != nil {
			if err := m.redis.SetCaptchaChoice(ctx, groupID, userID, token, opt.Correct, captchaChoiceTTL); err != nil {
				// Warn, not silent (2026-08-10 audit fix): if this fails,
				// pressing this specific button later looks like a wrong/
				// expired answer — self-limiting (the user can retry or the
				// captcha eventually times out), but previously invisible.
				m.log.Warn("captcha: SetCaptchaChoice failed", logger.Error(err), logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
			}
		}
		rows = append(rows, []joinGateButton{{
			Text:         opt.Label,
			CallbackData: fmt.Sprintf("jg:%s:%d:%s", models.JoinGateCaptcha, userID, token),
		}})
	}
	b, _ := json.Marshal(joinGateKeyboard{InlineKeyboard: rows})
	return string(b)
}

func randomToken() string {
	var raw [6]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

// randInt returns a uniform random int in [min, max] inclusive, using
// crypto/rand so challenge answers aren't predictable from a seeded PRNG.
// Falls back to min on the (practically impossible) rand.Int error.
func randInt(min, max int) int {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max-min+1)))
	if err != nil {
		return min
	}
	return min + int(n.Int64())
}

// buildChallenge generates the prompt-locale-key args and shuffled options
// for captchaType. "digits" and "math" both present captchaChoiceCount
// numeric buttons (one correct, three distinct distractors); "multi_choice"
// presents a small fixed emoji set with one designated correct option — a
// deliberately simple, asset-free version of Rose §4.3's multi-choice mode.
// Returns nil options for "button" (or any unrecognized type) since the
// caller's existing single-button flow already covers that.
func buildChallenge(captchaType string) (promptKey string, promptArgs []any, options []choiceOption) {
	switch captchaType {
	case "digits":
		correct := randInt(10, 99)
		return "em.captcha_prompt_digits", []any{correct}, numericOptions(correct)
	case "math":
		a, b := randInt(1, 9), randInt(1, 9)
		return "em.captcha_prompt_math", []any{a, b}, numericOptions(a + b)
	case "multi_choice":
		return "em.captcha_prompt_choice", nil, emojiOptions()
	default:
		return "", nil, nil
	}
}

// numericOptions builds captchaChoiceCount options for correct, with
// distinct 2-digit distractors, shuffled so the correct answer isn't
// always in the same position.
func numericOptions(correct int) []choiceOption {
	seen := map[int]bool{correct: true}
	values := []int{correct}
	for len(values) < captchaChoiceCount {
		d := randInt(2, 199)
		if !seen[d] {
			seen[d] = true
			values = append(values, d)
		}
	}
	shuffleInts(values)
	options := make([]choiceOption, len(values))
	for i, v := range values {
		options[i] = choiceOption{Label: fmt.Sprintf("%d", v), Correct: v == correct}
	}
	return options
}

// captchaEmojiPool is a small fixed set — no external asset or generated
// image needed (plan 008 §9.1's "image" mode is deferred; this is the
// button-based "multi_choice" mode instead). The correct option is always
// ✅, since the prompt text ("tap the ✅ option") needs a fixed target to
// describe without per-challenge formatting.
var captchaEmojiPool = []string{"🍎", "🚗", "⭐", "🐱", "🎵", "🌙"}

func emojiOptions() []choiceOption {
	distractors := make([]string, len(captchaEmojiPool))
	copy(distractors, captchaEmojiPool)
	shuffleStrings(distractors)
	options := []choiceOption{{Label: "✅", Correct: true}}
	for i := range min(captchaChoiceCount-1, len(distractors)) {
		options = append(options, choiceOption{Label: distractors[i], Correct: false})
	}
	shuffleOptions(options)
	return options
}

func shuffleInts(s []int) {
	for i := len(s) - 1; i > 0; i-- {
		j := randInt(0, i)
		s[i], s[j] = s[j], s[i]
	}
}

func shuffleStrings(s []string) {
	for i := len(s) - 1; i > 0; i-- {
		j := randInt(0, i)
		s[i], s[j] = s[j], s[i]
	}
}

func shuffleOptions(s []choiceOption) {
	for i := len(s) - 1; i > 0; i-- {
		j := randInt(0, i)
		s[i], s[j] = s[j], s[i]
	}
}

// startCaptcha mutes a newly joined member and sends a verification
// challenge — "button" (Rose §4.3's simplest mode, a one-tap confirm) or
// a multi-option digits/math/multi_choice challenge (plan 008 §9.1) —
// scheduling an auto-kick via shared/scheduler if it goes unanswered. The
// wrong-pick attempt budget for multi-option modes is enforced separately
// by verifyCaptcha (via handleJoinGateMsg's own settings re-read), not
// here — this function only ever issues the challenge.
func (m *Manager) startCaptcha(ctx context.Context, groupID, userID int64, lang locale.Lang, kickSecs int, captchaType string) {
	// Register pending + mute provenance before emitting the mute, so a
	// verify can never race ahead of the record proving this gate muted
	// (satisfyGate requires that provenance to unlock).
	m.registerGateMute(ctx, groupID, userID, models.JoinGateCaptcha)
	mute := models.ActionRequest{GroupID: groupID, UserID: userID, Action: models.ActionMute, Reason: locale.T(lang, "em.captcha_muted"), RuleName: models.JoinGateCaptcha, Producer: "events-manager/join-gate"}
	m.emit(ctx, mute.ActionSubject(), mute)

	promptKey, promptArgs, options := buildChallenge(captchaType)
	var promptText, replyMarkup string
	if len(options) > 0 {
		promptText = locale.T(lang, promptKey, promptArgs...)
		replyMarkup = m.choiceMarkup(ctx, groupID, userID, options)
	} else {
		promptText = locale.T(lang, "em.captcha_prompt")
		replyMarkup = joinGateMarkup(models.JoinGateCaptcha, userID, locale.TPlain(lang, "em.captcha_button"))
	}

	prompt := models.ActionRequest{
		GroupID:     groupID,
		UserID:      userID,
		Action:      models.ActionSendMessage,
		Reason:      promptText,
		ReplyMarkup: replyMarkup,
	}
	m.emit(ctx, prompt.ActionSubject(), prompt)

	if m.redis != nil {
		// +30s buffer past the scheduled kick, so the pending flag can't
		// expire and silently disable the "already verified" guard before
		// the kick task actually fires.
		//
		// Both errors are logged, not discarded (2026-08-10 audit fix): a
		// failed AddPendingGate here is a real security-relevant gap — the
		// combined-gate coordination this join-gate subsystem relies on
		// (unmute only once every active gate's entry is removed) would
		// never register this gate as pending in the first place, so a
		// later RemovePendingGate could see "no gates remaining" and
		// unmute the user even while forced-join/forced-add are still
		// supposed to be blocking them.
		if err := m.redis.SetCaptchaPending(ctx, groupID, userID, time.Duration(kickSecs+30)*time.Second); err != nil {
			m.log.Warn("captcha: SetCaptchaPending failed", logger.Error(err), logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
		}
	}
	if m.scheduler != nil {
		task := models.CaptchaTimeoutTask{GroupID: groupID, UserID: userID}
		if err := m.scheduler.Schedule(ctx, models.TaskTypeCaptchaTimeout, task, time.Now().Add(time.Duration(kickSecs)*time.Second)); err != nil {
			m.log.Warn("captcha: schedule timeout failed", logger.Error(err))
		}
	}
}

// verifyCaptcha handles a captcha verify-button press. For plain "button"
// mode (event.Choice == "") a tap is always correct, matching the original
// one-tap-confirm behavior. For a digits/math/multi_choice option press,
// the token's correctness is looked up server-side; a wrong pick counts
// against maxAttempts and, once exceeded, kicks immediately instead of
// waiting out the timeout. Either way, only the user the prompt was
// actually for can answer it — anyone in the group can physically press an
// inline button.
func (m *Manager) verifyCaptcha(ctx context.Context, event models.JoinGateCallbackEvent, lang locale.Lang, maxAttempts int) string {
	if event.UserID != event.TargetUserID {
		return locale.T(lang, "em.joingate_not_yours")
	}

	if event.Choice != "" && m.redis != nil {
		correct, found, err := m.redis.GetCaptchaChoice(ctx, event.ChatID, event.UserID, event.Choice)
		if err != nil || !found {
			return locale.T(lang, "em.joingate_error")
		}
		if !correct {
			attempts, err := m.redis.IncrCaptchaAttempts(ctx, event.ChatID, event.UserID, captchaChoiceTTL)
			if err == nil && maxAttempts > 0 && attempts >= int64(maxAttempts) {
				m.kickFailedCaptcha(ctx, event.ChatID, event.UserID)
				m.emitBehaviorSignal(ctx, event.UserID, event.ChatID, models.SignalCaptchaFailed)
				return locale.T(lang, "em.captcha_failed")
			}
			return locale.T(lang, "em.captcha_wrong")
		}
	}

	// Provenance first: a stale captcha button must not unlock a punitive
	// admin mute or mint a global verification (A-07). satisfyGate emits
	// the unlock only when this gate muted the user and no other gate
	// remains pending.
	if !m.satisfyGate(ctx, event.ChatID, event.UserID, models.JoinGateCaptcha, "captcha verified") {
		return locale.T(lang, "em.joingate_error")
	}
	if m.redis != nil {
		if err := m.redis.ClearCaptchaPending(ctx, event.ChatID, event.UserID); err != nil {
			m.log.Warn("captcha: ClearCaptchaPending failed", logger.Error(err), logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		}
	}
	if m.pg != nil {
		// Recording a global verification is unconditional — whether any
		// *other* group actually trusts it is each group's own
		// Settings.SkipVerifiedUsers opt-in (plan 008 §9.2), checked at
		// join time, not here.
		if err := m.pg.MarkVerified(ctx, event.UserID, "captcha", event.ChatID, nil); err != nil {
			m.log.Warn("captcha: mark verified failed", logger.Error(err))
		} else if m.redis != nil {
			if err := m.redis.ClearVerifiedCache(ctx, event.UserID); err != nil {
				m.log.Warn("captcha: clear verified cache failed", logger.Error(err), logger.Int64("user_id", event.UserID))
			}
		}
	}

	del := models.ActionRequest{GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: models.ActionDelete, Reason: "captcha verified", RuleName: models.JoinGateCaptcha, Producer: "events-manager/join-gate-cleanup", AuthorID: event.BotID}
	m.emit(ctx, del.ActionSubject(), del)
	m.emitBehaviorSignal(ctx, event.UserID, event.ChatID, models.SignalCaptchaPassed)

	return locale.T(lang, "em.captcha_verified")
}

// kickFailedCaptcha removes a member who exhausted their multi-option
// attempt budget — same ban-then-immediate-unban "kick" pattern used
// everywhere else in this codebase, and clears every bit of pending state
// so a stale scheduled timeout task becomes a harmless no-op afterward.
func (m *Manager) kickFailedCaptcha(ctx context.Context, groupID, userID int64) {
	if m.redis != nil {
		if err := m.redis.ClearCaptchaPending(ctx, groupID, userID); err != nil {
			m.log.Warn("captcha: ClearCaptchaPending failed", logger.Error(err), logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
		}
		if _, err := m.redis.RemovePendingGate(ctx, groupID, userID, models.JoinGateCaptcha); err != nil {
			m.log.Warn("captcha: RemovePendingGate failed", logger.Error(err), logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
		}
	}
	// The user may have become VIP/exempt/admin since the gate started, or
	// the group may have entered dry-run: re-check the producer gate at
	// kick time. Unknown settings suppress the kick too.
	req := models.ActionRequest{GroupID: groupID, UserID: userID, Action: models.ActionKick, Reason: "captcha attempts exceeded", RuleName: models.JoinGateCaptcha, Producer: "events-manager/join-gate"}
	snap, settingsErr := m.settings.Get(ctx, groupID)
	if m.punitiveAllowed(ctx, snap, settingsErr, userID, req) {
		m.emit(ctx, req.ActionSubject(), req)
	}
	_ = m.consumeGateMute(ctx, groupID, userID, models.JoinGateCaptcha)
}

// handleJoinGateMsg unmarshals one join-gate callback (captcha or
// forced-join verify button) off the dedicated events-manager-joingate
// consumer and dispatches it by Gate.
func (m *Manager) handleJoinGateMsg(ctx context.Context, msg jetstream.Msg) {
	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "handleJoinGateMsg")
	defer span.End()

	var event models.JoinGateCallbackEvent
	if err := json.Unmarshal(msg.Data(), &event); err != nil {
		_ = msg.Term()
		return
	}

	if event.CallbackQueryID != "" && m.redis != nil {
		claimed, err := m.redis.TryClaimActionIdempotency(ctx, "joingate_callback:"+event.CallbackQueryID, joinGateCallbackDedupTTL)
		if err == nil && !claimed {
			_ = msg.Ack()
			return
		}
	}

	lang := locale.DefaultLang
	maxAttempts := m.captchaMaxAttempts
	if snap, err := m.settings.Get(ctx, event.ChatID); err == nil {
		lang = locale.Lang(snap.Settings.Language)
		if snap.Settings.CaptchaMaxAttempts != nil {
			maxAttempts = *snap.Settings.CaptchaMaxAttempts
		}
	}

	var toast string
	switch event.Gate {
	case models.JoinGateCaptcha:
		toast = m.verifyCaptcha(ctx, event, lang, maxAttempts)
	case models.JoinGateForcedJoin:
		toast = m.verifyForcedJoin(ctx, event, lang)
	case models.JoinGateJoinRequest:
		toast = m.verifyJoinRequestCaptcha(ctx, event, lang)
	}

	if event.CallbackQueryID != "" {
		answer := models.ActionRequest{
			GroupID:         event.ChatID,
			Action:          models.ActionAnswerCallback,
			CallbackQueryID: event.CallbackQueryID,
			Reason:          toast,
			BotID:           event.BotID,
		}
		m.emit(ctx, answer.ActionSubject(), answer)
	}

	_ = msg.Ack()
}

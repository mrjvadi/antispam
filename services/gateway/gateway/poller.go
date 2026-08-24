package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/natsclient"
	"github.com/mrjvadi/antispamV2/shared/redact"
	"github.com/mrjvadi/antispamV2/shared/telegramapi"
)

// pollerMaxResponseBytes bounds one getUpdates HTTP response body. Telegram
// batches up to pollerMaxUpdatesPerBatch updates per response, so this is
// sized generously above a single update's own cap, not equal to it.
const pollerMaxResponseBytes = 8 << 20

// pollerMaxUpdatesPerBatch bounds how many updates a single getUpdates
// response may contain — Telegram's own documented default/max for the
// "limit" parameter (unset here, so Telegram's default of 100 applies), so
// this is a safety net against a misconfigured/malicious TELEGRAM_API_BASE
// self-hosted Bot API server returning an unbounded batch, not something
// expected to ever trigger against real Telegram.
const pollerMaxUpdatesPerBatch = 100

// telegramAPIBase returns the Telegram Bot API base URL, overridable via
// TELEGRAM_API_BASE for self-hosted Bot API servers.
func telegramAPIBase() string {
	return telegramapi.DefaultAPIBase()
}

// Poller long-polls Telegram's getUpdates for one bot and publishes each raw
// update to that bot's NATS subject. Used for bots configured in "polling"
// mode (BOT_MODE_<LABEL>=polling, the default — used for local/dev today;
// production bots flip to "webhook" via env with no code change).
type Poller struct {
	label           string
	botID           int64
	token           string
	pub             RawPublisher
	ingress         IngressRegistry
	ingressLeaseTTL time.Duration
	ingressCache    *ownershipCache
	pollTimeout     time.Duration
	onBatch         func() // best-effort hook — manager uses it to touch last_seen_at
	log             *logger.Logger
	httpClient      *http.Client
}

func newPoller(label string, botID int64, token string, pub RawPublisher, ingress IngressRegistry, ingressLeaseTTL, pollTimeout time.Duration, onBatch func(), log *logger.Logger) *Poller {
	return &Poller{
		label:           label,
		botID:           botID,
		token:           token,
		pub:             pub,
		ingress:         ingress,
		ingressLeaseTTL: ingressLeaseTTL,
		ingressCache:    newOwnershipCache(sharedcfg.Duration("GATEWAY_INGRESS_CACHE_TTL", 2*time.Second)),
		pollTimeout:     pollTimeout,
		onBatch:         onBatch,
		log:             log,
		httpClient:      &http.Client{Timeout: pollTimeout + 10*time.Second},
	}
}

// Run polls until ctx is cancelled. Transient errors back off exponentially
// (capped at 30s) rather than hot-looping against the Telegram API.
func (p *Poller) Run(ctx context.Context) {
	subject := fmt.Sprintf(models.SubjectRawFmt, p.label)
	var offset int64
	backoff := time.Second

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		updates, err := p.getUpdates(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			p.log.Warn("getUpdates failed", logger.String("bot", p.label), logger.Error(err))
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second

		if len(updates) > 0 && p.onBatch != nil {
			p.onBatch()
		}

		for _, raw := range updates {
			var env struct {
				UpdateID int64 `json:"update_id"`
			}
			if err := json.Unmarshal(raw, &env); err != nil {
				continue
			}

			// Same ceiling the webhook path enforces (natsclient.MaxRawUpdatePayloadBytes,
			// plan 012 §12 Phase B item 3) — a single update this large would
			// fail to publish to NATS anyway, so reject it here with a clear
			// reason instead of a confusing downstream publish error.
			if len(raw) > natsclient.MaxRawUpdatePayloadBytes {
				p.log.Warn("update exceeds max payload size — dropping",
					logger.String("bot", p.label), logger.Int64("update_id", env.UpdateID), logger.Int("bytes", len(raw)))
				if env.UpdateID >= offset {
					offset = env.UpdateID + 1
				}
				continue
			}

			// No preflightUpdate pass to reuse on this path (polling pulls
			// from Telegram's own trusted API, not an untrusted public
			// endpoint, so it never ran preflightUpdate in the first
			// place) — probe directly, same as before this refactor.
			groupID, bypass, probeOK := probeUpdate(raw)
			if allowIngress(ctx, p.ingress, p.botID, p.ingressLeaseTTL, groupID, bypass, probeOK, p.log, p.ingressCache) {
				if err := p.pub.PublishRaw(ctx, subject, raw); err != nil {
					p.log.Error("publish failed — will retry this update on the next poll",
						logger.String("bot", p.label), logger.Int64("update_id", env.UpdateID), logger.Error(err))
					break
				}
			}
			// A dropped (non-ingress) update still advances the offset —
			// we deliberately decided not to process it, no reason to ask
			// Telegram for it again. Only a failed publish keeps offset back.
			if env.UpdateID >= offset {
				offset = env.UpdateID + 1
			}
		}
	}
}

// defaultAllowedUpdates must list every update type
// dispatcher.rawTelegramUpdate actually parses. Telegram's default set
// (used when this parameter is omitted) already excludes chat_member —
// the update type that carries invite-link data (prog.md §34) — so
// leaving this unset would silently make invite tracking permanently
// inert, not just incomplete.
const defaultAllowedUpdates = `["message","edited_message","callback_query","my_chat_member","chat_member"]`

// allowedUpdates returns the JSON array (as Telegram's getUpdates expects
// it, verbatim) of update types this poller requests — defaultAllowedUpdates
// unless GATEWAY_ALLOWED_UPDATES overrides it (plan 028). An unset env var
// reproduces today's exact behavior byte-for-byte.
//
// This is deliberately a capability, not a default flip: dispatcher
// already fully parses/routes chat_join_request and channel_post
// (services/dispatcher/dispatcher/dispatcher.go), and
// events-manager/eventsmanager/joinrequest.go's handleJoinRequestMsg is a
// complete, already-tested consumer for chat_join_request — but adding it
// to every bot's allowed_updates is a real behavior change (the bot starts
// deciding join requests a human admin currently reviews manually in
// Telegram's own UI, not a silent bug fix), so it is not part of the
// default here. An operator opts a specific bot into it deliberately by
// setting this env var, with full knowledge of what it does (see plan 028
// for the exact behavior) — matching Plan 017's own "هر نوع update جدید
// پشت پرچم config خودش" (each new update type behind its own config flag)
// instruction. channel_post has no consumer anywhere yet (confirmed via
// grep), so it isn't called out as available to opt into either — Plan
// 019's own channel-management item is where a real consumer would come
// from. This function only covers the poller path
// ("polling"-mode bots); a webhook-mode bot's own allowed_updates is set
// via its setWebhook registration, which happens outside this codebase
// (no setWebhook call exists anywhere in this repo) — updating that
// remains a separate, external deployment action.
func allowedUpdates() (string, error) {
	raw := sharedcfg.Env("GATEWAY_ALLOWED_UPDATES", defaultAllowedUpdates)
	var check []string
	if err := json.Unmarshal([]byte(raw), &check); err != nil {
		return "", fmt.Errorf("GATEWAY_ALLOWED_UPDATES is not a valid JSON array of strings: %w", err)
	}
	return raw, nil
}

func (p *Poller) getUpdates(ctx context.Context, offset int64) ([]json.RawMessage, error) {
	allowed, err := allowedUpdates()
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	q.Set("timeout", strconv.Itoa(int(p.pollTimeout.Seconds())))
	q.Set("allowed_updates", allowed)
	if offset > 0 {
		q.Set("offset", strconv.FormatInt(offset, 10))
	}

	reqURL := fmt.Sprintf("%s/bot%s/getUpdates?%s", telegramAPIBase(), p.token, q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, redact.Err(err, p.token)
	}
	defer resp.Body.Close()

	// Read one byte past the cap so a truncated response is a
	// distinguishable error rather than a silent short read that either
	// fails unmarshal with a confusing error or, in the worst case, happens
	// to decode a corrupted-but-valid-looking JSON prefix (plan 012 §12
	// Phase B item 5 — "poller response ... truncation را detect کند").
	body, err := io.ReadAll(io.LimitReader(resp.Body, pollerMaxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > pollerMaxResponseBytes {
		return nil, fmt.Errorf("getUpdates response exceeded %d bytes — truncated", pollerMaxResponseBytes)
	}

	var tgResp struct {
		OK          bool              `json:"ok"`
		Result      []json.RawMessage `json:"result"`
		Description string            `json:"description"`
	}
	if err := json.Unmarshal(body, &tgResp); err != nil {
		return nil, fmt.Errorf("unmarshal getUpdates response: %w", err)
	}
	if !tgResp.OK {
		return nil, fmt.Errorf("telegram getUpdates: %s", tgResp.Description)
	}

	// Bounded batch (plan 012 §12 Phase B item 5 — "response array/count را
	// bounded کند"): only ever expected to trigger against a misbehaving
	// TELEGRAM_API_BASE override, never real Telegram.
	if len(tgResp.Result) > pollerMaxUpdatesPerBatch {
		p.log.Warn("getUpdates returned more updates than expected — truncating batch",
			logger.String("bot", p.label), logger.Int("got", len(tgResp.Result)), logger.Int("cap", pollerMaxUpdatesPerBatch))
		tgResp.Result = tgResp.Result[:pollerMaxUpdatesPerBatch]
	}
	return tgResp.Result, nil
}

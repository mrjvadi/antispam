package gateway

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var droppedNonIngress = promauto.NewCounter(prometheus.CounterOpts{
	Name: "gateway_dropped_non_ingress_total",
	Help: "Raw updates dropped because this bot doesn't own the group's ingress lease",
})

// IngressRegistry is the subset of shared/botregistry.Store the gateway
// needs — an interface (mirroring RawPublisher) so tests can supply a fake
// instead of live Redis.
type IngressRegistry interface {
	AcquireOrRenewIngress(ctx context.Context, groupID, botID int64, leaseTTL time.Duration) (owned bool, err error)
}

type ownershipCacheEntry struct {
	ownedUntil time.Time
	ownerBot   int64
}

type ownershipCache struct {
	mu      sync.Mutex
	entries map[int64]ownershipCacheEntry
	ttl     time.Duration
}

func newOwnershipCache(ttl time.Duration) *ownershipCache {
	if ttl <= 0 {
		ttl = 2 * time.Second
	}
	return &ownershipCache{entries: make(map[int64]ownershipCacheEntry), ttl: ttl}
}

func (c *ownershipCache) get(groupID, botID int64, now time.Time) (bool, bool) {
	if c == nil {
		return false, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[groupID]
	if !ok || now.After(entry.ownedUntil) {
		return false, false
	}
	return entry.ownerBot == botID, true
}

func (c *ownershipCache) put(groupID, botID int64, owned bool, now time.Time) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	owner := int64(0)
	if owned {
		owner = botID
	}
	c.entries[groupID] = ownershipCacheEntry{ownedUntil: now.Add(c.ttl), ownerBot: owner}
}

// ingressProbe extracts just enough from a raw Telegram update to make an
// ingress-ownership decision — a much smaller parse than dispatcher's full
// rawTelegramUpdate, since all the gateway needs here is "which group" and
// "does this update type bypass ownership."
type ingressProbe struct {
	Message           *ingressChatRef      `json:"message"`
	EditedMessage     *ingressChatRef      `json:"edited_message"`
	MyChatMember      *ingressChatRef      `json:"my_chat_member"`
	ChatMember        *ingressChatRef      `json:"chat_member"`
	ChannelPost       *ingressChatRef      `json:"channel_post"`
	EditedChannelPost *ingressChatRef      `json:"edited_channel_post"`
	ChatJoinRequest   *ingressChatRef      `json:"chat_join_request"`
	CallbackQuery     *ingressCallbackWrap `json:"callback_query"`
}

type ingressChatRef struct {
	Chat struct {
		ID int64 `json:"id"`
	} `json:"chat"`
}

type ingressCallbackWrap struct {
	Message *ingressChatRef `json:"message"`
}

// probeUpdate returns the update's group ID and whether it must bypass
// ingress filtering. Bot membership-change updates (my_chat_member for the
// bot itself, chat_member for any user's promotion/demotion) always bypass —
// per prog.md §5, the Bot Registry and group_admins must stay accurate from
// any bot in the group, not only the current ingress owner. ok=false means
// the probe couldn't determine a group (private chat, unrecognized shape,
// malformed JSON) — callers must treat that as "let it through."
// ProbeUpdate exposes probeUpdate for tests.
func ProbeUpdate(body []byte) (groupID int64, bypass bool, ok bool) {
	return probeUpdate(body)
}

func probeUpdate(body []byte) (groupID int64, bypass bool, ok bool) {
	var u ingressProbe
	if err := json.Unmarshal(body, &u); err != nil {
		return 0, false, false
	}
	switch {
	case u.MyChatMember != nil:
		return u.MyChatMember.Chat.ID, true, true
	case u.ChatMember != nil:
		return u.ChatMember.Chat.ID, true, true
	case u.Message != nil:
		return u.Message.Chat.ID, false, true
	case u.EditedMessage != nil:
		return u.EditedMessage.Chat.ID, false, true
	case u.CallbackQuery != nil && u.CallbackQuery.Message != nil:
		return u.CallbackQuery.Message.Chat.ID, false, true
	case u.ChannelPost != nil:
		return u.ChannelPost.Chat.ID, false, true
	case u.EditedChannelPost != nil:
		return u.EditedChannelPost.Chat.ID, false, true
	case u.ChatJoinRequest != nil:
		return u.ChatJoinRequest.Chat.ID, true, true
	}
	return 0, false, false
}

// allowIngress decides whether this bot may publish a raw update onto the
// pipeline. A nil registry (single-bot/dev mode) or an unrecognized/private
// update always passes. A Redis failure during the ownership check is
// treated as "allow" — a cache hiccup must never silently blackhole a
// group's traffic; ingress ownership is a load-reduction optimization, not
// the pipeline's only correctness guarantee (Redis dedup still applies
// downstream regardless).
//
// groupID/bypass/probeOK are the caller's own probe result (probeUpdate's
// exact semantics — probeOK=false means "couldn't determine a group, let
// it through") rather than a raw body this function parses itself: the
// webhook path (gateway.go) already extracts these in the same token pass
// preflightUpdate runs, so allowIngress no longer pays for a second full
// parse of the same bytes (found 2026-08-17 via a load-test CPU profile).
// The polling path (poller.go) has no preflightUpdate pass to reuse — it
// calls probeUpdate directly before this.
func allowIngress(ctx context.Context, registry IngressRegistry, botID int64, leaseTTL time.Duration, groupID int64, bypass, probeOK bool, log *logger.Logger, caches ...*ownershipCache) bool {
	if registry == nil {
		return true
	}
	if !probeOK || bypass {
		return true
	}
	var cache *ownershipCache
	if len(caches) > 0 {
		cache = caches[0]
	}
	if owned, cached := cache.get(groupID, botID, time.Now()); cached {
		return owned
	}
	owned, err := registry.AcquireOrRenewIngress(ctx, groupID, botID, leaseTTL)
	if err != nil {
		log.Warn("gateway: ingress check failed — allowing through", logger.Int64("group_id", groupID), logger.Error(err))
		return true
	}
	cache.put(groupID, botID, owned, time.Now())
	if !owned {
		droppedNonIngress.Inc()
	}
	return owned
}

package msganalyzer

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// recentfeatures.go feeds the short per-(group, user) lookback buffer that
// makes §32.4 false-negative learning possible — see
// shared/redisstore/recentfeatures.go for the full rationale.
//
// message-analyzer is the right producer because it already computes every
// feature involved (normalized text, hash, extracted domains) on the way
// to running the Rule Engine, so this costs one extra Redis write and no
// extra parsing.

const (
	// recentFeaturesCap is how many of a user's messages are remembered
	// per group. Ten matches how an admin actually reasons — a ban is a
	// judgement about someone's recent conduct, not only the single
	// message being replied to.
	recentFeaturesCap = 10
	// recentFeaturesTTL bounds retention (prog.md §15.2: "Do not keep raw
	// content forever. Define retention."). Long enough that an admin
	// cleaning up in the morning still has context for last night's spam,
	// short enough that this stays a lookback window and not an archive.
	recentFeaturesTTL = 48 * time.Hour
)

// recentFeaturesPusher is the narrow slice of *redisstore.Store this file
// needs. Kept as its own optional interface rather than added to
// storeIface so the existing test mocks — which have no reason to model a
// learning buffer — keep satisfying storeIface unchanged.
type recentFeaturesPusher interface {
	PushRecentFeatures(ctx context.Context, groupID, userID int64, f redisstore.MessageFeatures, cap int, ttl time.Duration) error
}

// pushRecentFeatures records this message's derived signature. Strictly
// best-effort: a failure here must never affect moderation of the message
// itself, so errors are logged at debug and swallowed. A store that does
// not implement the pusher (any unit-test mock) is a silent no-op.
func (a *Analyzer) pushRecentFeatures(ctx context.Context, event models.TextEvent, domains []string) {
	pusher, ok := a.store.(recentFeaturesPusher)
	if !ok || event.UserID == 0 || event.ChatID == 0 {
		return
	}
	err := pusher.PushRecentFeatures(ctx, event.ChatID, event.UserID, redisstore.MessageFeatures{
		MessageID: event.MessageID,
		Domains:   domains,
		HasLink:   len(domains) > 0,
		Forwarded: event.IsForwarded,
		Date:      event.Date,
	}, recentFeaturesCap, recentFeaturesTTL)
	if err != nil {
		a.log.Debug("recent-features push failed", logger.Error(err),
			logger.Int64("group_id", event.ChatID))
	}
}

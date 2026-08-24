package redisstore

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// recentfeatures.go keeps a short, per-(group, user) ring buffer of what
// each recent message *looked like*, so that when an admin moderates by
// hand the system can answer "what was that decision actually about?".
//
// This closes the gap that made learning circular (2026-08-18, found by
// the user asking two questions the design had no answer to: "اگه تصمیم
// ادمین برای مثلا ۱۰ پیام قبلی تا الان هست اون رو چه جوری پردازش
// میکنی؟" and "برای یادگیری‌های که برای همه‌ی گروه‌ها یکسان هست چیکار
// میکنی مثلا تبلیغات"). Before this, audit_log recorded that an admin
// banned someone but nothing about the content, and violation_evidence
// only ever exists for violations the BOT already caught — which is
// precisely when a false negative is not happening. The result was a
// learning system that could only ever re-confirm domains it already
// blocked, never discover a new one.
//
// Deliberately NOT raw message text. prog.md §15.2 is explicit ("Do not
// keep raw content forever. Define retention.") and §32.8 forbids raw
// messages leaving a group at all. What is kept is the derived feature
// set §32.1 itself lists — domains, hashtags, mention/link presence, a
// fingerprint hash — which is what pattern learning needs and is safe to
// aggregate. Short TTL, small cap, Redis only: this is a lookback window,
// not an archive.

// MessageFeatures is one message's derived, non-content signature.
type MessageFeatures struct {
	MessageID int64    `json:"m"`
	Hash      string   `json:"h,omitempty"`
	Domains   []string `json:"d,omitempty"`
	Hashtags  []string `json:"t,omitempty"`
	HasLink   bool     `json:"l,omitempty"`
	Forwarded bool     `json:"f,omitempty"`
	Date      int64    `json:"ts,omitempty"`
}

// recentFeaturesPushScript appends one entry and trims the list to its cap
// in a single round trip, refreshing the TTL — per this project's standing
// rule that every Redis access goes through redis.NewScript.
var recentFeaturesPushScript = redis.NewScript(`
	redis.call('LPUSH', KEYS[1], ARGV[1])
	redis.call('LTRIM', KEYS[1], 0, tonumber(ARGV[2]) - 1)
	redis.call('EXPIRE', KEYS[1], ARGV[3])
	return 1
`)

var recentFeaturesReadScript = redis.NewScript(`
	return redis.call('LRANGE', KEYS[1], 0, tonumber(ARGV[1]) - 1)
`)

func recentFeaturesKey(groupID, userID int64) string {
	return fmt.Sprintf("recent:%d:%d", groupID, userID)
}

// PushRecentFeatures records one message's features. Best-effort by
// contract: the caller (message-analyzer's hot path) must never fail a
// message because this buffer could not be written.
func (s *Store) PushRecentFeatures(ctx context.Context, groupID, userID int64, f MessageFeatures, cap int, ttl time.Duration) error {
	if cap <= 0 {
		cap = 10
	}
	blob, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return recentFeaturesPushScript.Run(ctx, s.rdb,
		[]string{recentFeaturesKey(groupID, userID)},
		blob, cap, int(ttl.Seconds()),
	).Err()
}

// GetRecentFeatures returns up to limit of a user's most recent message
// features in a group, newest first — the lookback an admin's manual
// action is interpreted against.
func (s *Store) GetRecentFeatures(ctx context.Context, groupID, userID int64, limit int) ([]MessageFeatures, error) {
	if limit <= 0 {
		limit = 10
	}
	res, err := recentFeaturesReadScript.Run(ctx, s.rdb,
		[]string{recentFeaturesKey(groupID, userID)}, limit).Result()
	if err != nil {
		if err == redis.Nil {
			return nil, nil
		}
		return nil, err
	}
	raw, ok := res.([]any)
	if !ok {
		return nil, nil
	}
	out := make([]MessageFeatures, 0, len(raw))
	for _, item := range raw {
		str, ok := item.(string)
		if !ok {
			continue
		}
		var f MessageFeatures
		if json.Unmarshal([]byte(str), &f) == nil {
			out = append(out, f)
		}
	}
	return out, nil
}

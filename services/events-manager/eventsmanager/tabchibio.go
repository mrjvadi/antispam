package eventsmanager

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/telegramapi"
)

// tabchibio.go implements the Tabchi detector's profile signal — the
// user's own observation: "بعضی از تبچی ها اسم و بیو این چیزا رو لینک دار
// میزارن و داخل گروه میکنن بیو رو چک کن".
//
// An advertising account's whole purpose is driving traffic somewhere, so
// it very often carries that destination in its own name or bio. That is
// a property of the account rather than of any one message, which makes
// it a genuinely independent signal from the ad-ratio: it is available
// the moment they walk in, before they have posted anything at all.
//
// The awkward part is that Telegram never sends bio in an update. It only
// comes from getChat on the user, which is a whole extra API call, so
// this is deliberately not done for every join everywhere — see
// shouldCheckProfileLinks for exactly when it runs.

// userBioTTL is how long one fetched bio is reused. Long, because a bio
// changes rarely and the cache is keyed by user rather than by group —
// one fetch then serves every group that user turns up in.
const userBioTTL = 24 * time.Hour

// profileCheckTimeout bounds the backgrounded lookup. The join it belongs
// to has long since been handled, so this only exists to stop a hung
// Telegram call from leaking a goroutine.
const profileCheckTimeout = 15 * time.Second

// profileLinkRe matches the shapes an advertiser actually uses in a name
// or bio: a full URL, a bare t.me/telegram.me link, or an @username.
//
// Deliberately narrower than message-analyzer's own link regex, and kept
// local rather than shared: that one is tuned for prose (it accepts bare
// domains like "example.com", which in a display name would fire on
// ordinary text containing a dot) while this one only accepts things that
// are unambiguously a pointer somewhere else.
var profileLinkRe = regexp.MustCompile(`(?i)(https?://\S+|\b(?:t\.me|telegram\.me)/\S+|@[A-Za-z][A-Za-z0-9_]{4,})`)

// profileLinkEvidence reports whether a user's profile advertises a
// destination, and what it found. The returned detail is the matched
// pointer itself — durable evidence an admin can read back when deciding
// whether to clear the suspect, not an opaque "profile looked bad".
func profileLinkEvidence(firstName, lastName, username, bio string) (string, bool) {
	// The user's own @username is excluded: everyone has one, and it is
	// not something they chose to advertise WITH. Only what they wrote
	// into their display name or bio counts.
	combined := strings.TrimSpace(strings.Join([]string{firstName, lastName, bio}, " "))
	if combined == "" {
		return "", false
	}
	matches := profileLinkRe.FindAllString(combined, -1)
	var kept []string
	for _, m := range matches {
		// Skip a self-reference: an account whose display name repeats its
		// own @username is not advertising anywhere else.
		if username != "" && strings.EqualFold(strings.TrimPrefix(m, "@"), username) {
			continue
		}
		kept = append(kept, m)
	}
	if len(kept) == 0 {
		return "", false
	}
	return strings.Join(kept, " "), true
}

// fetchUserBio returns a user's profile bio, from cache when possible.
// An error is never fatal to the caller — a bio we could not read simply
// means this signal contributes nothing for that user.
func (m *Manager) fetchUserBio(ctx context.Context, userID int64) (string, error) {
	if m.redis != nil {
		if bio, found, err := m.redis.GetUserBio(ctx, userID); err == nil && found {
			return bio, nil
		}
	}
	if m.botToken == "" {
		return "", fmt.Errorf("no bot token configured for getChat")
	}

	q := url.Values{}
	q.Set("chat_id", fmt.Sprintf("%d", userID))
	raw, err := telegramapi.FetchJSON(ctx, m.httpClient, m.telegramAPIBase(), m.botToken, "getChat", q, 0)
	if err != nil {
		return "", err
	}
	var result struct {
		Bio string `json:"bio"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", err
	}
	if m.redis != nil {
		// Cached even when empty — most users have no bio, and remembering
		// that is exactly what stops this from re-fetching them forever.
		_ = m.redis.SetUserBio(ctx, userID, result.Bio, userBioTTL)
	}
	return result.Bio, nil
}

// checkProfileLinks fetches the joining user's bio and, if their profile
// advertises somewhere, records it as Tabchi evidence.
//
// Best-effort throughout: a Telegram failure, a missing token or a
// database error all mean this signal simply does not contribute. A join
// must never be delayed or dropped because a profile lookup went wrong.
func (m *Manager) checkProfileLinks(ctx context.Context, userID, groupID int64, firstName, username string) {
	bio, err := m.fetchUserBio(ctx, userID)
	if err != nil {
		m.log.Debug("tabchi: bio fetch failed", logger.Error(err), logger.Int64("user_id", userID))
		return
	}
	detail, found := profileLinkEvidence(firstName, "", username, bio)
	if !found {
		return
	}
	if _, _, err := m.pg.RecordTabchiEvidence(ctx, userID,
		pgstore.TabchiEvidenceBioLink, groupID, detail, pgstore.DefaultTabchiThresholds()); err != nil {
		m.log.Warn("tabchi: bio evidence failed", logger.Error(err), logger.Int64("user_id", userID))
		return
	}
	m.log.Info("tabchi: profile link recorded",
		logger.Int64("user_id", userID), logger.Int64("group_id", groupID))
	// Same reasoning as manager.go's honeypot-evidence call: this can be
	// the evidence that confirms the user, so message-analyzer's
	// TabchiShouldBan cache-aside (tabchicache.go) must not keep serving a
	// stale "not confirmed" answer for the rest of its TTL.
	if m.redis != nil {
		if err := m.redis.ClearTabchiStatusCache(ctx, userID); err != nil {
			m.log.Debug("tabchi: status cache invalidation failed", logger.Error(err), logger.Int64("user_id", userID))
		}
	}
}

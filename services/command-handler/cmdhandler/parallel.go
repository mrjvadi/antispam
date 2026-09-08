// Package cmdhandler's parallel.go holds this service's one primitive for
// fanning a bounded set of independent, network-bound lookups out across
// goroutines instead of walking them one at a time, plus the two label
// resolvers (userLabels/groupLabels) nearly every fanned-out render here
// needs.
//
// Why this exists (2026-09-02 — the same real incident class had already
// been found and fixed three times that week: action-worker's
// relayPingToUserbot, and this package's own handleJoinAllBotsCommand and
// its finishJoinAllBots split): every command and every panel button press
// is handled inside one of command-handler's limited concurrent JetStream
// processing slots (CMD_MAX_ACK_PENDING), bounded by CMD_ACK_WAIT (30s
// default — see config.go). A handler that walks N groups or N users
// calling Telegram once per iteration therefore pays N × (up to the 10s
// http.Client timeout set in handler.go) on that one slot, which both
// starves the queue's remaining slots and, past CMD_ACK_WAIT, makes
// JetStream assume this consumer died and redeliver the message
// mid-flight — the worst observed symptom of which was a command that
// silently never replied at all.
//
// The shape every converted caller now uses is "pre-size the result slice,
// have goroutine i write only element i, wait": each goroutine owns
// exactly one slot of shared memory, so there is no mutex and no shared
// map anywhere in this file's callers, and the rendered output keeps
// exactly the input's order — a picker whose rows reshuffled from one
// render to the next would be its own bug.
package cmdhandler

import (
	"context"
	"sync"

	"github.com/mrjvadi/antispamV2/shared/locale"
)

// telegramFanoutConcurrency bounds how many live Bot API calls one
// fanned-out render keeps in flight at once. Deliberately not unbounded:
// these renders can span every group in the fleet (findgroup.go's title
// search, finduser.go's membership scan), and Telegram answers a few
// hundred simultaneous getChat calls on one token with 429s — which would
// trade a slow render for a broken one. 8 keeps the worst case at
// ceil(N/8) × the client timeout while staying well clear of any real
// rate limit.
const telegramFanoutConcurrency = 8

// storeFanoutConcurrency is telegramFanoutConcurrency's counterpart for
// fan-outs that only touch this fleet's own datastores (Postgres/Mongo/
// Redis, via groupsettings) and never Telegram: there is no third-party
// rate limit to respect, so the bound exists purely so one /global*
// command can't open an unbounded number of connections at once.
const storeFanoutConcurrency = 16

// parallelDo runs fn(0), fn(1), … fn(n-1) with at most limit of them in
// flight at a time, and returns only once every one has finished.
//
// fn MUST confine its writes to memory it alone owns for that one index —
// the established pattern here is a slice pre-sized to n where fn(i)
// writes only element i. Nothing in this helper serializes anything else,
// and a shared map written from fn is a data race, not a slow render.
func parallelDo(n, limit int, fn func(i int)) {
	switch {
	case n <= 0:
		return
	case n == 1:
		// One item is the common case for most callers here (a one-group
		// admin's picker, a single-entry list). Running it inline keeps
		// that case free of goroutine and channel setup, and keeps any
		// panic on the caller's own goroutine where its stack is useful.
		fn(0)
		return
	}
	if limit <= 0 || limit > n {
		limit = n
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			fn(i)
		}()
	}
	wg.Wait()
}

// userLabels resolves one display label per id, concurrently, returning
// them in the input's own order — the fan-out form of userLabel
// (userlabel.go) for the list renderers that need a whole page of labels
// at once. Every element is produced by exactly one call to userLabel, so
// each label is identical to what the old one-at-a-time loop produced,
// including its fall back to the bare numeric id on a lookup failure.
func (h *Handler) userLabels(ctx context.Context, groupID int64, ids []int64) []string {
	labels := make([]string, len(ids))
	parallelDo(len(ids), telegramFanoutConcurrency, func(i int) {
		labels[i] = h.userLabel(ctx, groupID, ids[i])
	})
	return labels
}

// groupLabels resolves one display label per group id, concurrently,
// returning them in the input's own order — the fan-out form of
// resolveGroupLabel (superpanel.go) for the group pickers. Same identical-
// per-element guarantee as userLabels above, including its fall back to
// "cmd.panelpv_group_fallback" when the live getChat lookup fails.
func (h *Handler) groupLabels(ctx context.Context, lang locale.Lang, groupIDs []int64) []string {
	labels := make([]string, len(groupIDs))
	parallelDo(len(groupIDs), telegramFanoutConcurrency, func(i int) {
		labels[i] = h.resolveGroupLabel(ctx, lang, groupIDs[i])
	})
	return labels
}

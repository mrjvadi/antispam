package orchestratorsvc

import (
	"encoding/json"
	"fmt"
	"time"

	"golang.org/x/time/rate"
)

// opPolicy is one op's complete rule (2026-08-30, explicit user follow-up:
// the first version of this file was just a map[string]bool allowlist —
// "این policies که نوشتی خیلی خوب نیست، خیلی قوی بنویس" — these policies
// aren't very good, write them much stronger). This service holds the
// Docker socket — every request it accepts ultimately becomes a real
// container on the host — so "the op name is recognized" alone is not
// enough:
//
//   - validate: strict payload-shape/value checking (a well-formed slot,
//     not just "any string"), run before the Docker Engine API is ever
//     touched.
//   - limiter: an explicit rate cap on how many containers this service
//     will launch per unit time, fleet-wide — the same reasoning as
//     services/userbot-pool's own agentpolicy.go: shared/userbotagent's
//     relay carries no caller identity to key a per-caller limiter on,
//     and unbounded container creation is a real resource-exhaustion
//     path on a box already tight on RAM (see this project's own swap
//     file, added the same day specifically because memory here is
//     scarce).
//
// An op with no entry here is rejected outright.
type opPolicy struct {
	validate func(payload json.RawMessage) error
	limiter  *rate.Limiter
}

var policies = map[string]*opPolicy{
	launchOp: {
		validate: validateLaunch,
		// Deliberately tight: a legitimate admin launches a handful of
		// these per session, by hand, at human typing speed. Anything
		// faster is either a bug or abuse, and either way should be
		// slowed down, not indulged.
		limiter: rate.NewLimiter(rate.Every(5*time.Second), 3),
	},
	launchPoolOp: {
		validate: validateLaunch,
		// Same shape and same reasoning as launchOp above — this fires
		// automatically once per successful login (loginsvc calls it
		// itself), not from direct admin typing, but it's still a
		// container-creation op on the one service with the Docker
		// socket, so it gets the identical cap.
		limiter: rate.NewLimiter(rate.Every(5*time.Second), 3),
	},
	stopOp: {
		// Same payload shape (just a slot) as launchOp — validateLaunch's
		// character/length rules are exactly what a legitimate slot must
		// satisfy either way, no separate validator needed.
		validate: validateLaunch,
		// A human closing a stuck login by hand — same "handful of these
		// per session, at typing speed" reasoning as launchOp.
		limiter: rate.NewLimiter(rate.Every(5*time.Second), 3),
	},
}

// opPolicyFor returns op's policy and whether it exists at all — a
// missing entry means "not allowed", full stop, before validate or the
// rate limiter are ever consulted.
func opPolicyFor(op string) (*opPolicy, bool) {
	p, ok := policies[op]
	return p, ok
}

// maxSlotLength is generous for a UUID or the 8-hex-character IDs
// cmdhandler's /userbotlogin actually generates, while still bounding how
// long a Docker container name (which slot becomes part of, see
// sanitizeSlot) can get.
const maxSlotLength = 64

func validateLaunch(payload json.RawMessage) error {
	var p struct {
		Slot string `json:"slot"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return fmt.Errorf(`invalid payload: need {"slot": "..."}`)
	}
	if p.Slot == "" {
		return fmt.Errorf("slot must not be empty")
	}
	if len(p.Slot) > maxSlotLength {
		return fmt.Errorf("slot is implausibly long (%d chars, max %d)", len(p.Slot), maxSlotLength)
	}
	for _, r := range p.Slot {
		isAllowed := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '.' || r == '-'
		if !isAllowed {
			return fmt.Errorf("slot contains a character not allowed in a container name: %q", r)
		}
	}
	return nil
}

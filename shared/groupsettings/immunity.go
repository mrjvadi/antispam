package groupsettings

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// immunity.go is the one shared, three-state immunity decision
// (fix-COURT.md §1, category 1, package 1): a VIP, an exempt user, a real
// (non-expired) admin of this same group, the group creator and an
// anonymous admin are immune to punitive action; everyone else is not;
// and a failed or degraded read is unknown — never "not immune". Unknown
// means a punitive action is neither produced nor executed (fail-closed):
// a default snapshot without immunity lists must never be the basis of a
// punishment. Producer-side gates and action-worker's final gate both
// decide through this file so the two layers cannot drift apart.

// ImmunityState is the three-state outcome of an immunity check.
type ImmunityState int

const (
	// ImmunityUnknown: immunity could not be established (read error,
	// degraded/default snapshot, snapshot of another group, no target).
	// Punitive action must not proceed.
	ImmunityUnknown ImmunityState = iota
	// ImmunityImmune: the target is protected in this group.
	ImmunityImmune
	// ImmunityNotImmune: the target was checked against a real snapshot
	// of this group and holds no immunity in it.
	ImmunityNotImmune
)

func (s ImmunityState) String() string {
	switch s {
	case ImmunityImmune:
		return "immune"
	case ImmunityNotImmune:
		return "not_immune"
	default:
		return "unknown"
	}
}

// Immunity reasons, recorded verbatim in audit metadata so a refusal says
// exactly which protection (or which failure) fired.
const (
	ImmunityReasonVIP            = "vip"
	ImmunityReasonExempt         = "exempt"
	ImmunityReasonAdmin          = "admin"
	ImmunityReasonCreator        = "creator"
	ImmunityReasonAnonymousAdmin = "anonymous_admin"
	ImmunityReasonNotImmune      = "not_immune"
	ImmunityReasonUnknown        = "unknown"
)

// telegramAnonymousAdminUserID is Telegram's fixed GroupAnonymousBot
// pseudo-id, stamped as the sender of an anonymous-admin ("send as the
// group") message. It is an admin by construction and always immune.
const telegramAnonymousAdminUserID = 1087968824

// ImmunityResult is one immunity decision: the state plus the reason kind
// above. Creator distinguishes the absolutely-immune creator from an
// ordinary admin (demote is the lawful route against an admin, never
// against the creator).
type ImmunityResult struct {
	State   ImmunityState
	Reason  string
	Creator bool
}

// ImmunityInSnapshot is the pure decision over one already-read snapshot.
// It returns unknown for a nil/degraded snapshot, a snapshot belonging to
// a different group, or a zero target — the three shapes that previously
// read as "no VIPs, no exemptions, no admins" and let punishment through.
func ImmunityInSnapshot(snap *Snapshot, groupID, userID int64, now time.Time) ImmunityResult {
	if userID == telegramAnonymousAdminUserID || (groupID != 0 && userID == groupID) {
		// Anonymous admin: sender_chat is the group itself, or the fixed
		// pseudo-id. Immune regardless of snapshot state.
		return ImmunityResult{State: ImmunityImmune, Reason: ImmunityReasonAnonymousAdmin}
	}
	if snap == nil || snap.Degraded || snap.GroupID != groupID || userID == 0 {
		return ImmunityResult{State: ImmunityUnknown, Reason: ImmunityReasonUnknown}
	}
	key := strconv.FormatInt(userID, 10)
	if _, ok := snap.Settings.VIPs[key]; ok {
		return ImmunityResult{State: ImmunityImmune, Reason: ImmunityReasonVIP}
	}
	if _, ok := snap.Settings.Exemptions[key]; ok {
		return ImmunityResult{State: ImmunityImmune, Reason: ImmunityReasonExempt}
	}
	for _, a := range snap.Admins {
		if a.UserID != userID {
			continue
		}
		if a.ExpiresAt != nil && !now.Before(*a.ExpiresAt) {
			continue // an expired admin record is not immunity
		}
		if isCreatorAdmin(a) {
			return ImmunityResult{State: ImmunityImmune, Reason: ImmunityReasonCreator, Creator: true}
		}
		return ImmunityResult{State: ImmunityImmune, Reason: ImmunityReasonAdmin}
	}
	return ImmunityResult{State: ImmunityNotImmune, Reason: ImmunityReasonNotImmune}
}

// isCreatorAdmin reports whether an admin record is the group creator.
// Source "creator" is the explicit record; until every writer stamps it,
// a Telegram-sourced record holding FullPermissions is also treated as
// the creator (that is exactly how the creator is synced today — see
// telegramrights.go), which errs on the side of absolute immunity. A
// manually granted bot-admin ("manual" source, also FullPermissions) is
// an ordinary admin, not the creator.
func isCreatorAdmin(a Admin) bool {
	if a.Source == "creator" {
		return true
	}
	if a.Permissions != FullPermissions {
		return false
	}
	switch a.Source {
	case "telegram_promotion", "admin_reconcile", "reloadadmins":
		return true
	default:
		return false
	}
}

// ProducerImmunityInSnapshot is the one producer-side immunity decision
// every automated producer (dispatcher, events-manager, message-analyzer,
// nsfw-scanner, sybil-detection) must use instead of a local copy: the
// snapshot was already fetched for groupID, so a zero GroupID on an
// in-memory snapshot means "identity not stamped", not another group —
// but a stamped snapshot of a different group, a degraded/default
// snapshot, a nil snapshot, or a zero target is unknown, and unknown
// means the punitive action is not produced (fail-closed). Immune and
// not-immune are decided by ImmunityInSnapshot, the same function the
// final gate uses, so producer and executor cannot drift apart.
func ProducerImmunityInSnapshot(snap *Snapshot, groupID, userID int64, now time.Time) ImmunityResult {
	if snap == nil {
		return ImmunityResult{State: ImmunityUnknown, Reason: ImmunityReasonUnknown}
	}
	gid := groupID
	if gid == 0 {
		gid = snap.GroupID
	}
	cp := *snap
	if cp.GroupID == 0 {
		cp.GroupID = gid
	}
	return ImmunityInSnapshot(&cp, gid, userID, now)
}

var errImmunityStoreUnavailable = errors.New("groupsettings: immunity check: settings store unavailable")

// CheckImmunity reads the group's snapshot and decides immunity for
// userID in groupID. Any read failure, a degraded snapshot, or a snapshot
// too old to trust returns ImmunityUnknown with the error — the caller in
// a punitive path must fail closed, never treat it as not-immune. A
// cached snapshot older than the cache TTL is re-read from Mongo first,
// so a sliding-TTL cache entry cannot keep a stale immunity list alive
// indefinitely for an active group.
func (s *Store) CheckImmunity(ctx context.Context, groupID, userID int64) (ImmunityResult, error) {
	unknown := ImmunityResult{State: ImmunityUnknown, Reason: ImmunityReasonUnknown}
	if s == nil || s.mongo == nil {
		return unknown, errImmunityStoreUnavailable
	}
	snap, err := s.Get(ctx, groupID)
	if err != nil {
		return unknown, fmt.Errorf("groupsettings: immunity check: %w", err)
	}
	if snap != nil && !snap.Degraded && s.ttl > 0 &&
		(snap.UpdatedAt.IsZero() || time.Since(snap.UpdatedAt) > s.ttl) {
		fresh, rerr := s.reload(ctx, groupID)
		if rerr != nil {
			return unknown, fmt.Errorf("groupsettings: immunity check refresh: %w", rerr)
		}
		snap = fresh
	}
	res := ImmunityInSnapshot(snap, groupID, userID, time.Now())
	if res.State == ImmunityUnknown {
		return res, fmt.Errorf("groupsettings: immunity unknown for group %d user %d (degraded or mismatched snapshot)", groupID, userID)
	}
	return res, nil
}

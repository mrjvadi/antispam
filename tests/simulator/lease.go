package simulator

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// Telegram account lease from baseprog — PROPOSED fake contract.
//
// Owner requirement: antispam takes a Telegram account fully from baseprog
// under an exclusive lease/reservation; during the lease it is never given
// to anyone else; another project may lease for a fixed period, after
// which the account is freed for reassignment.
//
// IMPORTANT: as of this writing there is no approved baseprog contract/law
// for this lease in this repo (no baseprog lease client, subject, or schema
// exists in antispam's code). This file is therefore a fake of a PROPOSED
// contract, built only to pin the required behaviour in scenarios. It must
// not be read as the real baseprog contract; the real one needs baseprog's
// approved law first, then this fake is replaced by that contract's client.

var (
	ErrAccountLeased   = errors.New("account already leased exclusively")
	ErrLeaseNotHeld    = errors.New("lease not held by this project")
	ErrLeaseExpired    = errors.New("lease expired")
	ErrAccountNotFound = errors.New("account not found")
)

type Lease struct {
	AccountID string
	Project   string
	GrantedAt time.Time
	ExpiresAt time.Time // zero = exclusive until released (antispam mode)
	Token     string    // fencing token: stale holders cannot act after re-lease
}

type LeaseEvent struct {
	Kind      string // granted | denied | expired | released | reassigned | use-denied
	AccountID string
	Project   string
	Origin    string // who/what caused it — never empty
	At        time.Time
}

// FakeBaseprogLease is the in-memory proposed-contract fake. All accounts
// and projects are invented; nothing connects anywhere.
type FakeBaseprogLease struct {
	mu       sync.Mutex
	accounts map[string]bool
	leases   map[string]*Lease
	events   []LeaseEvent
	seq      int
	Now      func() time.Time
}

func NewFakeBaseprogLease(accountIDs ...string) *FakeBaseprogLease {
	f := &FakeBaseprogLease{accounts: map[string]bool{}, leases: map[string]*Lease{}, Now: time.Now}
	for _, id := range accountIDs {
		f.accounts[id] = true
	}
	return f
}

func (f *FakeBaseprogLease) log(kind, account, project, origin string) {
	f.events = append(f.events, LeaseEvent{Kind: kind, AccountID: account, Project: project, Origin: origin, At: f.Now()})
}

// Acquire takes an exclusive lease. ttl==0 means exclusive until Release
// (antispam's mode); ttl>0 is a fixed-period lease after which the account
// is free for reassignment. A second project acquiring during a live lease
// is denied — that denial is the core owner requirement.
func (f *FakeBaseprogLease) Acquire(accountID, project string, ttl time.Duration) (*Lease, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.accounts[accountID] {
		f.log("denied", accountID, project, "acquire: unknown account")
		return nil, ErrAccountNotFound
	}
	if cur, ok := f.leases[accountID]; ok {
		if cur.ExpiresAt.IsZero() || f.Now().Before(cur.ExpiresAt) {
			f.log("denied", accountID, project, fmt.Sprintf("acquire: held by %s", cur.Project))
			return nil, ErrAccountLeased
		}
		f.log("expired", accountID, cur.Project, "acquire: previous lease expired")
		delete(f.leases, accountID)
	}
	f.seq++
	l := &Lease{AccountID: accountID, Project: project, GrantedAt: f.Now(),
		Token: fmt.Sprintf("fence-%d", f.seq)}
	if ttl > 0 {
		l.ExpiresAt = f.Now().Add(ttl)
	}
	f.leases[accountID] = l
	f.log("granted", accountID, project, "acquire")
	cp := *l
	return &cp, nil
}

// Use checks the holder may still act with the account right now. Expired
// mid-work, released, or fenced-out (re-leased to someone else) holders are
// denied — a stale holder must never keep using the account.
func (f *FakeBaseprogLease) Use(l *Lease) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.leases[l.AccountID]
	if !ok || cur.Token != l.Token {
		f.log("use-denied", l.AccountID, l.Project, "use: not current holder (fencing)")
		return ErrLeaseNotHeld
	}
	if !cur.ExpiresAt.IsZero() && !f.Now().Before(cur.ExpiresAt) {
		f.log("expired", l.AccountID, l.Project, "use: lease expired mid-work")
		delete(f.leases, l.AccountID)
		return ErrLeaseExpired
	}
	return nil
}

// Release frees the account (lease cancellation by the holder).
func (f *FakeBaseprogLease) Release(l *Lease) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.leases[l.AccountID]
	if !ok || cur.Token != l.Token {
		f.log("use-denied", l.AccountID, l.Project, "release: not current holder")
		return ErrLeaseNotHeld
	}
	delete(f.leases, l.AccountID)
	f.log("released", l.AccountID, l.Project, "release by holder")
	return nil
}

func (f *FakeBaseprogLease) Events() []LeaseEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]LeaseEvent{}, f.events...)
}

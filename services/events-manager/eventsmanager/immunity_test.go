package eventsmanager

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/publisher"
)

// immunity_test.go is the fix-court package 3+8 regression for
// events-manager: the producer gate suppresses join/emergency/tabchi
// punitive actions for VIP/exempt/admin/creator, unknown settings, and
// dry-run; and a gate unlock requires that same gate's mute provenance.

type fakeJetStream struct {
	jetstream.JetStream
	mu        sync.Mutex
	published []fakePublishedMsg
}

type fakePublishedMsg struct {
	subject string
	data    []byte
}

func (f *fakeJetStream) PublishMsgAsync(msg *nats.Msg, _ ...jetstream.PublishOpt) (jetstream.PubAckFuture, error) {
	f.mu.Lock()
	f.published = append(f.published, fakePublishedMsg{subject: msg.Subject, data: msg.Data})
	f.mu.Unlock()
	return &fakePubAckFuture{msg: msg}, nil
}

func (f *fakeJetStream) snapshot() []fakePublishedMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakePublishedMsg, len(f.published))
	copy(out, f.published)
	return out
}

type fakePubAckFuture struct{ msg *nats.Msg }

func (f *fakePubAckFuture) Ok() <-chan *jetstream.PubAck {
	ch := make(chan *jetstream.PubAck, 1)
	ch <- &jetstream.PubAck{}
	return ch
}
func (f *fakePubAckFuture) Err() <-chan error { return make(chan error) }
func (f *fakePubAckFuture) Msg() *nats.Msg    { return f.msg }

type fakeSettings struct {
	snap *groupsettings.Snapshot
	err  error
}

func (f fakeSettings) Get(context.Context, int64) (*groupsettings.Snapshot, error) {
	return f.snap, f.err
}
func (f fakeSettings) CanPin(context.Context, int64, int64) (bool, error) { return false, nil }
func (f fakeSettings) AddAdmin(context.Context, int64, groupsettings.Admin) (*groupsettings.Snapshot, error) {
	return f.snap, f.err
}
func (f fakeSettings) RemoveAdmin(context.Context, int64, int64) (*groupsettings.Snapshot, error) {
	return f.snap, f.err
}

func gateManager(snap *groupsettings.Snapshot, err error) (*Manager, *fakeJetStream) {
	js := &fakeJetStream{}
	return &Manager{
		pub:      publisher.New(js, time.Second, logger.Nop()),
		settings: fakeSettings{snap: snap, err: err},
		log:      logger.Nop(),
	}, js
}

func TestGateOutcome_ImmuneUnknownDryRun(t *testing.T) {
	vip := &groupsettings.Snapshot{Settings: groupsettings.Settings{VIPs: map[string]groupsettings.VIPEntry{"555": {}}}}
	exempt := &groupsettings.Snapshot{Settings: groupsettings.Settings{Exemptions: map[string]groupsettings.ExemptionEntry{"555": {}}}}
	admin := &groupsettings.Snapshot{Admins: []groupsettings.Admin{{UserID: 555}}}
	creator := &groupsettings.Snapshot{Admins: []groupsettings.Admin{{UserID: 555, Permissions: groupsettings.FullPermissions}}}
	dry := &groupsettings.Snapshot{Settings: groupsettings.Settings{DryRunEnabled: true}}
	plain := &groupsettings.Snapshot{}

	for name, snap := range map[string]*groupsettings.Snapshot{
		"vip": vip, "exempt": exempt, "admin": admin, "creator": creator,
	} {
		if got := gateOutcome(snap, nil, 555); got != "immune" {
			t.Errorf("%s: outcome = %q, want immune", name, got)
		}
	}
	if got := gateOutcome(dry, nil, 555); got != "dry_run" {
		t.Errorf("dry-run: outcome = %q, want dry_run", got)
	}
	if got := gateOutcome(nil, errors.New("mongo down"), 555); got != "immunity_unknown" {
		t.Errorf("unknown: outcome = %q, want immunity_unknown", got)
	}
	if got := gateOutcome(nil, nil, 555); got != "immunity_unknown" {
		t.Errorf("nil snapshot: outcome = %q, want immunity_unknown", got)
	}
	if got := gateOutcome(plain, nil, 555); got != "" {
		t.Errorf("ordinary user: outcome = %q, want allowed", got)
	}
	past := time.Now().Add(-time.Hour)
	expired := &groupsettings.Snapshot{Admins: []groupsettings.Admin{{UserID: 555, ExpiresAt: &past}}}
	if got := gateOutcome(expired, nil, 555); got != "" {
		t.Errorf("expired admin: outcome = %q, want allowed", got)
	}
	// Degraded/default snapshot is unknown, never not-immune.
	degraded := &groupsettings.Snapshot{GroupID: -100123, Degraded: true,
		Settings: groupsettings.Settings{AntiSpamEnabled: true}}
	if got := gateOutcome(degraded, nil, 555); got != "immunity_unknown" {
		t.Errorf("degraded: outcome = %q, want immunity_unknown", got)
	}
}

// A stale gate button (no gate mute provenance — e.g. the user is under a
// punitive admin mute) must emit no unlock. With no Redis wired provenance
// is unprovable, which is the same fail-closed path.
func TestVerifyGate_WithoutProvenanceNoUnlock(t *testing.T) {
	m, js := gateManager(&groupsettings.Snapshot{}, nil)
	ctx := context.Background()
	evt := models.JoinGateCallbackEvent{ChatID: -100123, UserID: 555, TargetUserID: 555, MessageID: 42}

	if toast := m.verifyCaptcha(ctx, evt, locale.DefaultLang, 3); toast == "" {
		t.Error("verifyCaptcha returned empty toast")
	}
	if got := js.snapshot(); len(got) != 0 {
		t.Errorf("verifyCaptcha published %d actions without provenance, want 0", len(got))
	}

	// Forced-join verify needs a channel membership check first; with no
	// bot token it stops before the gate, still publishing nothing.
	_ = m.verifyForcedJoin(ctx, evt, locale.DefaultLang)
	if got := js.snapshot(); len(got) != 0 {
		t.Errorf("verifyForcedJoin published %d actions, want 0", len(got))
	}

	if m.satisfyGate(ctx, -100123, 555, "forced_add", "forced-add satisfied") {
		t.Error("satisfyGate reported success without provenance")
	}
	if got := js.snapshot(); len(got) != 0 {
		t.Errorf("satisfyGate published %d actions without provenance, want 0", len(got))
	}
}

// kickFailedCaptcha re-checks immunity at kick time.
func TestKickFailedCaptcha_ImmuneAndDryRunSuppressed(t *testing.T) {
	vip := &groupsettings.Snapshot{Settings: groupsettings.Settings{VIPs: map[string]groupsettings.VIPEntry{"555": {}}}}
	m, js := gateManager(vip, nil)
	m.kickFailedCaptcha(context.Background(), -100123, 555)
	if got := js.snapshot(); len(got) != 0 {
		t.Errorf("kicked immune user: %d actions, want 0", len(got))
	}

	dry := &groupsettings.Snapshot{Settings: groupsettings.Settings{DryRunEnabled: true}}
	m, js = gateManager(dry, nil)
	m.kickFailedCaptcha(context.Background(), -100123, 555)
	if got := js.snapshot(); len(got) != 0 {
		t.Errorf("kicked in dry-run: %d actions, want 0", len(got))
	}

	m, js = gateManager(nil, errors.New("settings down"))
	m.kickFailedCaptcha(context.Background(), -100123, 555)
	if got := js.snapshot(); len(got) != 0 {
		t.Errorf("kicked with unknown settings: %d actions, want 0", len(got))
	}

	m, js = gateManager(&groupsettings.Snapshot{}, nil)
	m.kickFailedCaptcha(context.Background(), -100123, 555)
	if got := js.snapshot(); len(got) != 1 {
		t.Errorf("ordinary user kick published %d actions, want 1", len(got))
	}
}

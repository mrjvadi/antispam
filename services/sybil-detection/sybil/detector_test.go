package sybil

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/publisher"
)

// detector_test.go is the fix-court package 3+8 regression for
// sybil-detection: lockdown+ban check the group's anti-spam switch,
// dry-run, and the triggering user's immunity; unknown settings fail
// closed; a ban publish failure is returned, not swallowed; and
// NewWithConfig never leaves a zero similar-name threshold.

type fakeSettings struct {
	snap *groupsettings.Snapshot
	err  error
}

func (f fakeSettings) Get(context.Context, int64) (*groupsettings.Snapshot, error) {
	return f.snap, f.err
}

type fakeJetStream struct {
	jetstream.JetStream
	mu        sync.Mutex
	published []string
	failOn    int // 1-based publish index to fail; 0 = never
	calls     int
}

func (f *fakeJetStream) PublishMsgAsync(msg *nats.Msg, _ ...jetstream.PublishOpt) (jetstream.PubAckFuture, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.failOn > 0 && f.calls == f.failOn {
		return &fakePubAckFuture{err: errors.New("nats down")}, nil
	}
	f.published = append(f.published, msg.Subject)
	return &fakePubAckFuture{}, nil
}

type fakePubAckFuture struct{ err error }

func (f *fakePubAckFuture) Ok() <-chan *jetstream.PubAck {
	ch := make(chan *jetstream.PubAck, 1)
	if f.err == nil {
		ch <- &jetstream.PubAck{}
	}
	return ch
}
func (f *fakePubAckFuture) Err() <-chan error {
	ch := make(chan error, 1)
	if f.err != nil {
		ch <- f.err
	}
	return ch
}
func (f *fakePubAckFuture) Msg() *nats.Msg { return nil }

func gateDetector(snap *groupsettings.Snapshot, err error, js *fakeJetStream) *Detector {
	return &Detector{
		pub:          publisher.New(js, time.Second, logger.Nop()),
		settings:     fakeSettings{snap: snap, err: err},
		lockDuration: time.Minute,
		log:          logger.Nop(),
	}
}

func TestTriggerRaidLockdown_GateSuppresses(t *testing.T) {
	on := groupsettings.Settings{AntiSpamEnabled: true}
	cases := []struct {
		name string
		snap *groupsettings.Snapshot
		err  error
	}{
		{"unknown", nil, errors.New("down")},
		{"degraded default unknown", &groupsettings.Snapshot{GroupID: -100123, Degraded: true,
			Settings: groupsettings.Settings{AntiSpamEnabled: true}}, nil},
		{"antispam off", &groupsettings.Snapshot{Settings: groupsettings.Settings{}}, nil},
		{"dry run", &groupsettings.Snapshot{Settings: groupsettings.Settings{AntiSpamEnabled: true, DryRunEnabled: true}}, nil},
		{"vip trigger", &groupsettings.Snapshot{Settings: groupsettings.Settings{
			AntiSpamEnabled: true, VIPs: map[string]groupsettings.VIPEntry{"555": {}},
		}}, nil},
		{"exempt trigger", &groupsettings.Snapshot{Settings: groupsettings.Settings{
			AntiSpamEnabled: true, Exemptions: map[string]groupsettings.ExemptionEntry{"555": {}},
		}}, nil},
		{"admin trigger", &groupsettings.Snapshot{Settings: on, Admins: []groupsettings.Admin{{UserID: 555}}}, nil},
		{"creator trigger", &groupsettings.Snapshot{Settings: on, Admins: []groupsettings.Admin{
			{UserID: 555, Permissions: groupsettings.FullPermissions},
		}}, nil},
	}
	for _, c := range cases {
		js := &fakeJetStream{}
		d := gateDetector(c.snap, c.err, js)
		evt := models.ChatActionEvent{ChatID: -100123, UserID: 555, Action: "join"}
		if err := d.triggerRaidLockdown(context.Background(), evt, "raid"); err != nil {
			t.Errorf("%s: unexpected error %v", c.name, err)
		}
		if len(js.published) != 0 {
			t.Errorf("%s: published %v, want no lock/ban", c.name, js.published)
		}
	}

	// No settings store wired at all: fail closed.
	js := &fakeJetStream{}
	d := &Detector{pub: publisher.New(js, time.Second, logger.Nop()), log: logger.Nop()}
	evt := models.ChatActionEvent{ChatID: -100123, UserID: 555, Action: "join"}
	if err := d.triggerRaidLockdown(context.Background(), evt, "raid"); err != nil {
		t.Fatal(err)
	}
	if len(js.published) != 0 {
		t.Errorf("unwired settings published %v, want none", js.published)
	}
}

func TestTriggerRaidLockdown_OrdinaryPublishesAndBanErrorSurfaces(t *testing.T) {
	on := &groupsettings.Snapshot{Settings: groupsettings.Settings{AntiSpamEnabled: true}}
	evt := models.ChatActionEvent{ChatID: -100123, UserID: 555, Action: "join"}

	js := &fakeJetStream{}
	d := gateDetector(on, nil, js)
	if err := d.triggerRaidLockdown(context.Background(), evt, "raid"); err != nil {
		t.Fatal(err)
	}
	if len(js.published) != 2 {
		t.Errorf("published %v, want lock + ban", js.published)
	}

	// Second publish is the ban: its failure must be returned.
	js = &fakeJetStream{failOn: 2}
	d = gateDetector(on, nil, js)
	if err := d.triggerRaidLockdown(context.Background(), evt, "raid"); err == nil {
		t.Error("ban publish failure was swallowed")
	}
}

func TestNewWithConfig_ThresholdDefaults(t *testing.T) {
	d := NewWithConfig(nil, nil, nil, nil, sharedcfg.NATSConfig{}, Config{}, logger.Nop())
	if d.similarNameThreshold != 5 {
		t.Errorf("similarNameThreshold = %d, want default 5", d.similarNameThreshold)
	}
	if d.raidThreshold != 10 {
		t.Errorf("raidThreshold = %d, want default 10", d.raidThreshold)
	}
	d = NewWithConfig(nil, nil, nil, nil, sharedcfg.NATSConfig{}, Config{SimilarNameThreshold: 3, RaidThreshold: 7}, logger.Nop())
	if d.similarNameThreshold != 3 || d.raidThreshold != 7 {
		t.Errorf("configured thresholds overridden: %d/%d", d.similarNameThreshold, d.raidThreshold)
	}
}

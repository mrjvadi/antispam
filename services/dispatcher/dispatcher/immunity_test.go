package dispatcher

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/publisher"
)

// immunity_test.go is the fix-court package 3+8 regression for dispatcher:
// structural locks (delete, policy ban, temporary-media delayed delete)
// must never publish against VIP/exempt/admin/creator/anonymous-admin,
// must fail closed when the immunity read is unknown (nil snapshot), and
// must be suppressed in a dry-run group — while an ordinary user still
// gets the action.

func gateTestDispatcher() (*Dispatcher, *fakeJetStream) {
	js := &fakeJetStream{}
	return &Dispatcher{pub: publisher.New(js, time.Second, logger.Nop()), log: logger.Nop()}, js
}

func immuneSnapshots() map[string]*groupsettings.Snapshot {
	expired := time.Now().Add(-time.Hour)
	_ = expired
	return map[string]*groupsettings.Snapshot{
		"vip":     {Settings: groupsettings.Settings{VIPs: map[string]groupsettings.VIPEntry{"555": {}}}},
		"exempt":  {Settings: groupsettings.Settings{Exemptions: map[string]groupsettings.ExemptionEntry{"555": {}}}},
		"admin":   {Admins: []groupsettings.Admin{{UserID: 555, Permissions: 1, Source: "telegram_promotion"}}},
		"creator": {Admins: []groupsettings.Admin{{UserID: 555, Permissions: groupsettings.FullPermissions, Source: "telegram_promotion"}}},
	}
}

func TestStructuralLock_NeverPublishesAgainstImmune(t *testing.T) {
	for name, snap := range immuneSnapshots() {
		t.Run(name, func(t *testing.T) {
			d, js := gateTestDispatcher()
			ctx := context.Background()
			if err := d.publishDelete(ctx, snap, 555, false, -100123, 42); err != nil {
				t.Fatal(err)
			}
			if err := d.publishDelayedDelete(ctx, snap, 555, false, -100123, 42, 60); err != nil {
				t.Fatal(err)
			}
			snap.Settings.Policies = map[models.PolicyKey]models.PolicySpec{
				"content.reply": {Enabled: true, Delete: true, Action: models.PolicyActionBan},
			}
			if err := d.publishPolicyOrDelete(ctx, snap, -100123, 555, false, 42, "content.reply"); err != nil {
				t.Fatal(err)
			}
			if got := js.snapshot(); len(got) != 0 {
				t.Errorf("published %d actions against immune user, want 0", len(got))
			}
		})
	}
}

func TestStructuralLock_AnonymousAdminAndUnknownAndDryRunSuppressed(t *testing.T) {
	d, js := gateTestDispatcher()
	ctx := context.Background()
	plain := &groupsettings.Snapshot{}
	// Anonymous admin (sender_chat) is immune even with a plain snapshot.
	if err := d.publishDelete(ctx, plain, 555, true, -100123, 42); err != nil {
		t.Fatal(err)
	}
	// Unknown immunity read (nil snapshot) fails closed.
	if err := d.publishDelete(ctx, nil, 555, false, -100123, 42); err != nil {
		t.Fatal(err)
	}
	if err := d.publishDelayedDelete(ctx, nil, 555, false, -100123, 42, 60); err != nil {
		t.Fatal(err)
	}
	// Dry-run group: lock and temporary-media delete both suppressed.
	dry := &groupsettings.Snapshot{Settings: groupsettings.Settings{DryRunEnabled: true}}
	if err := d.publishDelete(ctx, dry, 555, false, -100123, 42); err != nil {
		t.Fatal(err)
	}
	if err := d.publishDelayedDelete(ctx, dry, 555, false, -100123, 42, 60); err != nil {
		t.Fatal(err)
	}
	if got := js.snapshot(); len(got) != 0 {
		t.Errorf("published %d suppressed actions, want 0", len(got))
	}
}

func TestStructuralLock_OrdinaryUserStillActionedWithOrigin(t *testing.T) {
	d, js := gateTestDispatcher()
	ctx := context.Background()
	plain := &groupsettings.Snapshot{}
	if err := d.publishDelete(ctx, plain, 555, false, -100123, 42); err != nil {
		t.Fatal(err)
	}
	msgs := js.snapshot()
	if len(msgs) != 1 {
		t.Fatalf("published %d actions, want 1", len(msgs))
	}
	var req models.ActionRequest
	if err := json.Unmarshal(msgs[0].data, &req); err != nil {
		t.Fatal(err)
	}
	if req.Action != models.ActionDelete || req.UserID != 555 || req.MessageID != 42 || req.RuleName == "" {
		t.Errorf("delete request = %+v, want delete with user/message/rule origin", req)
	}
}

func TestProducerGate_ExpiredAdminNotImmuneDegradedUnknown(t *testing.T) {
	d, js := gateTestDispatcher()
	ctx := context.Background()
	past := time.Now().Add(-time.Hour)
	expired := &groupsettings.Snapshot{GroupID: -100123, Admins: []groupsettings.Admin{{UserID: 555, ExpiresAt: &past}}}
	if err := d.publishDelete(ctx, expired, 555, false, -100123, 42); err != nil {
		t.Fatal(err)
	}
	if got := js.snapshot(); len(got) != 1 {
		t.Fatalf("expired admin: published %d, want 1 (not immune)", len(got))
	}
	// Degraded/default snapshot: immunity unknown, nothing published —
	// even though its defaults have anti-spam on and no immunity lists.
	degraded := &groupsettings.Snapshot{GroupID: -100123, Degraded: true,
		Settings: groupsettings.Settings{AntiSpamEnabled: true}}
	if err := d.publishDelete(ctx, degraded, 555, false, -100123, 43); err != nil {
		t.Fatal(err)
	}
	if err := d.publishDelayedDelete(ctx, degraded, 555, false, -100123, 43, 60); err != nil {
		t.Fatal(err)
	}
	// Snapshot of another group is unknown too.
	other := &groupsettings.Snapshot{GroupID: -200999}
	if err := d.publishDelete(ctx, other, 555, false, -100123, 44); err != nil {
		t.Fatal(err)
	}
	if got := js.snapshot(); len(got) != 1 {
		t.Fatalf("degraded/mismatched snapshot published %d actions total, want still 1", len(got))
	}
}

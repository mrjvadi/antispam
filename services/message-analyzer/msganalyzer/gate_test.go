package msganalyzer

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// gate_test.go is the fix-court package 3+8 regression for
// message-analyzer: unknown settings fail closed (no anti-spam-on
// default snapshot), Analyze shares the live immunity gate, filter
// deletes carry user/rule origin, and the tabchi fan-out decision checks
// the destination group's immunity/dry-run/anti-spam/opt-in.

type fakeSettingsGetter struct {
	snap *groupsettings.Snapshot
	err  error
}

func (f fakeSettingsGetter) Get(context.Context, int64) (*groupsettings.Snapshot, error) {
	return f.snap, f.err
}

func TestResolveSnapshot_UnknownFailsClosed(t *testing.T) {
	a := &Analyzer{settings: fakeSettingsGetter{err: errors.New("mongo down")}, settingsRequired: true, log: logger.Nop()}
	snap, known := a.resolveSnapshot(context.Background(), -100123)
	if known {
		t.Fatal("settings error reported as known")
	}
	if snap.Settings.AntiSpamEnabled {
		t.Error("unknown snapshot has AntiSpamEnabled=true — punitive default")
	}

	a = &Analyzer{settingsRequired: true, log: logger.Nop()}
	if _, known := a.resolveSnapshot(context.Background(), -100123); known {
		t.Error("unwired settings in live constructor reported as known")
	}

	// NewWithStore test harness: no settings store by design, known defaults.
	a = NewWithStore(panicStructuralStore{})
	snap, known = a.resolveSnapshot(context.Background(), -100123)
	if !known || !snap.Settings.AntiSpamEnabled {
		t.Error("test-harness defaults broken")
	}
}

func TestAnalyzeWithSnapshot_AdminImmuneAndFilterOrigin(t *testing.T) {
	a := NewWithStore(panicStructuralStore{})
	settings := groupsettings.Settings{
		AntiSpamEnabled: true,
		Filters:         map[string]groupsettings.FilterEntry{"spamword": {}},
	}
	evt := models.TextEvent{ChatID: -100123, UserID: 555, MessageID: 42, Text: "spamword here"}

	adminSnap := &groupsettings.Snapshot{Settings: settings, Admins: []groupsettings.Admin{{UserID: 555}}}
	res, err := a.AnalyzeWithSnapshot(context.Background(), evt, adminSnap)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Actions) != 0 || len(res.Violations) != 0 {
		t.Errorf("admin got actions=%v violations=%v, want none", res.Actions, res.Violations)
	}

	res, err = a.AnalyzeWithSnapshot(context.Background(), evt, &groupsettings.Snapshot{Settings: settings})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Actions) != 1 {
		t.Fatalf("filter actions = %v, want 1 delete", res.Actions)
	}
	del := res.Actions[0]
	if del.Action != models.ActionDelete || del.UserID != 555 || del.RuleName != "filter" {
		t.Errorf("filter delete = %+v, want delete with UserID and RuleName=filter", del)
	}

	// Anti-spam off: no action, same as the live path.
	off := settings
	off.AntiSpamEnabled = false
	res, _ = a.AnalyzeWithSettings(context.Background(), evt, off)
	if len(res.Actions) != 0 {
		t.Errorf("anti-spam off produced %v, want none", res.Actions)
	}
}

func TestTabchiFanoutDecision_DestinationGate(t *testing.T) {
	base := groupsettings.Settings{AntiSpamEnabled: true, BlockTabchi: true}
	cases := []struct {
		name string
		snap *groupsettings.Snapshot
		err  error
		want string
	}{
		{"ordinary", &groupsettings.Snapshot{Settings: base}, nil, "ban"},
		{"unknown", nil, errors.New("down"), ""},
		{"antispam off", &groupsettings.Snapshot{Settings: groupsettings.Settings{BlockTabchi: true}}, nil, ""},
		{"not opted in", &groupsettings.Snapshot{Settings: groupsettings.Settings{AntiSpamEnabled: true}}, nil, ""},
		{"vip in destination", &groupsettings.Snapshot{Settings: groupsettings.Settings{
			AntiSpamEnabled: true, BlockTabchi: true,
			VIPs: map[string]groupsettings.VIPEntry{"555": {}},
		}}, nil, ""},
		{"exempt in destination", &groupsettings.Snapshot{Settings: groupsettings.Settings{
			AntiSpamEnabled: true, BlockTabchi: true,
			Exemptions: map[string]groupsettings.ExemptionEntry{"555": {}},
		}}, nil, ""},
		{"admin in destination", &groupsettings.Snapshot{Settings: base, Admins: []groupsettings.Admin{{UserID: 555}}}, nil, ""},
		{"dry run", &groupsettings.Snapshot{Settings: groupsettings.Settings{
			AntiSpamEnabled: true, BlockTabchi: true, DryRunEnabled: true,
		}}, nil, "dry_run"},
	}
	for _, c := range cases {
		if got := tabchiFanoutDecision(c.snap, c.err, 555); got != c.want {
			t.Errorf("%s: decision = %q, want %q", c.name, got, c.want)
		}
	}
	// Expired admin in destination is not immune.
	past := time.Now().Add(-time.Hour)
	snap := &groupsettings.Snapshot{Settings: base, Admins: []groupsettings.Admin{{UserID: 555, ExpiresAt: &past}}}
	if got := tabchiFanoutDecision(snap, nil, 555); got != "ban" {
		t.Errorf("expired admin: decision = %q, want ban", got)
	}
}

// Degraded/default snapshot: immunity unknown, so neither the analysis
// path nor the tabchi fan-out produces a punitive action.
func TestDegradedSnapshot_UnknownSuppresses(t *testing.T) {
	a := NewWithStore(panicStructuralStore{})
	settings := groupsettings.Settings{
		AntiSpamEnabled: true, BlockTabchi: true,
		Filters: map[string]groupsettings.FilterEntry{"spamword": {}},
	}
	evt := models.TextEvent{ChatID: -100123, UserID: 555, MessageID: 42, Text: "spamword here"}
	degraded := &groupsettings.Snapshot{GroupID: -100123, Settings: settings, Degraded: true}
	res, err := a.AnalyzeWithSnapshot(context.Background(), evt, degraded)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Actions) != 0 || len(res.Violations) != 0 {
		t.Errorf("degraded snapshot produced actions=%v violations=%v, want none", res.Actions, res.Violations)
	}
	if got := tabchiFanoutDecision(degraded, nil, 555); got != "" {
		t.Errorf("degraded tabchi fan-out = %q, want skip", got)
	}
	if !snapshotImmune(degraded, 555) {
		t.Error("degraded snapshot must read as do-not-punish (unknown)")
	}
	if snapshotImmune(&groupsettings.Snapshot{GroupID: -100123, Settings: settings}, 555) {
		t.Error("ordinary user on a real snapshot must be not-immune")
	}
}

// Round-2 inspector fix: a degraded (or other-group) snapshot is the
// three-state gate's unknown — resolveSnapshot must not report it as
// known, and resolveSettings must not hand back its punitive defaults.
func TestResolveSnapshot_DegradedIsUnknown(t *testing.T) {
	degraded := &groupsettings.Snapshot{
		GroupID: -100123, Degraded: true,
		Settings: groupsettings.Settings{AntiSpamEnabled: true},
	}
	a := &Analyzer{settings: fakeSettingsGetter{snap: degraded}, settingsRequired: true, log: logger.Nop()}
	if _, known := a.resolveSnapshot(context.Background(), -100123); known {
		t.Error("degraded snapshot reported as known")
	}
	if a.resolveSettings(context.Background(), -100123).AntiSpamEnabled {
		t.Error("degraded defaults leaked through resolveSettings")
	}

	other := &groupsettings.Snapshot{GroupID: -999, Settings: groupsettings.Settings{AntiSpamEnabled: true}}
	a = &Analyzer{settings: fakeSettingsGetter{snap: other}, settingsRequired: true, log: logger.Nop()}
	if _, known := a.resolveSnapshot(context.Background(), -100123); known {
		t.Error("other-group snapshot reported as known")
	}

	real := &groupsettings.Snapshot{GroupID: -100123, Settings: groupsettings.Settings{AntiSpamEnabled: true}}
	a = &Analyzer{settings: fakeSettingsGetter{snap: real}, settingsRequired: true, log: logger.Nop()}
	if _, known := a.resolveSnapshot(context.Background(), -100123); !known {
		t.Error("real snapshot reported as unknown")
	}
}

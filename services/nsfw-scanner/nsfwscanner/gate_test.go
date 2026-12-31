package nsfwscanner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/publisher"
)

// gate_test.go is the fix-court package 3+8 regression for nsfw-scanner:
// media delete/mute/ban never targets VIP/exempt/admin/creator, unknown
// settings never become "enabled + default punishment", dry-run
// suppresses, and a scam/porn profile never builds an automatic
// ActionGlobalBan (court section 1.3).

func TestMediaGateOutcome(t *testing.T) {
	on := groupsettings.Settings{NSFWEnabled: true}
	cases := []struct {
		name  string
		snap  *groupsettings.Snapshot
		known bool
		want  string
	}{
		{"ordinary", &groupsettings.Snapshot{Settings: on}, true, ""},
		{"unknown", nil, false, "immunity_unknown"},
		{"disabled", &groupsettings.Snapshot{Settings: groupsettings.Settings{}}, true, "nsfw_disabled"},
		{"vip", &groupsettings.Snapshot{Settings: groupsettings.Settings{
			NSFWEnabled: true, VIPs: map[string]groupsettings.VIPEntry{"555": {}},
		}}, true, "immune"},
		{"exempt", &groupsettings.Snapshot{Settings: groupsettings.Settings{
			NSFWEnabled: true, Exemptions: map[string]groupsettings.ExemptionEntry{"555": {}},
		}}, true, "immune"},
		{"admin", &groupsettings.Snapshot{Settings: on, Admins: []groupsettings.Admin{{UserID: 555}}}, true, "immune"},
		{"creator", &groupsettings.Snapshot{Settings: on, Admins: []groupsettings.Admin{
			{UserID: 555, Permissions: groupsettings.FullPermissions},
		}}, true, "immune"},
		{"dry run", &groupsettings.Snapshot{Settings: groupsettings.Settings{
			NSFWEnabled: true, DryRunEnabled: true,
		}}, true, "dry_run"},
		{"degraded default unknown", &groupsettings.Snapshot{GroupID: -100123, Degraded: true,
			Settings: groupsettings.Settings{NSFWEnabled: true}}, true, "immunity_unknown"},
	}
	for _, c := range cases {
		if got := mediaGateOutcome(c.snap, c.known, 555); got != c.want {
			t.Errorf("%s: outcome = %q, want %q", c.name, got, c.want)
		}
	}
	past := time.Now().Add(-time.Hour)
	expired := &groupsettings.Snapshot{Settings: on, Admins: []groupsettings.Admin{{UserID: 555, ExpiresAt: &past}}}
	if got := mediaGateOutcome(expired, true, 555); got != "" {
		t.Errorf("expired admin: outcome = %q, want allowed", got)
	}
}

type fakeMsg struct {
	jetstream.Msg
	data  []byte
	acked bool
}

func (m *fakeMsg) Data() []byte         { return m.data }
func (m *fakeMsg) Ack() error           { m.acked = true; return nil }
func (m *fakeMsg) Nak() error           { return nil }
func (m *fakeMsg) Term() error          { return nil }
func (m *fakeMsg) Headers() nats.Header { return nil }

// A confirmed scam profile records evidence only: zero ActionGlobalBan
// (and zero punitive actions at all) are published.
func TestHandleProfile_ScamNeverGlobalBans(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(profileCheckResponse{
			IsScam: true, Confidence: 0.97, Reason: "investment scam",
		})
	}))
	defer srv.Close()

	js := &fakeJetStream{}
	s := &Scanner{
		pub:        publisher.New(js, time.Second, logger.Nop()),
		log:        logger.Nop(),
		profileURL: srv.URL,
		httpClient: srv.Client(),
	}
	evt := models.ProfileScanEvent{UserID: 555, Username: "scammer", FirstName: "crypto profit 18+"}
	data, _ := json.Marshal(evt)
	msg := &fakeMsg{data: data}
	s.handleProfile(context.Background(), msg)

	if !msg.acked {
		t.Error("profile message not acked")
	}
	for _, m := range js.snapshot() {
		var req models.ActionRequest
		if err := json.Unmarshal(m.data, &req); err == nil && req.Action == models.ActionGlobalBan {
			t.Fatalf("automatic ActionGlobalBan published on %s: %+v", m.subject, req)
		}
		if m.subject != models.SubjectViolationEvidenceRecorded {
			t.Errorf("unexpected publish on %s, want evidence only", m.subject)
		}
	}
	ev := findEvidencePublish(t, js.snapshot())
	if ev.ViolationType != "scam_profile" {
		t.Errorf("evidence type = %q, want scam_profile", ev.ViolationType)
	}
}

type fakeSettingsGetter struct {
	snap *groupsettings.Snapshot
	err  error
}

func (f fakeSettingsGetter) Get(context.Context, int64) (*groupsettings.Snapshot, error) {
	return f.snap, f.err
}

// Round-2 inspector fix: a degraded (or other-group) snapshot is the
// three-state gate's unknown — resolveSnapshot must not report it as
// known (mediaGateOutcome already suppressed it; the flag now agrees).
func TestResolveSnapshot_DegradedIsUnknown(t *testing.T) {
	degraded := &groupsettings.Snapshot{
		GroupID: -100123, Degraded: true,
		Settings: groupsettings.Settings{NSFWEnabled: true},
	}
	s := &Scanner{settings: fakeSettingsGetter{snap: degraded}, log: logger.Nop()}
	snap, known := s.resolveSnapshot(context.Background(), -100123)
	if known {
		t.Error("degraded snapshot reported as known")
	}
	if got := mediaGateOutcome(snap, known, 555); got != "immunity_unknown" {
		t.Errorf("media gate outcome = %q, want immunity_unknown", got)
	}

	other := &groupsettings.Snapshot{GroupID: -999, Settings: groupsettings.Settings{NSFWEnabled: true}}
	s = &Scanner{settings: fakeSettingsGetter{snap: other}, log: logger.Nop()}
	if _, known := s.resolveSnapshot(context.Background(), -100123); known {
		t.Error("other-group snapshot reported as known")
	}

	real := &groupsettings.Snapshot{GroupID: -100123, Settings: groupsettings.Settings{NSFWEnabled: true}}
	s = &Scanner{settings: fakeSettingsGetter{snap: real}, log: logger.Nop()}
	if _, known := s.resolveSnapshot(context.Background(), -100123); !known {
		t.Error("real snapshot reported as unknown")
	}
}

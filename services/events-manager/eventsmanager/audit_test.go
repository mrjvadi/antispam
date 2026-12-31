package eventsmanager

import (
	"context"
	"errors"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// Round-2 inspector fix: the six chat-action audit writes
// (unknown_bot_joined, kicked, bot_added, bot_removed,
// promoted/demoted, restricted) must not swallow a WriteAuditLog
// error or fake a recorded event.
func TestWriteAuditEvent_FailureIsNotSwallowed(t *testing.T) {
	boom := errors.New("postgres down")
	for _, action := range []string{
		"unknown_bot_joined", "kicked", "bot_added", "bot_removed",
		"promoted", "demoted", "restricted",
	} {
		m := &Manager{
			log: logger.Nop(),
			auditWrite: func(context.Context, pgstore.AuditEntry) error {
				return boom
			},
		}
		err := m.writeAuditEvent(context.Background(), pgstore.AuditEntry{
			GroupID: -1001, TargetID: 42, Action: action,
		})
		if !errors.Is(err, boom) {
			t.Errorf("%s: err = %v, want the audit write error surfaced", action, err)
		}
	}

	// No store wired at all is an error, never a silent success.
	m := &Manager{log: logger.Nop()}
	if err := m.writeAuditEvent(context.Background(), pgstore.AuditEntry{Action: "kicked"}); err == nil {
		t.Error("unwired audit store reported success")
	}

	// Success passes the entry through unchanged and returns nil.
	var got pgstore.AuditEntry
	m = &Manager{
		log: logger.Nop(),
		auditWrite: func(_ context.Context, e pgstore.AuditEntry) error {
			got = e
			return nil
		},
	}
	want := pgstore.AuditEntry{GroupID: -1001, TargetID: 42, ActorID: 7, Action: "bot_added"}
	if err := m.writeAuditEvent(context.Background(), want); err != nil {
		t.Fatalf("successful audit write returned %v", err)
	}
	if got.GroupID != want.GroupID || got.TargetID != want.TargetID ||
		got.ActorID != want.ActorID || got.Action != want.Action {
		t.Errorf("entry = %+v, want %+v", got, want)
	}
}

package natsclient

import "testing"

// TestMaxRawUpdatePayloadBytes_StaysBelowMaxMsgSize guards plan 012 §12
// Phase B item 3's whole point: gateway/poller's raw-update cap must never
// be raised to (or above) the JetStream stream's own MaxMsgSize, or
// "accepted by gateway" would stop meaning "publishable to NATS."
func TestMaxRawUpdatePayloadBytes_StaysBelowMaxMsgSize(t *testing.T) {
	if MaxRawUpdatePayloadBytes >= MaxMsgSize {
		t.Fatalf("MaxRawUpdatePayloadBytes (%d) must stay below MaxMsgSize (%d)", MaxRawUpdatePayloadBytes, MaxMsgSize)
	}
	if MaxRawUpdatePayloadBytes <= 0 {
		t.Fatalf("MaxRawUpdatePayloadBytes must be positive, got %d", MaxRawUpdatePayloadBytes)
	}
}

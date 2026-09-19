package gateway_test

import (
	"testing"

	"github.com/mrjvadi/antispamV2/services/gateway/gateway"
)

func TestProbeUpdate(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantGroupID int64
		wantBypass  bool
		wantOK      bool
	}{
		{
			name:        "normal message",
			body:        `{"update_id":1,"message":{"chat":{"id":-100123}}}`,
			wantGroupID: -100123, wantBypass: false, wantOK: true,
		},
		{
			name:        "edited message",
			body:        `{"update_id":2,"edited_message":{"chat":{"id":-100456}}}`,
			wantGroupID: -100456, wantBypass: false, wantOK: true,
		},
		{
			name:        "bot's own membership change bypasses",
			body:        `{"update_id":3,"my_chat_member":{"chat":{"id":-100789}}}`,
			wantGroupID: -100789, wantBypass: true, wantOK: true,
		},
		{
			name:        "another user's promotion bypasses",
			body:        `{"update_id":4,"chat_member":{"chat":{"id":-100999}}}`,
			wantGroupID: -100999, wantBypass: true, wantOK: true,
		},
		{
			name:        "callback query",
			body:        `{"update_id":5,"callback_query":{"message":{"chat":{"id":-100111}}}}`,
			wantGroupID: -100111, wantBypass: false, wantOK: true,
		},
		{
			name:   "unrecognized shape lets through",
			body:   `{"update_id":6,"inline_query":{}}`,
			wantOK: false,
		},
		{
			name:   "malformed JSON lets through",
			body:   `not json`,
			wantOK: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			groupID, bypass, ok := gateway.ProbeUpdate([]byte(tt.body))
			if ok != tt.wantOK {
				t.Fatalf("ok: got %v, want %v", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if groupID != tt.wantGroupID {
				t.Errorf("groupID: got %d, want %d", groupID, tt.wantGroupID)
			}
			if bypass != tt.wantBypass {
				t.Errorf("bypass: got %v, want %v", bypass, tt.wantBypass)
			}
		})
	}
}

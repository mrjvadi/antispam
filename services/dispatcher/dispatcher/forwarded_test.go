package dispatcher

import (
	"encoding/json"
	"testing"
)

func TestNeedsForwardMetadataAnalysis(t *testing.T) {
	origin := json.RawMessage(`{"type":"channel","chat":{"id":-1001},"message_id":7,"date":1}`)

	cases := []struct {
		name string
		msg  *rawMessage
		want bool
	}{
		{name: "forwarded media without caption", msg: &rawMessage{ForwardOrigin: &origin}, want: true},
		{name: "legacy forwarded media without caption", msg: &rawMessage{ForwardDate: 1}, want: true},
		{name: "forwarded text uses ordinary text route", msg: &rawMessage{ForwardOrigin: &origin, Text: "hello"}, want: false},
		{name: "forwarded caption uses ordinary caption route", msg: &rawMessage{ForwardOrigin: &origin, Caption: "hello"}, want: false},
		{name: "ordinary media", msg: &rawMessage{}, want: false},
		{name: "nil", msg: nil, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := needsForwardMetadataAnalysis(tc.msg); got != tc.want {
				t.Fatalf("needsForwardMetadataAnalysis() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRawMessageDetectsModernAndLegacyForwardMetadata(t *testing.T) {
	for _, fixture := range []string{
		`{"message_id":1,"forward_origin":{"type":"hidden_user","sender_user_name":"x","date":1}}`,
		`{"message_id":1,"forward_date":1}`,
	} {
		var msg rawMessage
		if err := json.Unmarshal([]byte(fixture), &msg); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !msg.isForwarded() {
			t.Fatalf("isForwarded() = false for %s", fixture)
		}
	}
}

func TestForwardedTextCannotExecuteAsLocalCommand(t *testing.T) {
	origin := json.RawMessage(`{"type":"hidden_user","sender_user_name":"x","date":1}`)
	if commandMayExecute(&rawMessage{Text: "/warn", ForwardOrigin: &origin}) {
		t.Fatal("forwarded /warn was allowed to execute as a local command")
	}
	if !commandMayExecute(&rawMessage{Text: "/warn"}) {
		t.Fatal("ordinary /warn was incorrectly blocked")
	}
}

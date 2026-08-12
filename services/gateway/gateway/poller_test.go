package gateway

import "testing"

// TestAllowedUpdates_DefaultUnchanged covers plan 028: an unset
// GATEWAY_ALLOWED_UPDATES must reproduce today's exact poller behavior
// byte-for-byte — no operator action means no behavior change.
func TestAllowedUpdates_DefaultUnchanged(t *testing.T) {
	got, err := allowedUpdates()
	if err != nil {
		t.Fatalf("allowedUpdates: %v", err)
	}
	want := `["message","edited_message","callback_query","my_chat_member","chat_member"]`
	if got != want {
		t.Errorf("allowedUpdates() = %q, want %q (today's exact default)", got, want)
	}
}

func TestAllowedUpdates_ConfiguredValueIsUsedVerbatim(t *testing.T) {
	t.Setenv("GATEWAY_ALLOWED_UPDATES", `["message","chat_join_request"]`)
	got, err := allowedUpdates()
	if err != nil {
		t.Fatalf("allowedUpdates: %v", err)
	}
	want := `["message","chat_join_request"]`
	if got != want {
		t.Errorf("allowedUpdates() = %q, want %q", got, want)
	}
}

func TestAllowedUpdates_MalformedValueFailsFast(t *testing.T) {
	cases := []string{
		`not json at all`,
		`{"not":"an array"}`,
		`["message", 42]`, // array, but not all strings
	}
	// Note: an empty string is deliberately not a case here —
	// sharedcfg.Env treats "" as "unset" and falls back to the default
	// (see shared/config's own Env implementation), so it's not actually
	// a malformed-value scenario, just another way of getting the default.
	for _, v := range cases {
		t.Run(v, func(t *testing.T) {
			t.Setenv("GATEWAY_ALLOWED_UPDATES", v)
			if _, err := allowedUpdates(); err == nil {
				t.Errorf("allowedUpdates() with GATEWAY_ALLOWED_UPDATES=%q: expected an error, got none", v)
			}
		})
	}
}

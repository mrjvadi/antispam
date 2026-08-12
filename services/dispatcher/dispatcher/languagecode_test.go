package dispatcher

import (
	"encoding/json"
	"testing"
)

// languagecode_test.go covers plan 044 (Plan 013 Phase C, sub-step 1):
// rawUser.LanguageCode — the raw IETF BCP 47 signal Plan 013 §8.1's future
// locale resolver will consume. This test is the actual risk surface for
// this change (a JSON-tag typo would silently drop the field); the struct
// literals that copy it into CommandEvent/PanelCallbackEvent (dispatcher.go)
// aren't independently testable without a mockable *publisher.Publisher —
// see observedevent_test.go's own note on that constraint.

func TestRawUser_UnmarshalsLanguageCode(t *testing.T) {
	var u rawUser
	if err := json.Unmarshal([]byte(`{"id":999,"first_name":"Test","language_code":"fa"}`), &u); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if u.LanguageCode != "fa" {
		t.Errorf("LanguageCode = %q, want fa", u.LanguageCode)
	}
}

func TestRawUser_LanguageCodeOmittedWhenAbsent(t *testing.T) {
	var u rawUser
	if err := json.Unmarshal([]byte(`{"id":999,"first_name":"Test"}`), &u); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if u.LanguageCode != "" {
		t.Errorf("LanguageCode = %q, want empty when Telegram doesn't report it", u.LanguageCode)
	}
}

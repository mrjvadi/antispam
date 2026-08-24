package cmdhandler

import "testing"

func TestResolveLockCommandRequiresExplicitObject(t *testing.T) {
	tests := []struct {
		name          string
		args          string
		wantKey       string
		wantGroupWide bool
		wantOK        bool
	}{
		{name: "bare lock is rejected", args: ""},
		{name: "group", args: "گروه", wantGroupWide: true, wantOK: true},
		{name: "all", args: "همه", wantGroupWide: true, wantOK: true},
		{name: "inline", args: "اینلاین", wantKey: "inline", wantOK: true},
		{name: "hashtag", args: "هشتگ", wantKey: "hashtag", wantOK: true},
		{name: "unknown", args: "ناشناخته"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			toggle, groupWide, ok := resolveLockCommand(tt.args)
			if ok != tt.wantOK || groupWide != tt.wantGroupWide {
				t.Fatalf("resolveLockCommand(%q) = (_, %v, %v), want (_, %v, %v)",
					tt.args, groupWide, ok, tt.wantGroupWide, tt.wantOK)
			}
			gotKey := ""
			if toggle != nil {
				gotKey = toggle.Key
			}
			if gotKey != tt.wantKey {
				t.Fatalf("resolveLockCommand(%q) toggle = %q, want %q", tt.args, gotKey, tt.wantKey)
			}
		})
	}
}

package cmdhandler

import "testing"

func TestParseGlobalTargetArgs(t *testing.T) {
	tests := []struct {
		args     string
		wantID   int64
		wantRest string
		wantOK   bool
	}{
		{"123456", 123456, "", true},
		{"123456 spammer", 123456, "spammer", true},
		{"123456 multi word reason", 123456, "multi word reason", true},
		{"  123456  reason", 123456, "reason", true},
		{"", 0, "", false},
		{"notanumber", 0, "", false},
		{"notanumber reason", 0, "", false},
		{"-5", 0, "", false},
		{"0", 0, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			gotID, gotRest, gotOK := parseGlobalTargetArgs(tt.args)
			if gotOK != tt.wantOK {
				t.Fatalf("ok = %v, want %v", gotOK, tt.wantOK)
			}
			if !tt.wantOK {
				return
			}
			if gotID != tt.wantID || gotRest != tt.wantRest {
				t.Fatalf("parseGlobalTargetArgs(%q) = (%d, %q), want (%d, %q)", tt.args, gotID, gotRest, tt.wantID, tt.wantRest)
			}
		})
	}
}

package parser_test

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/parser"
)

// banArgs mirrors config/commands/moderation/ban.yaml's own arguments
// list exactly, so these tests exercise the same spec shape the pilot
// command actually declares.
var banArgs = []parser.ArgSpec{
	{Name: "duration", Type: parser.ArgDuration, Required: false},
	{Name: "reason", Type: parser.ArgText, Required: false, ConsumeRest: true},
}

func TestParse_DurationAndReason(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		wantDur  string
		wantReas string
	}{
		{"empty", "", "", ""},
		{"duration only compact", "2h", "2h", ""},
		{"duration only two tokens", "3 ساعت", "3 ساعت", ""},
		{"reason only", "spamming a lot", "", "spamming a lot"},
		{"duration then reason", "2h spamming a lot", "2h", "spamming a lot"},
		{"reason then duration (order independent)", "spamming a lot 2h", "2h", "spamming a lot"},
		{"bare number is a duration (minutes)", "5 spam", "5", "spam"},
		// Digits are normalized to ASCII across the whole raw string up
		// front (commands.NormalizeDecimalDigits), same as every other
		// digit-accepting parser in this codebase — "۲h" and "2h" parse
		// identically, and the value stored is always the ASCII form.
		{"persian digits", "۲h رفتار بد", "2h", "رفتار بد"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			values, err := parser.Parse(banArgs, tt.raw)
			if err != nil {
				t.Fatalf("Parse(%q) error = %v", tt.raw, err)
			}
			if got := values["duration"]; got != tt.wantDur {
				t.Errorf("Parse(%q) duration = %q, want %q", tt.raw, got, tt.wantDur)
			}
			if got := values["reason"]; got != tt.wantReas {
				t.Errorf("Parse(%q) reason = %q, want %q", tt.raw, got, tt.wantReas)
			}
		})
	}
}

func TestParse_OptionalArgsOmittedWhenAbsent(t *testing.T) {
	values, err := parser.Parse(banArgs, "")
	if err != nil {
		t.Fatalf("Parse(\"\") error = %v", err)
	}
	if _, ok := values["duration"]; ok {
		t.Errorf("duration should be absent from Values, got %q", values["duration"])
	}
	if _, ok := values["reason"]; ok {
		t.Errorf("reason should be absent from Values, got %q", values["reason"])
	}
}

func TestParse_RequiredArgumentMissingErrors(t *testing.T) {
	specs := []parser.ArgSpec{{Name: "duration", Type: parser.ArgDuration, Required: true}}
	if _, err := parser.Parse(specs, "no duration here"); err == nil {
		t.Fatal("expected an error for a missing required duration argument, got nil")
	}
}

func TestParse_ConsumeRestMustBeLast(t *testing.T) {
	specs := []parser.ArgSpec{
		{Name: "reason", Type: parser.ArgText, ConsumeRest: true},
		{Name: "duration", Type: parser.ArgDuration},
	}
	if _, err := parser.Parse(specs, "anything"); err == nil {
		t.Fatal("expected an error when consume_rest is not the last argument")
	}
}

func TestDurationSeconds(t *testing.T) {
	tests := []struct {
		raw  string
		want int
	}{
		{"", 0},
		{"5", 300},
		{"2h", 7200},
		{"1d", 86400},
		{"1روز", 86400},
	}
	for _, tt := range tests {
		if got := parser.DurationSeconds(tt.raw); got != tt.want {
			t.Errorf("DurationSeconds(%q) = %d, want %d", tt.raw, got, tt.want)
		}
	}
}

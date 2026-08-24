package commands

import "testing"

func TestNormalizeDecimalDigitsCoversUnicodeDecimalScripts(t *testing.T) {
	tests := map[string]string{
		"Persian":      "۱۲۳۴۵۶۷۸۹۰",
		"ArabicIndic":  "١٢٣٤٥٦٧٨٩٠",
		"Devanagari":   "१२३४५६७८९०",
		"Bengali":      "১২৩৪৫৬৭৮৯০",
		"Thai":         "๑๒๓๔๕๖๗๘๙๐",
		"FullWidth":    "１２３４５６７８９０",
		"Mathematical": "𝟙𝟚𝟛𝟜𝟝𝟞𝟟𝟠𝟡𝟘",
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			if got := NormalizeDecimalDigits(input); got != "1234567890" {
				t.Fatalf("NormalizeDecimalDigits(%q) = %q", input, got)
			}
		})
	}
}

func TestNormalizeDecimalDigitsLeavesNonDigitsUntouched(t *testing.T) {
	input := "سکوت ۵ h — mute ५ d"
	if got := NormalizeDecimalDigits(input); got != "سکوت 5 h — mute 5 d" {
		t.Fatalf("got %q", got)
	}
}

func TestUnicodeNumberParsers(t *testing.T) {
	if got, err := Atoi("৪۲"); err != nil || got != 42 {
		t.Fatalf("Atoi = %d, %v", got, err)
	}
	if got, err := ParseInt("-١٠٠٤٢", 10, 64); err != nil || got != -10042 {
		t.Fatalf("ParseInt = %d, %v", got, err)
	}
}

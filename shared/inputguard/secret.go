package inputguard

import "regexp"

// SecretMatch is a detector finding — never the matched substring itself
// (plan 012 §8: "matched secret در log/audit/evidence نوشته نشود"), only
// its category and location so a caller can redact by span without ever
// needing to log or store the actual value.
type SecretMatch struct {
	Category string
	Start    int
	End      int
}

// secretPatterns are deterministic-format detectors (plan 012 §8.2) —
// bounded, anchored regexes only; RE2 has no catastrophic-backtracking
// exposure, but patterns still stay simple and length-bounded on
// principle. This is explicitly not a guarantee every secret shape is
// caught (plan 012 §2.2's own promise: "هیچ regex یا DLP detector تضمین
// نمی‌کند همهٔ secretها را تشخیص دهد") — it catches the common,
// unambiguous shapes.
var secretPatterns = []struct {
	category string
	re       *regexp.Regexp
}{
	{"telegram_bot_token", regexp.MustCompile(`\b\d{6,10}:[A-Za-z0-9_-]{35}\b`)},
	{"bearer_token", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._-]{16,256}\b`)},
	{"jwt_like", regexp.MustCompile(`\b[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)},
	{"private_key_marker", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{"url_userinfo", regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s/@]+:[^\s/@]+@`)},
}

// DetectSecrets scans s for known deterministic secret-like formats and
// returns their category/span only — callers use the span to redact from
// whatever view they're about to log/store, never to extract and persist
// the value itself. Scans the AnalysisText view (not canonical), since a
// canonicalized/case-folded token could stop matching an exact format.
func DetectSecrets(s string) []SecretMatch {
	var out []SecretMatch
	for _, p := range secretPatterns {
		for _, loc := range p.re.FindAllStringIndex(s, -1) {
			out = append(out, SecretMatch{Category: p.category, Start: loc[0], End: loc[1]})
		}
	}
	return out
}

// HasSecretLike is a convenience boolean wrapper — most callers only need
// to know whether to set FlagSecretLike, not the exact spans.
func HasSecretLike(s string) bool {
	for _, p := range secretPatterns {
		if p.re.MatchString(s) {
			return true
		}
	}
	return false
}

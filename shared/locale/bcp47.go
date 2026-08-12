package locale

import "strings"

// NormalizeBCP47 matches a raw IETF BCP 47 language tag (Telegram's
// User.language_code, e.g. "en-US", "fa-IR", "EN") against this instance's
// currently loaded catalogs (Plan 013 §8.1/§8.2), trying progressively
// shorter prefixes: the full lowercased tag first (so a catalog keyed
// exactly "pt-BR" — §8.2's own example of an internal code distinct from
// the ISO 639-1 "pt" used for command/profile registration — matches
// before falling back to the bare primary subtag), then just the primary
// language subtag before "-"/"_". Returns ("", false) when no prefix
// matches any loaded catalog — the caller decides what to fall back to,
// this function never guesses a default itself.
func NormalizeBCP47(raw string) (Lang, bool) {
	tag := strings.ToLower(strings.TrimSpace(raw))
	if tag == "" {
		return "", false
	}
	if IsKnownLang(Lang(tag)) {
		return Lang(tag), true
	}
	primary, _, found := strings.Cut(tag, "-")
	if !found {
		primary, _, _ = strings.Cut(tag, "_")
	}
	if primary != tag && primary != "" && IsKnownLang(Lang(primary)) {
		return Lang(primary), true
	}
	return "", false
}

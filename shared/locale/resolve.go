package locale

// ResolveUserUILocale implements Plan 013 §8.1's admin/private-UI
// precedence chain: an explicit user preference wins, then the sender's
// current Telegram language_code, then the last language_code this
// instance has previously seen for that user (only consulted when the
// current update omits one — Telegram's own recommended fallback order),
// then English — deliberately not DefaultLang(fa), matching §8.1's own
// "English fallback" wording for this chain specifically (distinct from
// GroupOutputLocale's fa-first installation default below).
//
// lastKnownLanguageCode is caller-supplied rather than looked up here —
// where that "last known" value is persisted (Redis? a per-user record?)
// is a separate storage decision for whoever wires this resolver into a
// real command-handler code path, not decided by this pure function.
func ResolveUserUILocale(explicitPreference, currentLanguageCode, lastKnownLanguageCode string) Lang {
	if lang, ok := NormalizeBCP47(explicitPreference); ok {
		return lang
	}
	// lastKnownLanguageCode is only consulted when the current update
	// genuinely omits language_code (empty string) — §8.1's own "فقط
	// وقتی current آن را حذف کرده" (only when the current update omits
	// it). A current value Telegram DID send, even one this instance has
	// no catalog for, is not an omission: it falls straight through to
	// English, not a possibly-stale last-known value.
	if currentLanguageCode != "" {
		if lang, ok := NormalizeBCP47(currentLanguageCode); ok {
			return lang
		}
		return En
	}
	if lang, ok := NormalizeBCP47(lastKnownLanguageCode); ok {
		return lang
	}
	return En
}

// ResolveGroupOutputLocale implements Plan 013 §8.1's public-group-output
// precedence chain: an explicit GroupOutputLocale (groupsettings.Settings
// .Language) wins, then the installation default (DefaultLang, fa — "برای
// سازگاری نصب‌های موجود"), then En as the ultimate safety fallback (only
// reachable if DefaultLang itself somehow isn't a loaded catalog, which
// doesn't happen in normal operation — defensive, not a live path today).
func ResolveGroupOutputLocale(explicitGroupSetting string) Lang {
	if lang, ok := NormalizeBCP47(explicitGroupSetting); ok {
		return lang
	}
	if IsKnownLang(DefaultLang) {
		return DefaultLang
	}
	return En
}

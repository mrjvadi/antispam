// Package profanity embeds per-language profanity/vulgar-word lists used
// by the Rule Engine's ProfanityRule (services/message-analyzer/msganalyzer/
// rules/checks.go). Found dormant 2026-08-13 — PROFANITY_LIST_PATH (the
// only way this rule was ever fed a word) defaulted to "" and was never set
// anywhere, so ProfanityRule.Applies (len(pctx.Profanity) > 0) was always
// false: this rule has never fired once in this project's history. Fixed
// by embedding real default lists directly in the binary (same reasoning
// as shared/locale's embedded catalog — a moderation feature shouldn't
// depend on an operator remembering to mount an external file), built
// per direct user request for real multi-language support: English is
// always active, plus whichever language the group has selected
// (Settings.Language). PROFANITY_LIST_PATH still works as an optional
// supplementary list layered on top of the "en" set, for an operator who
// wants to add more words without a code change.
package profanity

import (
	"bufio"
	"embed"
	"strings"
)

//go:embed *.txt
var files embed.FS

// Load parses every embedded <lang>.txt file into its own word set, keyed
// by the language code the filename encodes (e.g. "en.txt" -> "en").
// Malformed entries can't happen (these are checked-in files, not runtime
// input) so this has no error return — a missing/unreadable file just
// yields an empty set for that language, same fail-open posture the rest
// of this rule already has.
func Load() map[string]map[string]struct{} {
	out := map[string]map[string]struct{}{}
	entries, err := files.ReadDir(".")
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".txt") {
			continue
		}
		lang := strings.TrimSuffix(e.Name(), ".txt")
		f, err := files.Open(e.Name())
		if err != nil {
			continue
		}
		set := map[string]struct{}{}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			w := strings.TrimSpace(strings.ToLower(sc.Text()))
			if w != "" && !strings.HasPrefix(w, "#") {
				set[w] = struct{}{}
			}
		}
		f.Close()
		out[lang] = set
	}
	return out
}

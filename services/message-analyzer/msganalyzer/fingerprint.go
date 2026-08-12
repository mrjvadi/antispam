package msganalyzer

import (
	"hash/fnv"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// digitRunRe matches one or more consecutive digits — collapsed to a single
// placeholder so a spam campaign that only varies a phone number or amount
// still produces the same fingerprint (prog.md §33 "digit masking").
var digitRunRe = regexp.MustCompile(`\d+`)

// maskDigits replaces every run of digits in s with "0" — applied on top of
// analyzer.normalize's existing Unicode/whitespace normalization, right
// before hashing.
func maskDigits(s string) string {
	return digitRunRe.ReplaceAllString(s, "0")
}

// simHash64 computes a 64-bit SimHash (Charikar's algorithm) over the
// whitespace-split tokens of text: each token is hashed with FNV-1a, and
// each of the 64 bits votes +1/-1 weighted by whether that token's hash has
// the bit set; the final hash's bit i is 1 iff the accumulated vote for bit
// i is positive. Near-duplicate text produces a SimHash with a small
// Hamming distance from the original — the actual near-duplicate *search*
// (finding all hashes within some distance) is not implemented yet, see
// HashedEvent.SimHash's doc comment.
func simHash64(text string) uint64 {
	tokens := strings.Fields(text)
	if len(tokens) == 0 {
		return 0
	}

	var votes [64]int
	for _, tok := range tokens {
		h := fnv.New64a()
		_, _ = h.Write([]byte(tok))
		v := h.Sum64()
		for i := 0; i < 64; i++ {
			if v&(1<<uint(i)) != 0 {
				votes[i]++
			} else {
				votes[i]--
			}
		}
	}

	var out uint64
	for i := 0; i < 64; i++ {
		if votes[i] > 0 {
			out |= 1 << uint(i)
		}
	}
	return out
}

// simHashHex renders a SimHash as a fixed-width hex string, suitable for
// storing on HashedEvent.SimHash and for an exact-match Redis lookup.
func simHashHex(text string) string {
	return strconv.FormatUint(simHash64(text), 16)
}

// domainSignature returns every unique hostname in text, sorted and
// joined — a stable signature for cross-group domain matching regardless
// of the surrounding message wording. Empty when text has no links.
func domainSignature(domains []string) string {
	if len(domains) == 0 {
		return ""
	}
	sorted := make([]string, len(domains))
	copy(sorted, domains)
	sort.Strings(sorted)
	return strings.Join(sorted, ",")
}

// ── Exported helpers for testing ──────────────────────────────────────────────

func MaskDigits(s string) string              { return maskDigits(s) }
func SimHash64(text string) uint64            { return simHash64(text) }
func SimHashHex(text string) string           { return simHashHex(text) }
func DomainSignature(domains []string) string { return domainSignature(domains) }

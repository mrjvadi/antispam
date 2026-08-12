package locale

import "time"

// LanguageStatus is a locale's own rollout/review state — §8.3's exact 6
// values. Only StatusActive may ever be loaded into the live catalog
// (IsLoadable) — a locale with real translations that hasn't cleared
// review yet must never silently go live.
type LanguageStatus string

const (
	StatusDraft        LanguageStatus = "draft"
	StatusMachineDraft LanguageStatus = "machine_draft"
	StatusHumanReview  LanguageStatus = "human_review"
	StatusReviewed     LanguageStatus = "reviewed"
	StatusActive       LanguageStatus = "active"
	StatusRetired      LanguageStatus = "retired"
)

// ManifestEntry is one locale's metadata record (Plan 013 §8.3) — separate
// from whether its catalog is actually loaded (IsKnownLang): this
// describes a locale's rollout state, not the catalog content itself.
type ManifestEntry struct {
	Code           Lang
	NativeName     string
	Direction      string // "rtl" | "ltr"
	Fallback       []Lang
	Status         LanguageStatus
	CatalogVersion int
	// ReviewedBy/ReviewedAt are empty/zero until a real native-reviewer
	// sign-off has happened for this locale — never fabricated.
	ReviewedBy string
	ReviewedAt time.Time
}

// IsLoadable implements §8.3's own explicit activation rule verbatim:
// "فقط active load شود" (only active loads) — a locale in any other
// status (however far along its translation/review actually is) must
// never be loaded into the live catalog.
func (e ManifestEntry) IsLoadable() bool {
	return e.Status == StatusActive
}

// DefaultManifest is this project's actual current locale rollout state:
// the Foundation wave (§8.2) — fa/en, both fully built and already
// serving production traffic, so both StatusActive. ReviewedBy/ReviewedAt
// are left empty/zero for both: no formal §8.4 native-reviewer workflow
// has actually happened for either language (both were built organically
// over this project's development), so claiming reviewer attribution here
// would be fabricated metadata — worse than admitting the gap.
// CatalogVersion starts at 1 for both since no versioning scheme existed
// before this manifest's own introduction.
func DefaultManifest() []ManifestEntry {
	return []ManifestEntry{
		{
			Code:           Fa,
			NativeName:     "فارسی",
			Direction:      "rtl",
			Fallback:       []Lang{En},
			Status:         StatusActive,
			CatalogVersion: 1,
		},
		{
			Code:           En,
			NativeName:     "English",
			Direction:      "ltr",
			Fallback:       []Lang{Fa},
			Status:         StatusActive,
			CatalogVersion: 1,
		},
	}
}

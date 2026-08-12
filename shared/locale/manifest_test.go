package locale

import "testing"

func TestManifestEntry_IsLoadable(t *testing.T) {
	cases := []struct {
		status LanguageStatus
		want   bool
	}{
		{StatusDraft, false},
		{StatusMachineDraft, false},
		{StatusHumanReview, false},
		{StatusReviewed, false},
		{StatusActive, true},
		{StatusRetired, false},
	}
	for _, c := range cases {
		t.Run(string(c.status), func(t *testing.T) {
			e := ManifestEntry{Code: Fa, Status: c.status}
			if got := e.IsLoadable(); got != c.want {
				t.Errorf("IsLoadable(status=%q) = %v, want %v", c.status, got, c.want)
			}
		})
	}
}

func TestDefaultManifest_BothFoundationLocalesAreActive(t *testing.T) {
	manifest := DefaultManifest()
	if len(manifest) != 2 {
		t.Fatalf("got %d entries, want 2 (fa, en)", len(manifest))
	}
	for _, e := range manifest {
		if !e.IsLoadable() {
			t.Errorf("entry %q is not loadable (status=%q), want active", e.Code, e.Status)
		}
		if e.CatalogVersion != 1 {
			t.Errorf("entry %q CatalogVersion = %d, want 1", e.Code, e.CatalogVersion)
		}
	}
}

func TestDefaultManifest_NoFabricatedReviewerAttribution(t *testing.T) {
	// The actual honesty property this plan cares about: since no real
	// §8.4 native-review workflow has happened, ReviewedBy/ReviewedAt
	// must stay empty/zero rather than claiming a sign-off that never
	// occurred.
	for _, e := range DefaultManifest() {
		if e.ReviewedBy != "" {
			t.Errorf("entry %q has a fabricated ReviewedBy = %q, want empty", e.Code, e.ReviewedBy)
		}
		if !e.ReviewedAt.IsZero() {
			t.Errorf("entry %q has a fabricated ReviewedAt = %v, want zero", e.Code, e.ReviewedAt)
		}
	}
}

func TestDefaultManifest_FallbackChainsAreMutual(t *testing.T) {
	manifest := DefaultManifest()
	byCode := map[Lang]ManifestEntry{}
	for _, e := range manifest {
		byCode[e.Code] = e
	}
	fa, en := byCode[Fa], byCode[En]
	if len(fa.Fallback) != 1 || fa.Fallback[0] != En {
		t.Errorf("fa.Fallback = %v, want [en]", fa.Fallback)
	}
	if len(en.Fallback) != 1 || en.Fallback[0] != Fa {
		t.Errorf("en.Fallback = %v, want [fa]", en.Fallback)
	}
}

func TestDefaultManifest_DirectionsAreCorrect(t *testing.T) {
	for _, e := range DefaultManifest() {
		switch e.Code {
		case Fa:
			if e.Direction != "rtl" {
				t.Errorf("fa.Direction = %q, want rtl", e.Direction)
			}
		case En:
			if e.Direction != "ltr" {
				t.Errorf("en.Direction = %q, want ltr", e.Direction)
			}
		}
	}
}

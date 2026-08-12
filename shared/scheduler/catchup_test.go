package scheduler

import (
	"testing"
	"time"
)

func TestShouldSkipStale(t *testing.T) {
	now := time.Now()
	staleAfter := 10 * time.Minute

	cases := []struct {
		name  string
		entry catchUpEntry
		dueAt time.Time
		want  bool
	}{
		{
			name:  "FireLate policy never skips, no matter how late",
			entry: catchUpEntry{policy: FireLate, staleAfter: staleAfter},
			dueAt: now.Add(-24 * time.Hour),
			want:  false,
		},
		{
			name:  "SkipIfStale, well within window: runs",
			entry: catchUpEntry{policy: SkipIfStale, staleAfter: staleAfter},
			dueAt: now.Add(-1 * time.Minute),
			want:  false,
		},
		{
			name:  "SkipIfStale, exactly at the boundary: runs (strictly greater-than, not >=)",
			entry: catchUpEntry{policy: SkipIfStale, staleAfter: staleAfter},
			dueAt: now.Add(-staleAfter),
			want:  false,
		},
		{
			name:  "SkipIfStale, one second past the boundary: skipped",
			entry: catchUpEntry{policy: SkipIfStale, staleAfter: staleAfter},
			dueAt: now.Add(-staleAfter - time.Second),
			want:  true,
		},
		{
			name:  "SkipIfStale, far in the future due date (claimed early somehow): never skipped",
			entry: catchUpEntry{policy: SkipIfStale, staleAfter: staleAfter},
			dueAt: now.Add(time.Hour),
			want:  false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := shouldSkipStale(c.entry, c.dueAt, now)
			if got != c.want {
				t.Errorf("shouldSkipStale(%+v, dueAt=%v, now=%v) = %v, want %v", c.entry, c.dueAt, now, got, c.want)
			}
		})
	}
}

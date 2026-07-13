package dashboard

import (
	"slices"
	"testing"
)

func TestVerifiedPlacementCorrects(t *testing.T) {
	const sha = "abc"
	a, b, c := "https://a.example", "https://b.example", "https://c.example"

	v := newVerifiedPlacement()

	// No knowledge → /list is returned unchanged.
	if got := v.correctedServers(sha, []string{a, b}); !slices.Equal(got, []string{a, b}) {
		t.Fatalf("unknown sha: got %v", got)
	}

	// HEAD found it on c (which /list omitted) → appended after the /list order.
	v.record(sha, c, true)
	if got := v.correctedServers(sha, []string{a, b}); !slices.Equal(got, []string{a, b, c}) {
		t.Fatalf("under-report fix: got %v, want [a b c]", got)
	}

	// HEAD says b is gone (over-report) → dropped; a kept, c still added.
	v.record(sha, b, false)
	if got := v.correctedServers(sha, []string{a, b}); !slices.Equal(got, []string{a, c}) {
		t.Fatalf("over-report fix: got %v, want [a c]", got)
	}

	// recordProbe: reachable={a,b,c}, have={a} → a present, b & c absent.
	v.recordProbe(sha, []string{a}, []string{a, b, c})
	if got := v.correctedServers(sha, []string{a, b, c}); !slices.Equal(got, []string{a}) {
		t.Fatalf("probe overlay: got %v, want [a]", got)
	}

	// Trailing-slash normalization: a copy recorded with a slash matches the bare
	// /list URL and doesn't double-count.
	v2 := newVerifiedPlacement()
	v2.record(sha, a+"/", true)
	if got := v2.correctedServers(sha, []string{a}); !slices.Equal(got, []string{a}) {
		t.Fatalf("slash normalization: got %v, want [a]", got)
	}
}

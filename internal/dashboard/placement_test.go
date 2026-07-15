package dashboard

import (
	"slices"
	"testing"
)

func TestVerifiedPlacementCorrects(t *testing.T) {
	const sha = "abc"
	const pk = "alice"
	a, b, c := "https://a.example", "https://b.example", "https://c.example"

	v := newVerifiedPlacement()

	// No knowledge → /list is returned unchanged.
	if got := v.correctedServers(pk, sha, []string{a, b}); !slices.Equal(got, []string{a, b}) {
		t.Fatalf("unknown sha: got %v", got)
	}

	// HEAD found it on c (which /list omitted) → appended after the /list order.
	v.record(pk, sha, c, true)
	if got := v.correctedServers(pk, sha, []string{a, b}); !slices.Equal(got, []string{a, b, c}) {
		t.Fatalf("under-report fix: got %v, want [a b c]", got)
	}

	// HEAD says b is gone (over-report) → dropped; a kept, c still added.
	v.record(pk, sha, b, false)
	if got := v.correctedServers(pk, sha, []string{a, b}); !slices.Equal(got, []string{a, c}) {
		t.Fatalf("over-report fix: got %v, want [a c]", got)
	}

	// recordProbe: reachable={a,b,c}, have={a} → a present, b & c absent.
	v.recordProbe(pk, sha, []string{a}, []string{a, b, c})
	if got := v.correctedServers(pk, sha, []string{a, b, c}); !slices.Equal(got, []string{a}) {
		t.Fatalf("probe overlay: got %v, want [a]", got)
	}

	// Trailing-slash normalization: a copy recorded with a slash matches the bare
	// /list URL and doesn't double-count.
	v2 := newVerifiedPlacement()
	v2.record(pk, sha, a+"/", true)
	if got := v2.correctedServers(pk, sha, []string{a}); !slices.Equal(got, []string{a}) {
		t.Fatalf("slash normalization: got %v, want [a]", got)
	}
}

// The overlay is per-member: member A's HEAD truth must not alter member B's copy
// counts (they hold the same blob on different server sets).
func TestVerifiedPlacementPerMember(t *testing.T) {
	const sha = "shared"
	a, b := "https://a.example", "https://b.example"
	v := newVerifiedPlacement()

	// Alice's scrub records the blob present on her server A.
	v.record("alice", sha, a, true)

	// Bob holds it only on B; Alice's fact must NOT append A to Bob's view.
	if got := v.correctedServers("bob", sha, []string{b}); !slices.Equal(got, []string{b}) {
		t.Fatalf("cross-member bleed: bob's view = %v, want [b]", got)
	}
	// Alice still sees her own fact.
	if got := v.correctedServers("alice", sha, []string{a}); !slices.Equal(got, []string{a}) {
		t.Fatalf("alice's own view = %v, want [a]", got)
	}
	// forget is per-member: forgetting bob's leaves alice's intact.
	v.forget("bob", sha)
	if got := v.correctedServers("alice", sha, nil); !slices.Equal(got, []string{a}) {
		t.Fatalf("alice's fact wrongly dropped by bob's forget: %v", got)
	}
}

package peers

import (
	"path/filepath"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"
)

func TestNormalize(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"https://a.example", "https://a.example"},
		{"https://a.example/", "https://a.example"},
		{"a.example", "https://a.example"}, // bare host → https
		{"http://box.fips:8787", "http://box.fips:8787"},
		{"  https://a.example/x/ ", "https://a.example/x"},
		{"ftp://a.example", ""}, // wrong scheme
		{"", ""},
	} {
		if got := Normalize(tc.in); got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSeedPinnedAndUIPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "peers.json")
	seed := []Peer{{URL: "https://home.example/", Name: "home"}}

	s, err := Open(path, seed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(Peer{URL: "vps.example", Name: "vps"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(Peer{URL: "https://home.example"}); err != nil { // dup of pinned
		t.Fatal(err)
	}
	if got := len(s.List()); got != 2 {
		t.Fatalf("List len = %d, want 2 (pinned + 1 ui)", got)
	}
	if p := s.List()[0]; p.URL != "https://home.example" || !p.Pinned {
		t.Errorf("pinned peer = %+v", p)
	}

	// Can't remove a pinned peer (its key isn't in the UI set); can remove a UI peer.
	_ = s.Remove("https://home.example")
	if len(s.List()) != 2 {
		t.Error("pinned peer must not be removable")
	}
	_ = s.Remove("https://vps.example")
	if len(s.List()) != 1 {
		t.Error("UI peer should be removable")
	}

	// Reopen: UI removal persisted, pinned re-seeded from config.
	s.Add(Peer{URL: "keep.example"}) //nolint
	s2, err := Open(path, seed)
	if err != nil {
		t.Fatal(err)
	}
	urls := map[string]bool{}
	for _, p := range s2.List() {
		urls[p.URL] = true
	}
	if !urls["https://home.example"] || !urls["https://keep.example"] || urls["https://vps.example"] {
		t.Errorf("after reopen, unexpected set: %+v", s2.List())
	}
}

// A peer's node npub authorizes its backups (inbound), independent of the member
// list. Add merges an npub onto an existing URL peer, and an npub-only peer is a
// valid inbound-only entry keyed by its npub.
func TestAuthorizedPubkey(t *testing.T) {
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)

	s, err := Open("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.AuthorizedPubkey(pk) {
		t.Fatal("no peers yet, pubkey must not be authorized")
	}

	// Add a URL peer, then merge its node key onto the same entry.
	s.Add(Peer{URL: "https://box.example", Name: "box"}) //nolint
	if s.AuthorizedPubkey(pk) {
		t.Error("URL-only peer must not authorize any key")
	}
	s.Add(Peer{URL: "https://box.example", Npub: npub}) //nolint (merge)
	if len(s.List()) != 1 {
		t.Fatalf("merge should not create a second entry: %+v", s.List())
	}
	if !s.AuthorizedPubkey(pk) {
		t.Error("after attaching npub, the peer's key must be authorized")
	}

	// An inbound-only peer (npub, no URL) is keyed by its npub.
	pk2, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub2, _ := nip19.EncodePublicKey(pk2)
	s.Add(Peer{Npub: npub2, Name: "receiver-only"}) //nolint
	if !s.AuthorizedPubkey(pk2) || len(s.List()) != 2 {
		t.Errorf("inbound-only peer not stored/authorized: %+v", s.List())
	}
	// A bogus npub is rejected (not stored).
	if _, _ = s.Add(Peer{Npub: "npub1notreal"}); len(s.List()) != 2 {
		t.Error("invalid npub must not be stored")
	}
}

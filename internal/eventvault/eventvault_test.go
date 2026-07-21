package eventvault

import (
	"testing"

	"github.com/nbd-wtf/go-nostr"
)

func ev(owner string, kind int, dtag, id string, created nostr.Timestamp) *nostr.Event {
	return &nostr.Event{
		ID:        id,
		PubKey:    owner,
		Kind:      kind,
		CreatedAt: created,
		Tags:      nostr.Tags{nostr.Tag{"d", dtag}},
		Content:   "ciphertext",
	}
}

func TestPutNewestWins(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	owner := "aaaa"
	if err := s.Put(ev(owner, 30630, "node1", "v2", 200)); err != nil {
		t.Fatal(err)
	}
	// An older copy (e.g. re-fetched from a lagging relay) must not overwrite v2.
	if err := s.Put(ev(owner, 30630, "node1", "v1", 100)); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(owner, 30630, "node1")
	if err != nil || got == nil {
		t.Fatalf("get: %v %v", got, err)
	}
	if got.ID != "v2" {
		t.Errorf("older Put clobbered newer: got %s, want v2", got.ID)
	}
	// A newer copy (a tombstone / later edit) wins.
	if err := s.Put(ev(owner, 30630, "node1", "v3", 300)); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(owner, 30630, "node1"); got == nil || got.ID != "v3" {
		t.Errorf("newer Put should win: got %+v", got)
	}
}

func TestAllForAndOwners(t *testing.T) {
	s, _ := Open(":memory:")
	defer s.Close()

	s.Put(ev("alice", 30078, "hanami/drive-key", "k", 1))
	s.Put(ev("alice", 30630, "n1", "a", 1))
	s.Put(ev("alice", 30630, "n2", "b", 1))
	s.Put(ev("bob", 30630, "n1", "c", 1))

	nodes, err := s.AllFor("alice", 30630)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 {
		t.Errorf("AllFor(alice, nodes) = %d, want 2", len(nodes))
	}
	all, _ := s.AllFor("alice")
	if len(all) != 3 {
		t.Errorf("AllFor(alice) = %d, want 3 (key + 2 nodes)", len(all))
	}
	owners, _ := s.Owners()
	if len(owners) != 2 {
		t.Errorf("Owners() = %v, want alice+bob", owners)
	}
}

func TestPutRejectsUnsigned(t *testing.T) {
	s, _ := Open(":memory:")
	defer s.Close()
	if err := s.Put(&nostr.Event{Kind: 30630}); err == nil {
		t.Error("Put should reject an event with no owner/id")
	}
}

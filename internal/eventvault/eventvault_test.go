package eventvault

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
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
	if err := s.Put(ev(owner, 30630, "node1", "v2", 200), Local); err != nil {
		t.Fatal(err)
	}
	// An older copy (e.g. re-fetched from a lagging relay) must not overwrite v2.
	if err := s.Put(ev(owner, 30630, "node1", "v1", 100), Local); err != nil {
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
	if err := s.Put(ev(owner, 30630, "node1", "v3", 300), Local); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(owner, 30630, "node1"); got == nil || got.ID != "v3" {
		t.Errorf("newer Put should win: got %+v", got)
	}
}

func TestSourceScoping(t *testing.T) {
	s, _ := Open(":memory:")
	defer s.Close()

	// Same (owner,kind,dtag) from two sources are distinct rows.
	s.Put(ev("alice", 30630, "n1", "local", 5), Local)
	s.Put(ev("alice", 30630, "n1", "frompeer", 9), "peerNodeKey")

	// Get returns the LOCAL row, not the peer's copy.
	if got, _ := s.Get("alice", 30630, "n1"); got == nil || got.ID != "local" {
		t.Errorf("Get should return the local row, got %+v", got)
	}
	// AllFor scopes by source.
	if got, _ := s.AllFor("alice", Local); len(got) != 1 || got[0].ID != "local" {
		t.Errorf("AllFor(Local) = %+v, want [local]", got)
	}
	if got, _ := s.AllFor("alice", "peerNodeKey"); len(got) != 1 || got[0].ID != "frompeer" {
		t.Errorf("AllFor(peer) = %+v, want [frompeer]", got)
	}
	// A different peer sees nothing.
	if got, _ := s.AllFor("alice", "otherpeer"); len(got) != 0 {
		t.Errorf("AllFor(otherpeer) should be empty, got %+v", got)
	}
}

func TestAllForKindsAndOwners(t *testing.T) {
	s, _ := Open(":memory:")
	defer s.Close()

	s.Put(ev("alice", 30078, "hanami/drive-key", "k", 1), Local)
	s.Put(ev("alice", 30630, "n1", "a", 1), Local)
	s.Put(ev("alice", 30630, "n2", "b", 1), Local)
	s.Put(ev("bob", 30630, "n1", "c", 1), Local)
	s.Put(ev("carol", 30630, "n1", "d", 1), "peerX") // a peer's backup, not our own

	nodes, err := s.AllFor("alice", Local, 30630)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 {
		t.Errorf("AllFor(alice, Local, nodes) = %d, want 2", len(nodes))
	}
	all, _ := s.AllFor("alice", Local)
	if len(all) != 3 {
		t.Errorf("AllFor(alice, Local) = %d, want 3 (key + 2 nodes)", len(all))
	}
	// Owners lists only owners with OWN rows (carol is peer-sourced only).
	owners, _ := s.Owners()
	if len(owners) != 2 {
		t.Errorf("Owners() = %v, want alice+bob (not carol)", owners)
	}
}

func TestCount(t *testing.T) {
	s, _ := Open(":memory:")
	defer s.Close()
	s.Put(ev("alice", 30630, "n1", "a", 1), "peerX")
	s.Put(ev("alice", 30630, "n2", "b", 1), "peerX")
	s.Put(ev("bob", 30630, "n1", "c", 1), "peerY")
	if n, _ := s.Count("peerX"); n != 2 {
		t.Errorf("Count(peerX) = %d, want 2", n)
	}
	if n, _ := s.Count("peerY"); n != 1 {
		t.Errorf("Count(peerY) = %d, want 1", n)
	}
}

func TestPutManyNewestWins(t *testing.T) {
	s, _ := Open(":memory:")
	defer s.Close()
	s.Put(ev("alice", 30630, "n1", "new", 200), Local)
	// Batch includes an OLDER copy of n1 and a fresh n2.
	err := s.PutMany([]*nostr.Event{
		ev("alice", 30630, "n1", "old", 100),
		ev("alice", 30630, "n2", "fresh", 50),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get("alice", 30630, "n1"); got == nil || got.ID != "new" {
		t.Errorf("PutMany let an older copy win: %+v", got)
	}
	if got, _ := s.Get("alice", 30630, "n2"); got == nil || got.ID != "fresh" {
		t.Errorf("PutMany should have inserted n2: %+v", got)
	}
}

func TestPutRejectsUnsigned(t *testing.T) {
	s, _ := Open(":memory:")
	defer s.Close()
	if err := s.Put(&nostr.Event{Kind: 30630}, Local); err == nil {
		t.Error("Put should reject an event with no owner/id")
	}
}

// A vault written before peer replication added the `source` column must migrate in
// place on open, preserving its rows, not fail into a throwaway in-memory vault (which
// silently drops durability on upgrade, the drive index/keys stop being backed up).
// A corrupt on-disk vault must not permanently degrade durability: OpenResilient
// sidelines the unreadable file (kept for forensics) and rebuilds a fresh, working vault
// that relays/peers reseed, rather than the caller falling back to in-memory on every
// restart (a silent, self-perpetuating durability loss).
func TestOpenResilientRebuildsCorruptVault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "eventvault.db")

	// A healthy vault opens with rebuilt=false and no sideline.
	s, rebuilt, err := OpenResilient(path)
	if err != nil || rebuilt {
		t.Fatalf("healthy open: rebuilt=%v err=%v", rebuilt, err)
	}
	owner := "aaaa"
	if err := s.Put(ev(owner, 30630, "node1", "id1", 100), Local); err != nil {
		t.Fatal(err)
	}
	s.Close()

	// Corrupt the file (and drop any WAL sidecars) so SQLite can't open it.
	if err := os.WriteFile(path, []byte("this is not a sqlite database"), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Remove(path + "-wal")
	os.Remove(path + "-shm")

	// OpenResilient must sideline the corrupt file and rebuild a fresh, working vault.
	s2, rebuilt, err := OpenResilient(path)
	if err != nil {
		t.Fatalf("OpenResilient should rebuild a corrupt vault, got err: %v", err)
	}
	if !rebuilt {
		t.Fatal("OpenResilient should report rebuilt=true for a corrupt vault")
	}
	defer s2.Close()
	if got, _ := s2.AllFor(owner, Local, 30630); len(got) != 0 {
		t.Errorf("rebuilt vault should start empty, got %d rows", len(got))
	}
	if err := s2.Put(ev(owner, 30630, "node2", "id2", 200), Local); err != nil {
		t.Errorf("rebuilt vault should be writable: %v", err)
	}
	if sidelined, _ := filepath.Glob(path + ".corrupt.*"); len(sidelined) == 0 {
		t.Error("corrupt vault should have been sidelined (kept), not deleted")
	}
}

func TestOpenMigratesPreSourceSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "eventvault.db")

	// Build a vault on the pre-source schema (the shape shipped before peer backup).
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`CREATE TABLE events (
  owner TEXT NOT NULL, kind INTEGER NOT NULL, dtag TEXT NOT NULL DEFAULT '',
  id TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL DEFAULT 0, raw TEXT NOT NULL,
  PRIMARY KEY (owner, kind, dtag));
CREATE INDEX idx_events_owner ON events(owner);`); err != nil {
		t.Fatal(err)
	}
	owner := "daa4"
	node := ev(owner, 30630, "node1", "id1", 100)
	raw, _ := json.Marshal(node)
	if _, err := old.Exec(`INSERT INTO events (owner, kind, dtag, id, created_at, raw) VALUES (?, ?, ?, ?, ?, ?)`,
		node.PubKey, node.Kind, "node1", node.ID, int64(node.CreatedAt), string(raw)); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	// Opening with the current code must migrate the schema in place, not error.
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open must migrate a pre-source vault, got error: %v", err)
	}
	defer s.Close()

	// Pre-existing rows survive, readable as this instance's own (source Local).
	got, err := s.AllFor(owner, Local, 30630)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "id1" {
		t.Fatalf("migrated rows: want 1 (id1), got %d %+v", len(got), got)
	}
	// And the migrated store is writable under the new, source-aware schema.
	if err := s.Put(ev(owner, 30630, "node2", "id2", 200), Local); err != nil {
		t.Fatalf("Put after migration: %v", err)
	}
}

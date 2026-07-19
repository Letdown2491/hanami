package members_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/members"
)

func newNpub(t *testing.T) (pk, np string) {
	t.Helper()
	pk, _ = nostr.GetPublicKey(nostr.GeneratePrivateKey())
	np, _ = nip19.EncodePublicKey(pk)
	return
}

func TestOpenSeedsAndPersists(t *testing.T) {
	ownerPK, ownerNpub := newNpub(t)
	memberPK, memberNpub := newNpub(t)
	path := filepath.Join(t.TempDir(), "members.db")

	s, err := members.Open(path, ownerNpub, []string{memberNpub})
	if err != nil {
		t.Fatal(err)
	}
	if !s.IsMember(ownerPK) || !s.IsMember(memberPK) {
		t.Fatal("owner + seed member should both be members")
	}
	if !s.IsOwner(ownerPK) || s.IsOwner(memberPK) {
		t.Fatal("only the owner npub should be the owner")
	}
	if s.Count() != 2 {
		t.Errorf("count = %d, want 2", s.Count())
	}

	// Reopen with no seed: members.json is authoritative, both survive; the owner
	// is re-derived from config.
	s2, err := members.Open(path, ownerNpub, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !s2.IsMember(memberPK) {
		t.Error("member should survive a reopen")
	}
	if !s2.IsOwner(ownerPK) {
		t.Error("owner should be re-derived on reopen")
	}
}

func TestSetQuotaPersists(t *testing.T) {
	ownerPK, ownerNpub := newNpub(t)
	path := filepath.Join(t.TempDir(), "members.db")
	s, err := members.Open(path, ownerNpub, nil)
	if err != nil {
		t.Fatal(err)
	}
	addPK, addNpub := newNpub(t)
	if _, err := s.Add(addNpub, ""); err != nil {
		t.Fatal(err)
	}

	if s.Quota(addPK) != 0 {
		t.Errorf("default quota = %d, want 0 (unlimited)", s.Quota(addPK))
	}
	if err := s.SetQuota(addPK, 5<<30); err != nil {
		t.Fatal(err)
	}
	if s.Quota(addPK) != 5<<30 {
		t.Errorf("quota = %d, want %d", s.Quota(addPK), int64(5<<30))
	}
	// A negative quota clamps to 0 (unlimited).
	if err := s.SetQuota(addPK, -1); err != nil {
		t.Fatal(err)
	}
	if s.Quota(addPK) != 0 {
		t.Errorf("negative quota should clamp to 0, got %d", s.Quota(addPK))
	}

	// Quota survives a reopen.
	if err := s.SetQuota(addPK, 2<<30); err != nil {
		t.Fatal(err)
	}
	s2, _ := members.Open(path, ownerNpub, nil)
	if s2.Quota(addPK) != 2<<30 {
		t.Errorf("quota should persist across reopen, got %d", s2.Quota(addPK))
	}
	// Setting a quota on the owner is honored; unknown pubkey is a no-op (no panic).
	if err := s.SetQuota(ownerPK, 1<<30); err != nil {
		t.Fatal(err)
	}
	if err := s.SetQuota("deadbeef", 1<<30); err != nil {
		t.Fatal(err)
	}
	if s.Quota("deadbeef") != 0 {
		t.Error("unknown pubkey quota should read 0")
	}
}

func TestNamePersists(t *testing.T) {
	ownerPK, ownerNpub := newNpub(t)
	path := filepath.Join(t.TempDir(), "members.db")
	s, err := members.Open(path, ownerNpub, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = ownerPK
	addPK, addNpub := newNpub(t)

	// Name given at add-time is stored (and trimmed).
	if _, err := s.Add(addNpub, "  Alice  "); err != nil {
		t.Fatal(err)
	}
	byName := func(store *members.Store, pk string) string {
		for _, m := range store.List() {
			if m.Pubkey == pk {
				return m.Name
			}
		}
		return "<missing>"
	}
	if got := byName(s, addPK); got != "Alice" {
		t.Errorf("name at add = %q, want %q", got, "Alice")
	}

	// SetName updates it, and it survives a reopen (exercises the name column).
	if err := s.SetName(addPK, "Bob"); err != nil {
		t.Fatal(err)
	}
	s2, err := members.Open(path, ownerNpub, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := byName(s2, addPK); got != "Bob" {
		t.Errorf("name after reopen = %q, want %q", got, "Bob")
	}

	// Clearing works; unknown pubkey is a no-op (no panic).
	if err := s2.SetName(addPK, ""); err != nil {
		t.Fatal(err)
	}
	if got := byName(s2, addPK); got != "" {
		t.Errorf("cleared name = %q, want empty", got)
	}
	if err := s2.SetName("deadbeef", "x"); err != nil {
		t.Fatal(err)
	}
}

func TestAddRemoveOwnerProtected(t *testing.T) {
	ownerPK, ownerNpub := newNpub(t)
	path := filepath.Join(t.TempDir(), "members.db")
	s, err := members.Open(path, ownerNpub, nil)
	if err != nil {
		t.Fatal(err)
	}

	addPK, addNpub := newNpub(t)
	if _, err := s.Add(addNpub, ""); err != nil {
		t.Fatal(err)
	}
	if !s.IsMember(addPK) {
		t.Fatal("added npub should be a member")
	}
	if _, err := s.Add(addNpub, ""); err == nil {
		t.Error("adding a duplicate should error")
	}
	if _, err := s.Add("not-an-npub", ""); err == nil {
		t.Error("a malformed npub should error")
	}

	if err := s.Remove(ownerPK); err == nil {
		t.Error("removing the owner should error")
	}
	if !s.IsMember(ownerPK) {
		t.Error("owner must remain a member")
	}

	if err := s.Remove(addPK); err != nil {
		t.Fatal(err)
	}
	if s.IsMember(addPK) {
		t.Error("removed member should be gone")
	}
	// Removal persists across a reopen.
	s2, _ := members.Open(path, ownerNpub, nil)
	if s2.IsMember(addPK) {
		t.Error("removal should persist")
	}
}

// A pre-SQLite members.json (a whitelist built in the UI) is imported on first
// open of the .db store, non-destructively, and survives a reopen.
func TestImportsLegacyJSON(t *testing.T) {
	dir := t.TempDir()
	ownerPK, ownerNpub := newNpub(t)
	memberPK, memberNpub := newNpub(t)

	legacy := filepath.Join(dir, "members.json")
	data := `[{"pubkey":"` + memberPK + `","npub":"` + memberNpub + `","added":100}]`
	if err := os.WriteFile(legacy, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := members.Open(filepath.Join(dir, "members.db"), ownerNpub, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !s.IsMember(memberPK) {
		t.Error("legacy member should be imported into the SQLite store")
	}
	if !s.IsOwner(ownerPK) {
		t.Error("owner should be re-derived from config")
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Error("legacy members.json should be left in place (non-destructive)")
	}

	// Reopen: members.db now exists, so the legacy file is not re-imported and the
	// member persists from the DB.
	s2, err := members.Open(filepath.Join(dir, "members.db"), ownerNpub, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !s2.IsMember(memberPK) {
		t.Error("member should persist in the SQLite store across reopen")
	}
}

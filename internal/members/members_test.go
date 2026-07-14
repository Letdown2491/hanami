package members_test

import (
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
	path := filepath.Join(t.TempDir(), "members.json")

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

func TestAddRemoveOwnerProtected(t *testing.T) {
	ownerPK, ownerNpub := newNpub(t)
	path := filepath.Join(t.TempDir(), "members.json")
	s, err := members.Open(path, ownerNpub, nil)
	if err != nil {
		t.Fatal(err)
	}

	addPK, addNpub := newNpub(t)
	if _, err := s.Add(addNpub); err != nil {
		t.Fatal(err)
	}
	if !s.IsMember(addPK) {
		t.Fatal("added npub should be a member")
	}
	if _, err := s.Add(addNpub); err == nil {
		t.Error("adding a duplicate should error")
	}
	if _, err := s.Add("not-an-npub"); err == nil {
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

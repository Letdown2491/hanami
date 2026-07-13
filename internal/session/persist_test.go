package session_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/session"
)

func TestFileStoreRoundTrip(t *testing.T) {
	fs := session.NewFileStore(filepath.Join(t.TempDir(), "session.json"))

	if p, err := fs.Load(); err != nil || p != nil {
		t.Fatalf("empty load = (%v, %v), want (nil, nil)", p, err)
	}

	want := session.Persisted{Kind: "bunker", Pubkey: "abc", ClientSecretHex: "deadbeef", BunkerURL: "bunker://abc?relay=ws://x"}
	if err := fs.Save(want); err != nil {
		t.Fatal(err)
	}
	got, err := fs.Load()
	if err != nil || got == nil {
		t.Fatalf("load: (%v, %v)", got, err)
	}
	if *got != want {
		t.Fatalf("roundtrip mismatch:\n got %+v\nwant %+v", *got, want)
	}

	if err := fs.Clear(); err != nil {
		t.Fatal(err)
	}
	if p, _ := fs.Load(); p != nil {
		t.Fatal("expected nil after clear")
	}
}

// A NIP-07 session persists on connect and restores in a fresh Manager.
func TestNIP07SessionPersistsAndRestores(t *testing.T) {
	fs := session.NewFileStore(filepath.Join(t.TempDir(), "session.json"))
	discover := func(ctx context.Context, pk string) ([]string, []string) {
		return []string{"https://s.example"}, nil
	}
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())

	m1 := session.NewManager(discover).WithPersistence(fs)
	m1.ConnectNIP07(context.Background(), pk)

	// Fresh manager (simulating a restart) restores from the same file.
	m2 := session.NewManager(discover).WithPersistence(fs)
	if err := m2.Restore(context.Background(), nil); err != nil {
		t.Fatalf("restore: %v", err)
	}
	s := m2.Current()
	if s == nil || s.Pubkey != pk {
		t.Fatalf("restored session = %+v, want pubkey %s", s, pk)
	}
	if s.CanUpload() {
		t.Error("NIP-07 session has no server-side signer, so CanUpload must be false")
	}

	m2.Disconnect()
	if p, _ := fs.Load(); p != nil {
		t.Error("disconnect should clear persisted state")
	}
}

// A legacy read-only npub session is cleared on restore (no longer supported).
func TestLegacyNpubSessionCleared(t *testing.T) {
	fs := session.NewFileStore(filepath.Join(t.TempDir(), "session.json"))
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	_ = fs.Save(session.Persisted{Kind: "npub", Pubkey: pk})

	m := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }).WithPersistence(fs)
	_ = m.Restore(context.Background(), nil)
	if m.Current() != nil {
		t.Error("legacy npub session should not be restored")
	}
	if p, _ := fs.Load(); p != nil {
		t.Error("legacy npub session should be cleared from disk")
	}
}

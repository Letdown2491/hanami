package session_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/session"
)

func TestFileStoreRoundTrip(t *testing.T) {
	fs := session.NewFileStore(filepath.Join(t.TempDir(), "session.json"))

	if ps, err := fs.LoadAll(); err != nil || ps != nil {
		t.Fatalf("empty load = (%v, %v), want (nil, nil)", ps, err)
	}

	want := session.Persisted{Kind: "bunker", Pubkey: "abc", ClientSecretHex: "deadbeef", BunkerURL: "bunker://abc?relay=ws://x"}
	if err := fs.SaveAll([]session.Persisted{want}); err != nil {
		t.Fatal(err)
	}
	got, err := fs.LoadAll()
	if err != nil || len(got) != 1 {
		t.Fatalf("load: (%v, %v)", got, err)
	}
	if got[0] != want {
		t.Fatalf("roundtrip mismatch:\n got %+v\nwant %+v", got[0], want)
	}

	if err := fs.Clear(); err != nil {
		t.Fatal(err)
	}
	if ps, _ := fs.LoadAll(); ps != nil {
		t.Fatal("expected nil after clear")
	}
}

// The legacy single-object file format still loads (one session), so an existing
// sign-in survives the upgrade to the multi-session array format.
func TestFileStoreLoadsLegacySingleObject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.json")
	legacy := `{"kind":"bunker","pubkey":"abc","client_secret_hex":"dd","bunker_url":"bunker://x"}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := session.NewFileStore(path).LoadAll()
	if err != nil || len(got) != 1 || got[0].Pubkey != "abc" {
		t.Fatalf("legacy load = (%v, %v)", got, err)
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
	tok := m1.ConnectNIP07(context.Background(), pk)

	// Fresh manager (simulating a restart) restores from the same file.
	m2 := session.NewManager(discover).WithPersistence(fs)
	if err := m2.Restore(context.Background(), nil); err != nil {
		t.Fatalf("restore: %v", err)
	}
	s := m2.Session(tok)
	if s == nil || s.Pubkey != pk {
		t.Fatalf("restored session = %+v, want pubkey %s", s, pk)
	}
	if s.CanUpload() {
		t.Error("NIP-07 session has no server-side signer, so CanUpload must be false")
	}

	m2.Disconnect(tok)
	if ps, _ := fs.LoadAll(); len(ps) != 0 {
		t.Error("disconnect should clear persisted state")
	}
}

// A legacy read-only npub session is dropped on restore (no longer supported).
func TestLegacyNpubSessionCleared(t *testing.T) {
	fs := session.NewFileStore(filepath.Join(t.TempDir(), "session.json"))
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	_ = fs.SaveAll([]session.Persisted{{Kind: "npub", Pubkey: pk, Token: "tok"}})

	m := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }).WithPersistence(fs)
	_ = m.Restore(context.Background(), nil)
	if len(m.Sessions()) != 0 {
		t.Error("legacy npub session should not be restored")
	}
	if ps, _ := fs.LoadAll(); len(ps) != 0 {
		t.Error("legacy npub session should be pruned from disk")
	}
}

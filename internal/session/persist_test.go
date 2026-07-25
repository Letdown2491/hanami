package session_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/session"
)

func TestFileStoreRoundTrip(t *testing.T) {
	fs := session.NewFileStore(filepath.Join(t.TempDir(), "session.json"))

	if ps, err := fs.LoadAll(); err != nil || ps != nil {
		t.Fatalf("empty load = (%v, %v), want (nil, nil)", ps, err)
	}

	want := session.Persisted{Kind: "bunker", Pubkey: "abc", ClientSecretHex: "deadbeef", BunkerURL: "bunker://abc?relay=ws://x", Servers: []string{"https://s1", "https://s2"}, Relays: []string{"wss://r1"}}
	if err := fs.SaveAll([]session.Persisted{want}); err != nil {
		t.Fatal(err)
	}
	got, err := fs.LoadAll()
	if err != nil || len(got) != 1 {
		t.Fatalf("load: (%v, %v)", got, err)
	}
	if !reflect.DeepEqual(got[0], want) {
		t.Fatalf("roundtrip mismatch:\n got %+v\nwant %+v", got[0], want)
	}

	if err := fs.Clear(); err != nil {
		t.Fatal(err)
	}
	if ps, _ := fs.LoadAll(); ps != nil {
		t.Fatal("expected nil after clear")
	}
}

// Concurrent SaveAll writes (as when Restore fans out one persisting discovery per
// session, or several sign-ins race) must not corrupt the file: each write goes to a
// unique temp before the atomic rename, serialized under the store mutex, so LoadAll after
// the burst still parses.
func TestFileStoreConcurrentSaveAll(t *testing.T) {
	fs := session.NewFileStore(filepath.Join(t.TempDir(), "session.json"))
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ps := []session.Persisted{{Kind: "bunker", Pubkey: fmt.Sprintf("pk%02d", i), Servers: []string{"https://s1", "https://s2"}}}
			if err := fs.SaveAll(ps); err != nil {
				t.Errorf("SaveAll: %v", err)
			}
		}(i)
	}
	wg.Wait()
	got, err := fs.LoadAll()
	if err != nil {
		t.Fatalf("LoadAll after concurrent writes: %v (file corrupted)", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected one entry (last writer wins), got %d", len(got))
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
	m1.WaitDiscovery(tok) // let the background discovery persist its last-good servers first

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

type fakeBrowserSigner struct{ pk string }

func (f fakeBrowserSigner) PublicKey() string                           { return f.pk }
func (fakeBrowserSigner) SignEvent(context.Context, *nostr.Event) error { return nil }
func (fakeBrowserSigner) NIP44Encrypt(context.Context, string, string) (string, error) {
	return "", nil
}
func (fakeBrowserSigner) NIP44Decrypt(context.Context, string, string) (string, error) {
	return "", nil
}

// When the browser-signer factory is installed BEFORE Restore (as dashboard.New
// does before main kicks off restore), a restored NIP-07 session rebuilds a real
// signer, so it isn't mislabeled as bunker / left unable to sign. Regression for
// the startup-ordering bug where restore ran before the factory was installed.
func TestNIP07RestoreUsesBrowserSignerFactory(t *testing.T) {
	fs := session.NewFileStore(filepath.Join(t.TempDir(), "session.json"))
	discover := func(context.Context, string) ([]string, []string) { return nil, nil }
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	factory := func(pubkey string) session.SignerAny { return fakeBrowserSigner{pk: pubkey} }

	m1 := session.NewManager(discover).WithPersistence(fs).WithBrowserSigner(factory)
	tok := m1.ConnectNIP07(context.Background(), pk)

	// Restart WITH the factory already installed (the fixed ordering).
	m2 := session.NewManager(discover).WithPersistence(fs).WithBrowserSigner(factory)
	if err := m2.Restore(context.Background(), nil); err != nil {
		t.Fatalf("restore: %v", err)
	}
	s := m2.Session(tok)
	if s == nil || s.Signer == nil {
		t.Fatalf("restored nip07 session must rebuild a signer from the factory; got %+v", s)
	}
	if !s.CanUpload() {
		t.Error("with the browser-signer factory installed, a restored nip07 session should have a live signer")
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

package session_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/session"
	"hanami/internal/signer"
)

// A TRANSIENT bunker-restore failure (unreachable bunker relay at startup) must NOT prune
// the persisted session: the entry stays on disk (a background retry runs, and the next
// process start tries again), so an outage can't permanently sign the user out.
func TestRestoreKeepsBunkerOnTransientFailure(t *testing.T) {
	if raceEnabled {
		t.Skip("drives go-nostr's nip46 client, which has internal races unrelated to hanami (see race_test.go)")
	}
	old := signer.HandshakeTimeout
	signer.HandshakeTimeout = 300 * time.Millisecond // fail the handshake fast
	defer func() { signer.HandshakeTimeout = old }()

	fs := session.NewFileStore(filepath.Join(t.TempDir(), "session.json"))
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	entry := session.Persisted{
		Kind: "bunker", Pubkey: pk, Token: "tok-bunker",
		ClientSecretHex: nostr.GeneratePrivateKey(),
		BunkerURL:       "bunker://" + pk + "?relay=ws://127.0.0.1:1", // connection refused
		Servers:         []string{"https://s1"},
	}
	if err := fs.SaveAll([]session.Persisted{entry}); err != nil {
		t.Fatal(err)
	}

	m := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }).WithPersistence(fs)
	pool := nostr.NewSimplePool(context.Background())
	_ = m.Restore(context.Background(), pool) // transient failure: no error required, no session installed

	if s := m.Session("tok-bunker"); s != nil {
		t.Fatal("an unreachable bunker must not install a session")
	}
	got, err := fs.LoadAll()
	if err != nil || len(got) != 1 || got[0].Token != "tok-bunker" {
		t.Fatalf("a transient bunker failure must KEEP the persisted session, got %+v (err %v)", got, err)
	}
	if len(got[0].Servers) != 1 {
		t.Error("the kept entry should preserve its last-good servers")
	}
}

// A PERMANENTLY broken bunker entry (host is not a pubkey, can never connect) is pruned.
func TestRestorePrunesInvalidBunker(t *testing.T) {
	fs := session.NewFileStore(filepath.Join(t.TempDir(), "session.json"))
	entry := session.Persisted{
		Kind: "bunker", Pubkey: "whatever", Token: "tok-bad",
		ClientSecretHex: nostr.GeneratePrivateKey(),
		BunkerURL:       "bunker://not-a-pubkey?relay=ws://127.0.0.1:1",
	}
	if err := fs.SaveAll([]session.Persisted{entry}); err != nil {
		t.Fatal(err)
	}

	m := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }).WithPersistence(fs)
	err := m.Restore(context.Background(), nostr.NewSimplePool(context.Background()))
	if err == nil {
		t.Error("a permanently-invalid bunker entry should surface an error")
	}
	if got, _ := fs.LoadAll(); len(got) != 0 {
		t.Fatalf("a never-connectable bunker entry should be pruned, got %+v", got)
	}
}

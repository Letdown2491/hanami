package dashboard

import (
	"context"
	"testing"

	"hanami/internal/session"
	"hanami/internal/signer"

	"github.com/nbd-wtf/go-nostr"
)

// A cached drive key is returned without touching the signer or relays; forgetting
// it (logout) drops it, after which a keyless session (nil pool, no event) misses.
func TestLoadDriveKeyCacheAndForget(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	sk := nostr.GeneratePrivateKey()
	ls, err := signer.NewLocal(sk)
	if err != nil {
		t.Fatal(err)
	}
	sess := &session.Session{Pubkey: ls.PublicKey(), Signer: ls}

	var want [32]byte
	want[0], want[31] = 7, 9
	d.driveKeys[sess.Pubkey] = want

	got, ok := d.loadDriveKey(context.Background(), sess)
	if !ok || got != want {
		t.Fatalf("cache hit: got %v ok=%v, want %v", got, ok, want)
	}

	d.forgetDriveKey(sess.Pubkey)
	// After forget: no cache, nil pool + no relays -> nothing to load -> miss.
	if _, ok := d.loadDriveKey(context.Background(), sess); ok {
		t.Error("expected miss after forgetDriveKey")
	}
}

func TestLoadDriveKeyReadOnlyAndNil(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	if _, ok := d.loadDriveKey(context.Background(), nil); ok {
		t.Error("nil session should not load a key")
	}
	if _, ok := d.loadDriveKey(context.Background(), &session.Session{Pubkey: "x"}); ok {
		t.Error("signer-less session should not load a key")
	}
}

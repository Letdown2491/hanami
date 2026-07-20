package dashboard

import (
	"context"
	"testing"

	"hanami/internal/appdata"
	"hanami/internal/session"
	"hanami/internal/signer"

	"github.com/nbd-wtf/go-nostr"
)

// appdataCrypto + the appdata store round-trip through real NIP-44 for a signer
// session, and a signer-less session gets nil crypto (so writes/reads refuse).
func TestAppdataCryptoRoundTrip(t *testing.T) {
	sk := nostr.GeneratePrivateKey()
	ls, err := signer.NewLocal(sk)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))

	sess := &session.Session{Pubkey: ls.PublicKey(), Signer: ls}
	enc, dec := d.appdataCrypto(context.Background(), sess)
	if enc == nil || dec == nil {
		t.Fatal("expected crypto for a signer session")
	}

	type doc struct {
		V string `json:"v"`
	}
	ev, err := appdata.Event(appdata.NSPins, enc, doc{V: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if ev.Content == "" || ev.Content == "hello" {
		t.Errorf("content should be NIP-44 ciphertext, got %q", ev.Content)
	}
	var out doc
	if err := appdata.Parse(&ev, dec, &out); err != nil {
		t.Fatal(err)
	}
	if out.V != "hello" {
		t.Errorf("round-trip = %q, want hello", out.V)
	}

	// Signer-less (read-only) session -> nil crypto.
	e2, d2 := d.appdataCrypto(context.Background(), &session.Session{Pubkey: "x"})
	if e2 != nil || d2 != nil {
		t.Error("expected nil crypto for a signer-less session")
	}
}

// fetchAppData is guarded: no pool (as in tests) or no relays yields an empty map,
// never a panic.
func TestFetchAppDataGuards(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	if got := d.fetchAppData(context.Background(), []string{"wss://relay.example"}, "pk", appdata.NSPrefs); len(got) != 0 {
		t.Errorf("nil pool should yield empty map, got %d", len(got))
	}
	if got := d.fetchAppData(context.Background(), nil, "pk", appdata.NSPrefs); len(got) != 0 {
		t.Errorf("no relays should yield empty map, got %d", len(got))
	}
}

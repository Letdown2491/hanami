package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/folders"
	"hanami/internal/privatelist"
	"hanami/internal/session"
)

// Folders/private are fetched once and reused within the TTL; a passphrase
// unlock (changed key) invalidates the cache and forces a refetch.
func TestHydrateCaching(t *testing.T) {
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	calls := 0
	d.WithHydrator(func(ctx context.Context, relays []string, pubkey string, dec privatelist.DecryptFunc, passKey []byte) ([]folders.Folder, privatelist.PrivateList) {
		calls++
		return nil, privatelist.PrivateList{}
	})

	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	tok, err := sessions.ConnectReadOnly(context.Background(), npub)
	if err != nil {
		t.Fatal(err)
	}

	render := func() {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Accept", "text/html")
		d.ServeIndex(rec, authReq(d, req))
	}

	render()
	render()
	if calls != 1 {
		t.Fatalf("hydrator called %d times across two renders, want 1 (cached)", calls)
	}

	// A passphrase unlock changes the key length → cache invalidated.
	sessions.SetPassKey(tok, []byte("derivedkey"))
	render()
	if calls != 2 {
		t.Fatalf("after passphrase unlock, hydrator called %d times, want 2", calls)
	}
}

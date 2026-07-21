package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/drive"
	"hanami/internal/privatelist"
	"hanami/internal/session"
)

// Folders/private are fetched once and reused within the TTL; a passphrase
// unlock (changed key) invalidates the cache and forces a refetch.
func TestHydrateCaching(t *testing.T) {
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	// The drive tree fetch is the cached unit now (the legacy hydrator is retired):
	// count how often the view actually re-reads the drive via the test seam.
	calls := 0
	tree := driveTreeFromLegacy(nil, privatelist.PrivateList{})
	d.driveTreeFn = func(string) (*drive.Tree, bool) {
		calls++
		return tree, true
	}

	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	tok := readonlySession(t, sessions, npub)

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

package blossom

import (
	"context"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/signer"
)

// ListAuthHeader must reuse a signed token across calls (the slow-bunker fix): a fresh
// sign would carry a new created_at/id and thus a different header, so an identical
// header on the second call proves it came from the cache, not the signer.
func TestListAuthHeaderCaches(t *testing.T) {
	s, err := signer.NewLocal(nostr.GeneratePrivateKey())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	h1, err := ListAuthHeader(ctx, s, "https://cache-test-a.example")
	if err != nil {
		t.Fatal(err)
	}
	h2, err := ListAuthHeader(ctx, s, "https://cache-test-a.example")
	if err != nil {
		t.Fatal(err)
	}
	if h1 == "" || h1 != h2 {
		t.Errorf("second call should return the cached token; got %q then %q", h1, h2)
	}

	// A different server (host) gets its own token.
	h3, err := ListAuthHeader(ctx, s, "https://cache-test-b.example")
	if err != nil {
		t.Fatal(err)
	}
	if h3 == h1 {
		t.Error("a different server must get a distinct token")
	}

	// The cached token is a valid, unexpired BUD-11 list token.
	if _, err := ParseAuth(h1); err != nil {
		t.Errorf("cached token should still verify as a valid list token: %v", err)
	}
}

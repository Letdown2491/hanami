package signer_test

import (
	"context"
	"strings"
	"testing"

	"hanami/internal/signer"
)

// RestoreBunker must not embed the (malformed) bunker URL in its error (F25): a
// bunker:// URI can carry a connect secret=, and a wrapped url.Parse error would
// otherwise write that secret into the server log on a restore failure.
func TestRestoreBunkerDoesNotLeakURL(t *testing.T) {
	// Unclosed IPv6 bracket -> url.Parse fails before any network use, so a nil pool
	// is fine; the raw url.Error would embed the whole string incl. the secret.
	bad := "bunker://[::1?secret=SUPERSECRETCONNECTTOKEN"
	_, err := signer.RestoreBunker(context.Background(), context.Background(), "00", bad, "", nil)
	if err == nil {
		t.Fatal("expected an error for a malformed bunker url")
	}
	if strings.Contains(err.Error(), "SUPERSECRETCONNECTTOKEN") {
		t.Errorf("error must not embed the bunker url (leaks the connect secret): %v", err)
	}
}

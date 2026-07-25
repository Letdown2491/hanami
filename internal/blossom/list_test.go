package blossom

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/signer"
)

// A public /list server (serves unauthed) is listed WITHOUT ever signing: the request
// carries no Authorization header even when a signer is available, so the signer is never
// touched. This is what keeps a burst of durability /list calls off the NIP-07 bridge
// (or a NIP-55 signer on mobile).
func TestListServerNoAuthWhenPublic(t *testing.T) {
	sawAuth := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			sawAuth = true
		}
		_ = json.NewEncoder(w).Encode(makeDescriptors(3))
	}))
	defer srv.Close()

	sgn, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	got, err := ListServer(context.Background(), srv.URL, "pk", sgn)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d, want 3", len(got))
	}
	if sawAuth {
		t.Error("a public /list server must be listed without an Authorization header (no upfront sign)")
	}
}

// A server that requires authorization (401 unauthed) triggers auth-on-401: ListServer
// signs a BUD-11 token and retries, succeeding on the authed attempt.
func TestListServerAuthOn401(t *testing.T) {
	authed := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		authed = true
		_ = json.NewEncoder(w).Encode(makeDescriptors(2))
	}))
	defer srv.Close()

	sgn, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	got, err := ListServer(context.Background(), srv.URL, "pk", sgn)
	if err != nil {
		t.Fatalf("auth-on-401 retry should succeed: %v", err)
	}
	if len(got) != 2 || !authed {
		t.Fatalf("expected the authed retry to return 2 (authed=%v, got %d)", authed, len(got))
	}
}

// A server that requires auth but no signer is available is a plain error (nothing to
// retry with), not a silent empty list.
func TestListServerAuthRequiredNoSigner(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	if _, err := ListServer(context.Background(), srv.URL, "pk", nil); err == nil {
		t.Error("a 401 with no signer should surface an error")
	}
}

func makeDescriptors(n int) []BlobDescriptor {
	out := make([]BlobDescriptor, n)
	for i := 0; i < n; i++ {
		out[i] = BlobDescriptor{SHA256: fmt.Sprintf("%064d", i), Size: int64(i + 1)}
	}
	return out
}

func shaSet(bs []BlobDescriptor) map[string]bool {
	m := map[string]bool{}
	for _, b := range bs {
		m[b.SHA256] = true
	}
	return m
}

// TestListServerPaginatesCursor: a BUD-12-compliant server that caps a page at 100
// (like nostr.build) must be fully enumerated via the cursor, not truncated at 100.
func TestListServerPaginatesCursor(t *testing.T) {
	all := makeDescriptors(250)
	idx := map[string]int{}
	for i, b := range all {
		idx[b.SHA256] = i
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := 0
		if c := r.URL.Query().Get("cursor"); c != "" {
			if i, ok := idx[c]; ok {
				start = i + 1 // MUST NOT include the blob at the cursor
			}
		}
		end := start + 100 // server caps each page at 100
		if end > len(all) {
			end = len(all)
		}
		_ = json.NewEncoder(w).Encode(all[start:end])
	}))
	defer srv.Close()

	got, err := ListServer(context.Background(), srv.URL, "pk", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 250 {
		t.Fatalf("paginated list = %d, want 250 (cursor must page past the 100 cap)", len(got))
	}
	set := shaSet(got)
	for _, b := range all {
		if !set[b.SHA256] {
			t.Fatalf("cursor pagination dropped blob %s", b.SHA256)
		}
	}
}

// TestListServerNonPaginating: an older server that dumps the whole array and
// ignores cursor/limit must still yield the full set once (the repeat page is all
// duplicates, which stops the loop) rather than looping.
func TestListServerNonPaginating(t *testing.T) {
	all := makeDescriptors(250)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_ = json.NewEncoder(w).Encode(all)
	}))
	defer srv.Close()

	got, err := ListServer(context.Background(), srv.URL, "pk", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 250 {
		t.Fatalf("non-paginating server = %d, want 250", len(got))
	}
	if calls > 2 {
		t.Errorf("expected the loop to stop after the first duplicate page, made %d calls", calls)
	}
}

// TestListServerCursorIgnoredCap: a non-compliant server that caps at 100 AND
// ignores the cursor (always the first 100) must stop, not spin, and returns 100,
// which is precisely the signal that the server doesn't support pagination.
func TestListServerCursorIgnoredCap(t *testing.T) {
	all := makeDescriptors(250)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_ = json.NewEncoder(w).Encode(all[:100])
	}))
	defer srv.Close()

	got, err := ListServer(context.Background(), srv.URL, "pk", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 100 {
		t.Fatalf("cursor-ignoring cap = %d, want 100 (must stop cleanly)", len(got))
	}
	if calls > 2 {
		t.Errorf("loop should stop after the first repeated page, made %d calls", calls)
	}
}

// A server that once demanded auth is REMEMBERED: the next ListServer call sends the token
// upfront (one request), instead of paying a wasted unauthed round-trip every refresh.
func TestListServerRemembersAuthRequired(t *testing.T) {
	unauthed := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			unauthed++
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(makeDescriptors(1))
	}))
	defer srv.Close()

	sgn, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	if _, err := ListServer(context.Background(), srv.URL, "pk", sgn); err != nil {
		t.Fatal(err)
	}
	if _, err := ListServer(context.Background(), srv.URL, "pk", sgn); err != nil {
		t.Fatal(err)
	}
	if unauthed != 1 {
		t.Fatalf("only the FIRST call should probe unauthed; got %d unauthed requests", unauthed)
	}
}

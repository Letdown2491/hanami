package blossom

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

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

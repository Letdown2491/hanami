package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hanami/internal/session"
)

// The Blossom surface gets its production guards (CORS, upload cap, /mirror
// disabled) via Wrap, without touching the cookie-authed dashboard routes.
func TestBlossomGuard(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	d.cfg.MaxBlobSize = 100_000_000 // testDash builds cfg inline, skipping Load's default

	relayHits := 0
	stub := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		relayHits++
		w.WriteHeader(http.StatusOK)
	})
	h := Wrap(stub, d)

	// Wire clients bypass CSRF with a signed Nostr auth header.
	wire := func(method, path, body string) *http.Request {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Nostr x")
		return req
	}

	// 1. Inbound /mirror is owned by hanami, not khatru: an invalid-auth request is
	// rejected (403) by our handler before any fetch, so the SSRF URL is never hit
	// (khatru would have fetched it pre-gate). "Nostr x" fails ParseAuth → 403.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, wire(http.MethodPut, "/mirror", `{"url":"http://169.254.169.254/"}`))
	if rec.Code != http.StatusForbidden {
		t.Errorf("PUT /mirror (bad auth) = %d, want 403 (rejected before any fetch)", rec.Code)
	}

	// 2. A spoofed-Content-Length upload is rejected before khatru allocates.
	rec = httptest.NewRecorder()
	req := wire(http.MethodPut, "/upload", "x")
	req.ContentLength = 100_000_000 + 1
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversize upload = %d, want 413", rec.Code)
	}

	// 3. A blob GET carries CORS for browser clients.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/"+strings.Repeat("a", 64), nil))
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("CORS origin = %q, want *", got)
	}

	// 4. An OPTIONS preflight short-circuits to 204 + CORS, never reaching the relay.
	before := relayHits
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodOptions, "/upload", nil))
	if rec.Code != http.StatusNoContent {
		t.Errorf("OPTIONS preflight = %d, want 204", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Error("preflight missing CORS origin")
	}
	if relayHits != before {
		t.Error("preflight should not reach the relay")
	}

	// 5. A within-cap upload is not short-circuited: it reaches the relay.
	before = relayHits
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, wire(http.MethodPut, "/upload", "hello"))
	if relayHits != before+1 {
		t.Errorf("in-cap upload should reach the relay (hits %d -> %d)", before, relayHits)
	}
}

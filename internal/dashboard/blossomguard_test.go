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
	// rejected (401, unusable credential) by our handler before any fetch, so the
	// SSRF URL is never hit (khatru would have fetched it pre-gate). "Nostr x"
	// fails ParseAuth → 401.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, wire(http.MethodPut, "/mirror", `{"url":"http://169.254.169.254/"}`))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("PUT /mirror (bad auth) = %d, want 401 (rejected before any fetch)", rec.Code)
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

	// 5. hanami OWNS /upload now, so no upload reaches the relay at all. An
	// unauthenticated one still gets the protocol's 401 (the signal a
	// probe-then-authenticate client waits for), not a CSRF 403 and not khatru.
	before = relayHits
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/upload", strings.NewReader("hello")))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated upload = %d, want 401", rec.Code)
	}
	if relayHits != before {
		t.Error("hanami owns /upload; it must not reach the relay")
	}

	// 6. A present-but-invalid token is 401 too (khatru would answer 404).
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, wire(http.MethodPut, "/upload", "hello"))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("invalid-token upload = %d, want 401", rec.Code)
	}

	// 7. Pass-through still works for the routes khatru keeps: a blob GET reaches
	// the relay (only its content-type is neutralised on the way out).
	before = relayHits
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/"+strings.Repeat("b", 64), nil))
	if relayHits != before+1 {
		t.Errorf("blob GET should reach the relay (hits %d -> %d)", before, relayHits)
	}
}

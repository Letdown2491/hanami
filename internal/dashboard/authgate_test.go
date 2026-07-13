package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hanami/internal/session"
)

// The authed wrapper must reject a request with no valid session cookie, even
// when a session exists server-side (reaching the port isn't authentication).
func TestAuthedWrapperRequiresCookie(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	sessions.Adopt(&session.Session{Pubkey: "pk"})

	called := false
	h := d.authed(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(200) })

	// No cookie → 403, handler never runs.
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Code != http.StatusForbidden || called {
		t.Errorf("no-cookie request: code=%d called=%v, want 403 + not called", rec.Code, called)
	}

	// Wrong cookie → 403.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: "wrong"})
	h(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("wrong-cookie request: code=%d, want 403", rec.Code)
	}

	// Correct cookie → handler runs.
	rec = httptest.NewRecorder()
	called = false
	h(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/x", nil)))
	if rec.Code != 200 || !called {
		t.Errorf("cookie request: code=%d called=%v, want 200 + called", rec.Code, called)
	}
}

// ServeIndex must show the sign-in page (not the library) to a cookieless
// request, even while a session is active server-side.
func TestServeIndexHidesLibraryWithoutCookie(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	sessions.Adopt(&session.Session{Pubkey: "pk"})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html")
	d.ServeIndex(rec, req) // no cookie

	if body := rec.Body.String(); strings.Contains(body, "All Files") {
		t.Error("library exposed to a cookieless request")
	} else if !strings.Contains(body, "Sign in with Nostr") {
		t.Errorf("expected the sign-in page, got:\n%s", body)
	}
}

// signerReady is true for a bunker/local signer, and false for a NIP-07 browser
// signer whose poll loop isn't connected (the first-paint case).
func TestSignerReady(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	if !d.signerReady(&session.Session{Pubkey: "pk"}) {
		t.Error("a non-browser signer session should always be ready")
	}
	bs := d.signHub.NewSigner("pk")
	if d.signerReady(&session.Session{Pubkey: "pk", Signer: bs}) {
		t.Error("a browser-signer session with no poller should not be ready")
	}
}

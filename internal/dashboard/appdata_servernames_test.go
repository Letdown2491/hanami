package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"hanami/internal/session"
	"hanami/internal/signer"

	"github.com/nbd-wtf/go-nostr"
)

// The server-names cookie round-trips, and serverNamesOf serves it when sync is off
// (and as the fallback while the encrypted record is cold).
func TestServerNamesCookieAndToggle(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	ls, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	sess := &session.Session{Pubkey: ls.PublicKey(), Signer: ls}

	// Cookie round-trip.
	rec := httptest.NewRecorder()
	writeServerNamesCookie(rec, map[string]string{"https://a.example": "Alpha"})
	withCookies := func() *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		for _, c := range rec.Result().Cookies() {
			r.AddCookie(c)
		}
		return r
	}
	if got := readServerNamesCookie(withCookies()); got["https://a.example"] != "Alpha" {
		t.Fatalf("cookie round-trip failed: %+v", got)
	}

	// Sync off: serverNamesOf returns the cookie, never touching relays.
	off := withCookies()
	off.AddCookie(&http.Cookie{Name: appdataSyncCookie, Value: "0"})
	if got := d.serverNamesOf(off, sess); got["https://a.example"] != "Alpha" {
		t.Errorf("sync off should serve cookie names, got %+v", got)
	}

	// Sync on but the record is cold (nil pool): fall back to the cookie.
	if got := d.serverNamesOf(withCookies(), sess); got["https://a.example"] != "Alpha" {
		t.Errorf("cold hydrate should fall back to the cookie, got %+v", got)
	}
}

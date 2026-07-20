package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"hanami/internal/session"
	"hanami/internal/signer"

	"github.com/nbd-wtf/go-nostr"
)

// togglePin prepends a new pin and removes an existing one; isPinned reflects it.
func TestTogglePin(t *testing.T) {
	var pins []pinRef
	pins = togglePin(pins, "file", "aaa")
	pins = togglePin(pins, "folder", "fold1")
	// Newest-first: folder just added is on top.
	if len(pins) != 2 || pins[0].Kind != "folder" || pins[0].ID != "fold1" {
		t.Fatalf("expected folder on top, got %+v", pins)
	}
	if !isPinned(pins, "file", "aaa") || !isPinned(pins, "folder", "fold1") {
		t.Error("both should be pinned")
	}
	pins = togglePin(pins, "file", "aaa") // unpin
	if isPinned(pins, "file", "aaa") || len(pins) != 1 {
		t.Errorf("file should be unpinned, got %+v", pins)
	}
}

// The pins cookie round-trips, and effectivePins serves it when sync is off.
func TestEffectivePinsCookieAndToggle(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	ls, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	tok := sessions.Adopt(&session.Session{Pubkey: ls.PublicKey(), Signer: ls})

	rec := httptest.NewRecorder()
	writePinsCookie(rec, []pinRef{{Kind: "folder", ID: "fold1"}, {Kind: "file", ID: "aaa"}})
	bind := func() *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		for _, c := range rec.Result().Cookies() {
			r.AddCookie(c)
		}
		r.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
		return r
	}
	if got := readPinsCookie(bind()); len(got) != 2 || got[0].ID != "fold1" {
		t.Fatalf("cookie round-trip failed: %+v", got)
	}

	// Sync off: effectivePins returns the cookie.
	off := bind()
	off.AddCookie(&http.Cookie{Name: appdataSyncCookie, Value: "0"})
	if got := d.effectivePins(off); len(got) != 2 || !isPinned(got, "file", "aaa") {
		t.Errorf("sync off should serve cookie pins, got %+v", got)
	}

	// Sync on with a hydrated cache overrides the cookie.
	d.mu.Lock()
	d.appdataPins[ls.PublicKey()] = appdataPinsEntry{pins: []pinRef{{Kind: "file", ID: "zzz"}}, ok: true, at: time.Now()}
	d.mu.Unlock()
	if got := d.effectivePins(bind()); len(got) != 1 || got[0].ID != "zzz" {
		t.Errorf("synced pins should override the cookie, got %+v", got)
	}
}

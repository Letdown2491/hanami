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

// appdataSyncOn defaults on (absent cookie), and only "0" turns it off.
func TestAppdataSyncOnDefault(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	if !d.appdataSyncOn(httptest.NewRequest(http.MethodGet, "/", nil)) {
		t.Error("absent cookie should default to sync on")
	}
	off := httptest.NewRequest(http.MethodGet, "/", nil)
	off.AddCookie(&http.Cookie{Name: appdataSyncCookie, Value: "0"})
	if d.appdataSyncOn(off) {
		t.Error("cookie \"0\" should be sync off")
	}
	on := httptest.NewRequest(http.MethodGet, "/", nil)
	on.AddCookie(&http.Cookie{Name: appdataSyncCookie, Value: "1"})
	if !d.appdataSyncOn(on) {
		t.Error("cookie \"1\" should be sync on")
	}
}

// effectivePrefs prefers a hydrated hanami/prefs over the cookie when sync is on,
// falls back to the cookie on a cold cache, and ignores the synced copy when off.
func TestEffectivePrefs(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	ls, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	tok := sessions.Adopt(&session.Session{Pubkey: ls.PublicKey(), Signer: ls})

	bind := func() *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
		return r
	}

	// Sync on (default), nothing cached: fall back to cookie/defaults.
	if p := d.effectivePrefs(bind()); p.View != "icons" {
		t.Errorf("cold cache should use cookie defaults, got view=%q", p.View)
	}

	// A hydrated synced doc overrides the cookie.
	d.mu.Lock()
	d.appdataPrefs[ls.PublicKey()] = appdataPrefsEntry{prefs: uiPrefs{View: "list", Sort: "size"}, ok: true, at: time.Now()}
	d.mu.Unlock()
	if p := d.effectivePrefs(bind()); p.View != "list" || p.Sort != "size" {
		t.Errorf("synced prefs should override the cookie, got %+v", p)
	}

	// Sync off: ignore the synced copy, use the cookie.
	off := bind()
	off.AddCookie(&http.Cookie{Name: appdataSyncCookie, Value: "0"})
	if p := d.effectivePrefs(off); p.View != "icons" {
		t.Errorf("sync off should use the cookie, got view=%q", p.View)
	}
}

// writePrefsSynced updates the in-memory cache immediately when sync is on, so the
// change shows on the same render (the relay publish happens in the background).
func TestWritePrefsSyncedUpdatesCache(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	ls, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	tok := sessions.Adopt(&session.Session{Pubkey: ls.PublicKey(), Signer: ls})

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
	d.writePrefsSynced(httptest.NewRecorder(), req, uiPrefs{View: "list", Sort: "recent"})

	d.mu.Lock()
	e, ok := d.appdataPrefs[ls.PublicKey()]
	d.mu.Unlock()
	if !ok || !e.ok || e.prefs.View != "list" {
		t.Errorf("writePrefsSynced should cache the prefs, got %+v (ok=%v)", e, ok)
	}
}

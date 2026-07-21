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

// migratedMarker reads the cached marker when sync is on, and reports none when sync
// is off (the marker is app-data, so a sync-off client never sees it).
func TestMigratedMarkerToggle(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	ls, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	tok := sessions.Adopt(&session.Session{Pubkey: ls.PublicKey(), Signer: ls})
	d.migratedCache.set(ls.PublicKey(), migratedDoc{CompletedAt: 1000, ItemCount: 42})

	bind := func() *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
		return r
	}

	if doc, ok := d.migratedMarker(bind()); !ok || doc.ItemCount != 42 {
		t.Errorf("sync on should return the cached marker, got %+v (ok=%v)", doc, ok)
	}

	off := bind()
	off.AddCookie(&http.Cookie{Name: appdataSyncCookie, Value: "0"})
	if _, ok := d.migratedMarker(off); ok {
		t.Error("sync off should report no marker")
	}
}

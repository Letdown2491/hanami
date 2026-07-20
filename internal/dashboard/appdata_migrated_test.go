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

// migratedMarker returns the cached marker when sync is on, and reports none when
// sync is off (the marker is app-data, so a sync-off client never sees it).
func TestMigratedMarkerToggle(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	ls, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	sess := &session.Session{Pubkey: ls.PublicKey(), Signer: ls}

	d.mu.Lock()
	d.appdataMigrated[sess.Pubkey] = migratedEntry{doc: migratedDoc{CompletedAt: 1000, ItemCount: 42}, ok: true, at: time.Now()}
	d.mu.Unlock()

	on := httptest.NewRequest(http.MethodGet, "/", nil)
	if doc, ok := d.migratedMarker(on, sess); !ok || doc.ItemCount != 42 {
		t.Errorf("sync on should return the cached marker, got %+v (ok=%v)", doc, ok)
	}

	off := httptest.NewRequest(http.MethodGet, "/", nil)
	off.AddCookie(&http.Cookie{Name: appdataSyncCookie, Value: "0"})
	if _, ok := d.migratedMarker(off, sess); ok {
		t.Error("sync off should report no marker")
	}

	// A signer-less session can't decrypt app-data, so no marker either.
	if _, ok := d.migratedMarker(on, &session.Session{Pubkey: sess.Pubkey}); ok {
		t.Error("signer-less session should report no marker")
	}
}

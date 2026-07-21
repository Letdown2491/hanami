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

// The cold-safe write: writeSynced applies its transform to the AUTHORITATIVE hydrated
// value, not a stale cookie, so a new pin merges onto the synced list instead of
// clobbering it. (This is the fix for the review's HIGH cross-device data-loss bug.)
func TestWriteSyncedMergesOntoHydrated(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	ls, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	tok := sessions.Adopt(&session.Session{Pubkey: ls.PublicKey(), Signer: ls})
	pk := ls.PublicKey()

	// Warm the cache with a list "another device" synced.
	d.pinsCache.set(pk, []pinRef{{Kind: "file", ID: "X"}, {Kind: "file", ID: "Y"}})

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
	d.pinsCache.writeSynced(httptest.NewRecorder(), req, func(cur []pinRef) []pinRef {
		return togglePin(cur, "file", "Z")
	})

	// Warm cache => the transform runs synchronously on the hydrated list; Z is
	// prepended and X/Y are preserved (NOT replaced by just [Z]).
	got, ok, _ := d.pinsCache.peek(pk)
	if !ok || len(got) != 3 || got[0].ID != "Z" || !isPinned(got, "file", "X") || !isPinned(got, "file", "Y") {
		t.Fatalf("write should merge onto the hydrated list, got %+v", got)
	}
}

// A local write is protected: a hydrate that fetched pre-write (here: absent) relay
// data must NOT overwrite the just-written value, so a fresh pin can't flicker away.
func TestWriteProtectionGuardsAgainstStaleHydrate(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk := "pk-protect"

	d.pinsCache.setLocal(pk, []pinRef{{Kind: "file", ID: "X"}}) // just written locally
	// A hydrate lands with the relay's stale (absent) view.
	d.pinsCache.store(pk, nil, func(string) (string, error) { return "", nil })
	if got, ok, _ := d.pinsCache.peek(pk); !ok || len(got) != 1 || got[0].ID != "X" {
		t.Fatalf("protected local write should survive a stale hydrate, got %+v (ok=%v)", got, ok)
	}
}

// forgetAppData clears every namespace cache for a pubkey (logout hygiene).
func TestForgetAppData(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk := "pk-forget"
	d.pinsCache.set(pk, []pinRef{{Kind: "file", ID: "X"}})
	d.prefsCache.set(pk, uiPrefs{View: "list"})
	d.migratedCache.set(pk, migratedDoc{CompletedAt: 1})

	d.forgetAppData(pk)

	if _, ok, _ := d.pinsCache.peek(pk); ok {
		t.Error("pins cache not cleared on logout")
	}
	if _, ok, _ := d.prefsCache.peek(pk); ok {
		t.Error("prefs cache not cleared on logout")
	}
	if _, ok, _ := d.migratedCache.peek(pk); ok {
		t.Error("migrated cache not cleared on logout")
	}
}

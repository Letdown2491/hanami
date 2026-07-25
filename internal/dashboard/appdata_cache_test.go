package dashboard

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hanami/internal/appdata"
	"hanami/internal/session"
	"hanami/internal/signer"

	"github.com/nbd-wtf/go-nostr"
)

// flakySigner delegates to a real signer but forces the first signFails SignEvent calls to
// error, simulating a NIP-07 browser bridge that is momentarily down (a page reload restarting
// its poll loop) before recovering.
type flakySigner struct {
	real      signer.Signer
	signFails atomic.Int32
}

func (f *flakySigner) PublicKey() string { return f.real.PublicKey() }
func (f *flakySigner) SignEvent(ctx context.Context, ev *nostr.Event) error {
	if f.signFails.Add(-1) >= 0 {
		return errors.New("signer blip")
	}
	return f.real.SignEvent(ctx, ev)
}
func (f *flakySigner) NIP44Encrypt(ctx context.Context, peer, pt string) (string, error) {
	return f.real.NIP44Encrypt(ctx, peer, pt)
}
func (f *flakySigner) NIP44Decrypt(ctx context.Context, peer, ct string) (string, error) {
	return f.real.NIP44Decrypt(ctx, peer, ct)
}

// A background app-data write RETRIES its publish through a transient signer gap, so the
// value reaches the durable vault instead of being silently dropped. Without the retry a
// wallpaper (or any pref) set while the NIP-07 bridge blips would look applied but revert to
// the old vaulted value on the next hydrate.
func TestWriteSyncedRetriesPublishThroughSignerGap(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	ls, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	fs := &flakySigner{real: ls}
	fs.signFails.Store(1) // fail the first sign attempt; the retry succeeds
	tok := sessions.Adopt(&session.Session{Pubkey: ls.PublicKey(), Signer: fs, Relays: []string{"wss://r"}})
	pk := ls.PublicKey()

	d.prefsCache.set(pk, defaultPrefs()) // warm, so writeSynced folds + publishes

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
	d.prefsCache.writeSynced(httptest.NewRecorder(), req, func(p uiPrefs) uiPrefs {
		p.Wallpaper = strings.Repeat("a", 64)
		return p
	})

	// The first attempt's sign fails; the retry (after backoff) re-signs and the prefs event
	// lands in the vault. Poll until it does (the nil test pool makes the relay push fail, but
	// the vault write happens on the first successful sign, which is what fixes the revert).
	var stored *nostr.Event
	for i := 0; i < 40; i++ {
		if ev, _ := d.vault.Get(pk, appdata.Kind, appdata.NSPrefs); ev != nil {
			stored = ev
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if stored == nil {
		t.Fatal("the prefs write should reach the vault via the publish retry after a signer gap")
	}
}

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

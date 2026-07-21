package dashboard

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"hanami/internal/appdata"
	"hanami/internal/drive"
	"hanami/internal/library"
	"hanami/internal/session"
	"hanami/internal/signer"

	"github.com/nbd-wtf/go-nostr"
)

// update folds each write onto the latest cached value under c.mu, so N overlapping
// same-namespace writes all survive instead of racing a check-then-act peek+setLocal
// (which would silently drop some). This is the same-instance companion to the
// cross-device cold-safe merge.
func TestUpdateChainsConcurrentWrites(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk := "pk-concurrent"
	d.pinsCache.set(pk, nil) // warm, empty

	const n = 50
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("P%d", i)
			d.pinsCache.update(pk, func(cur []pinRef) []pinRef {
				return append(append([]pinRef{}, cur...), pinRef{Kind: "file", ID: id})
			})
		}(i)
	}
	wg.Wait()

	if got, _, _ := d.pinsCache.peek(pk); len(got) != n {
		t.Fatalf("atomic update should chain all %d concurrent writes, got %d", n, len(got))
	}
}

// A hydrate that finishes AFTER the user logs out must not resurrect their synced
// values: forgetAppData bumps the epoch, and storeHydrated declines to write when the
// epoch it captured no longer matches.
func TestStoreHydratedSkipsAfterLogout(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk := "pk-epoch"
	dec := func(string) (string, error) { return "", nil }
	evs := map[string]*nostr.Event{}

	gen := d.appdataEpoch(pk) // captured "before the fetch"
	d.forgetAppData(pk)       // logout lands while the fetch is in flight

	d.storeHydrated(pk, gen, evs, dec) // stale epoch: must be a no-op
	if _, _, fresh := d.pinsCache.peek(pk); fresh {
		t.Error("storeHydrated with a pre-logout epoch repopulated a signed-out cache")
	}

	d.storeHydrated(pk, d.appdataEpoch(pk), evs, dec) // a fresh (post-login) hydrate fills normally
	if _, _, fresh := d.pinsCache.peek(pk); !fresh {
		t.Error("storeHydrated with the current epoch should populate the cache")
	}
}

// Adopt mints a PUBLIC node, so it must refuse application/octet-stream (the shape of
// private ciphertext) rather than silently publicize it. The skip lives in adoptItem,
// the single mint chokepoint every caller routes through.
func TestAdoptItemSkipsOctetStream(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	sess := &session.Session{Pubkey: "pk"}
	it := library.Item{SHA256: "abc", Type: "application/octet-stream"}
	if id, ok := d.adoptItem(context.Background(), sess, it, "", drive.Root); ok || id != "" {
		t.Errorf("octet-stream (private ciphertext) must not be adopted, got (%q, %v)", id, ok)
	}
}

// The COLD-path cold-safe write: on a cold cache, writeSynced fetches the authoritative
// value from relays (here injected via the appdataFetch seam), then folds the transform
// onto it, so a fresh device merges its change instead of clobbering the synced list.
func TestWriteSyncedColdPathMergesFetched(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	ls, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	sess := &session.Session{Pubkey: ls.PublicKey(), Signer: ls}
	tok := sessions.Adopt(sess)
	pk := ls.PublicKey()

	// The pins doc the relay would return: [X, Y], encrypted to self exactly as a real
	// publish would have. The cache starts COLD (no entry).
	enc, _ := d.appdataCrypto(context.Background(), sess)
	ev, err := appdata.Event(d.pinsCache.ns, enc, d.pinsCache.toPayload([]pinRef{{Kind: "file", ID: "X"}, {Kind: "file", ID: "Y"}}))
	if err != nil {
		t.Fatal(err)
	}
	d.appdataFetch = func(context.Context, []string, string, ...string) map[string]*nostr.Event {
		return map[string]*nostr.Event{d.pinsCache.ns: &ev}
	}

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
	d.pinsCache.writeSynced(httptest.NewRecorder(), req, func(cur []pinRef) []pinRef {
		return togglePin(cur, "file", "Z")
	})

	// The cold fetch+fold runs in the write goroutine; poll until it lands.
	var got []pinRef
	for i := 0; i < 200; i++ {
		if v, ok, _ := d.pinsCache.peek(pk); ok && len(v) == 3 {
			got = v
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(got) != 3 || !isPinned(got, "file", "X") || !isPinned(got, "file", "Y") || !isPinned(got, "file", "Z") {
		t.Fatalf("cold write should merge Z onto the fetched [X,Y], got %+v", got)
	}
}

// A private list that is locked reports pending==0 with a non-empty blocked reason, and
// must NOT let the migration be marked complete (the review's discarded-return bug).
func TestMigrationComplete(t *testing.T) {
	if !migrationComplete(0, "") {
		t.Error("nothing pending and not blocked should be complete")
	}
	if migrationComplete(0, "a private list is locked") {
		t.Error("a locked list (blocked) must not count as complete even at 0 pending")
	}
	if migrationComplete(3, "") {
		t.Error("items still pending should not be complete")
	}
}

// After an action on the Unindexed view, land in All Files only when it's now empty and
// the caller actually came from Unindexed; a normal view (or remaining items) stays put.
func TestLandAfterUnindexed(t *testing.T) {
	unindexedBack := "/?kind=" + unindexedKind
	fromUnindexed := httptest.NewRequest(http.MethodPost, "/act?back="+url.QueryEscape(unindexedBack), nil)
	fromFolder := httptest.NewRequest(http.MethodPost, "/act?back="+url.QueryEscape("/?path=Images"), nil)

	if got := landAfterUnindexed(fromUnindexed, 0); got != "/" {
		t.Errorf("empty Unindexed should land in All Files, got %q", got)
	}
	if got := landAfterUnindexed(fromUnindexed, 3); got != unindexedBack {
		t.Errorf("non-empty Unindexed should stay, got %q", got)
	}
	if got := landAfterUnindexed(fromFolder, 0); got != "/?path=Images" {
		t.Errorf("a non-Unindexed view should never bounce, got %q", got)
	}
}

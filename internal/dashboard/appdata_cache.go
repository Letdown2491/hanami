package dashboard

import (
	"context"
	"log"
	"net/http"
	"sync"
	"time"

	"hanami/internal/appdata"
	"hanami/internal/session"

	"github.com/nbd-wtf/go-nostr"
)

// appdataTTL bounds how long a hydrated app-data snapshot is reused before a
// background refresh. All namespaces share one hydrate, so one TTL governs them.
const appdataTTL = 60 * time.Second

// appdataWriteProtect shields a just-written value from being overwritten by a hydrate
// that fetched PRE-write (stale) relay data, until the publish has likely propagated.
// Without it a just-pinned item flickers away for a few seconds while the write races
// the relay. Covers rapid same-second writes (unlike a created_at compare).
const appdataWriteProtect = 15 * time.Second

// appdataWriteTimeout bounds a background app-data write (its cold-cache fetch plus the
// publish retries below). Generous enough to outlast a page reload / hard-refresh restarting
// the NIP-07 poll loop, so the write's sign lands rather than being dropped.
const appdataWriteTimeout = 20 * time.Second

// appdataPublishAttempts is how many times a background write re-tries the publish (sign +
// NIP-44 encrypt + relay) before deferring to a later write/read, so a momentary signer gap
// can't silently drop the write and let a hydrate revert the value.
const appdataPublishAttempts = 4

// appEntry is one user's cached value for a namespace. ok distinguishes "a doc
// exists on relays" from "absent" (absent falls back to the local cookie).
type appEntry[T any] struct {
	val            T
	ok             bool
	at             time.Time // cache freshness (TTL)
	protectedUntil time.Time // a local write is propagating; a hydrate must not clobber it yet
}

// appdataHydratable is the type-erased view of an appdataCache, so the dashboard can
// hydrate every namespace in one relay round-trip and hand each cache its own event.
type appdataHydratable interface {
	namespace() string
	store(pubkey string, ev *nostr.Event, dec appdata.DecryptFunc)
	forget(pubkey string)
}

// appdataCache is a per-user cache of one NIP-78 app-data namespace (kind:30078).
// It resolves the value for a render (Nostr-authoritative when sync is on, the local
// cookie as the instant fallback while cold or when sync is off) and writes it
// COLD-SAFELY: a write applies its transform to the hydrated (authoritative) value,
// never a stale/empty cookie, so it can never clobber a copy another device synced.
// The four namespaces share one hydrate (see hydrateAppDataAsync), collapsing to a
// single relay round-trip. Generic over the payload type T.
type appdataCache[T any] struct {
	d           *Dashboard
	ns          string
	def         func() T
	fromEvent   func(*nostr.Event, appdata.DecryptFunc) (T, bool)
	toPayload   func(T) any
	readCookie  func(*http.Request) (T, bool) // nil when the namespace has no local mirror
	writeCookie func(http.ResponseWriter, T)  // nil ditto

	mu      sync.Mutex
	entries map[string]appEntry[T]
}

func newAppdataCache[T any](d *Dashboard, ns string,
	def func() T,
	fromEvent func(*nostr.Event, appdata.DecryptFunc) (T, bool),
	toPayload func(T) any,
	readCookie func(*http.Request) (T, bool),
	writeCookie func(http.ResponseWriter, T),
) *appdataCache[T] {
	c := &appdataCache[T]{d: d, ns: ns, def: def, fromEvent: fromEvent, toPayload: toPayload,
		readCookie: readCookie, writeCookie: writeCookie, entries: map[string]appEntry[T]{}}
	d.appdataCaches = append(d.appdataCaches, c)
	return c
}

func (c *appdataCache[T]) namespace() string { return c.ns }

// store decodes a hydrated event (nil = the doc is absent) into the cache. It will
// NOT overwrite a value written locally within the protection window, so a recent
// pin/pref change can't be clobbered by relay data that predates it.
func (c *appdataCache[T]) store(pubkey string, ev *nostr.Event, dec appdata.DecryptFunc) {
	val, ok := c.def(), false
	if ev != nil {
		if v, good := c.fromEvent(ev, dec); good {
			val, ok = v, true
		}
	}
	c.mu.Lock()
	if e, have := c.entries[pubkey]; have && time.Now().Before(e.protectedUntil) {
		c.mu.Unlock()
		return
	}
	c.entries[pubkey] = appEntry[T]{val: val, ok: ok, at: time.Now()}
	c.mu.Unlock()
}

// setLocal records a value written locally: shown immediately, and protected from a
// stale hydrate overwrite until the publish propagates.
func (c *appdataCache[T]) setLocal(pubkey string, val T) {
	now := time.Now()
	c.mu.Lock()
	c.entries[pubkey] = appEntry[T]{val: val, ok: true, at: now, protectedUntil: now.Add(appdataWriteProtect)}
	c.mu.Unlock()
}

// update atomically applies transform to the entry's authoritative value and records
// the result (with a fresh protection window), all under c.mu, so two overlapping
// same-namespace writes chain cumulatively instead of racing a check-then-act peek and
// setLocal (which would drop one update in memory). It returns the new value and
// whether the cache was warm. When cold (!fresh) it does NOT fabricate a base or store
// anything; the caller must fetch the authoritative value first, then call update again.
func (c *appdataCache[T]) update(pubkey string, transform func(T) T) (next T, fresh bool) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	e, have := c.entries[pubkey]
	if !have || now.Sub(e.at) >= appdataTTL {
		return c.def(), false
	}
	base := c.def()
	if e.ok {
		base = e.val
	}
	next = transform(base)
	c.entries[pubkey] = appEntry[T]{val: next, ok: true, at: now, protectedUntil: now.Add(appdataWriteProtect)}
	return next, true
}

// set records a value without a protection window (used by tests to simulate a
// hydrated cache).
func (c *appdataCache[T]) set(pubkey string, val T) {
	c.mu.Lock()
	c.entries[pubkey] = appEntry[T]{val: val, ok: true, at: time.Now()}
	c.mu.Unlock()
}

func (c *appdataCache[T]) peek(pubkey string) (val T, ok, fresh bool) {
	c.mu.Lock()
	e, have := c.entries[pubkey]
	c.mu.Unlock()
	if !have {
		return c.def(), false, false
	}
	return e.val, e.ok, time.Since(e.at) < appdataTTL
}

func (c *appdataCache[T]) forget(pubkey string) {
	c.mu.Lock()
	delete(c.entries, pubkey)
	c.mu.Unlock()
}

func (c *appdataCache[T]) cookie(r *http.Request) T {
	if c.readCookie != nil {
		if v, ok := c.readCookie(r); ok {
			return v
		}
	}
	return c.def()
}

// effective resolves the value for a render. Never blocks: on a cold cache it kicks a
// background hydrate and serves the cookie meanwhile; once hydrated, the synced value
// wins (falling back to the cookie only when no doc exists).
func (c *appdataCache[T]) effective(r *http.Request) T {
	if !c.d.appdataSyncOn(r) {
		return c.cookie(r)
	}
	sess := c.d.sessions.ForRequest(r)
	if sess == nil || sess.Signer == nil {
		return c.cookie(r)
	}
	val, ok, fresh := c.peek(sess.Pubkey)
	if !fresh {
		c.d.hydrateAppDataAsync(sess)
	}
	if ok {
		return val // present (fresh or stale-while-revalidate)
	}
	return c.cookie(r)
}

// loadCtx returns the authoritative value for a write: the hydrated cache when fresh,
// else a synchronous fetch of this one namespace. Runs off the request (in the write
// goroutine), so the blocking fetch never adds latency to navigation.
func (c *appdataCache[T]) loadCtx(ctx context.Context, sess *session.Session) T {
	if val, ok, fresh := c.peek(sess.Pubkey); fresh {
		if ok {
			return val
		}
		return c.def()
	}
	_, dec := c.d.appdataCrypto(ctx, sess)
	evs := c.d.fetchAppDataVaulted(ctx, sess, c.ns)
	c.store(sess.Pubkey, evs[c.ns], dec)
	if val, ok, _ := c.peek(sess.Pubkey); ok {
		return val
	}
	return c.def()
}

// writeSynced applies transform to the value and persists it: the cookie updates
// immediately when the namespace has one (instant local reflection), and when sync is
// on the change is mirrored to relays in the background, applied atomically to the
// HYDRATED value so concurrent devices AND overlapping same-instance writes are never
// clobbered. transform captures the intent (e.g. "toggle pin Z", "set View=list") and
// is folded onto whichever base is authoritative under c.mu.
func (c *appdataCache[T]) writeSynced(w http.ResponseWriter, r *http.Request, transform func(T) T) {
	if c.writeCookie != nil {
		c.writeCookie(w, transform(c.cookie(r)))
	}
	if !c.d.appdataSyncOn(r) {
		return
	}
	sess := c.d.sessions.ForRequest(r)
	if sess == nil || sess.Signer == nil {
		return
	}
	// Fold the transform onto the AUTHORITATIVE base atomically. When warm, update does
	// it synchronously (under c.mu) so the change shows on this render and chains onto
	// any concurrent write; when cold the goroutine fetches first (off the request, so
	// no navigation latency) then folds. gen pins the login epoch so a logout landing
	// mid-flight can't repopulate a signed-out cache.
	_, warm := c.update(sess.Pubkey, transform)
	gen := c.d.appdataEpoch(sess.Pubkey)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), appdataWriteTimeout)
		defer cancel()
		if !warm {
			c.loadCtx(ctx, sess) // fetch authoritative into the cache
			if c.d.appdataEpoch(sess.Pubkey) != gen {
				return // logged out mid-fetch: don't persist the write or publish it
			}
			if _, ok := c.update(sess.Pubkey, transform); !ok {
				// Cold fetch couldn't warm the cache (the vault/relay read or its NIP-44
				// decrypt failed), so the transform has no authoritative base to fold onto.
				log.Printf("appdata: %s write skipped: cold cache could not be warmed (fetch/decrypt failed); write not persisted", c.ns)
				return
			}
		}
		// Publish the LATEST cumulative value (so overlapping writes converge to the same
		// final state), and RETRY: the publish must sign + NIP-44 encrypt via the signer, and
		// a NIP-07 browser bridge can be momentarily down (a reload/hard-refresh right after
		// the write restarts its poll loop). Without the retry a transient gap SILENTLY drops
		// the write, the cookie/cache show the new value but the durable vault keeps the old
		// one, and a later hydrate reverts to it (the "wallpaper switched back" bug). The
		// event is replaceable, so republishing the latest value each attempt is idempotent.
		enc, _ := c.d.appdataCrypto(ctx, sess)
		var lastErr error
		var stage string // which op failed on the last attempt: "encrypt" | "publish" | "timeout"
	retry:
		for attempt := 0; attempt < appdataPublishAttempts; attempt++ {
			if attempt > 0 {
				select {
				case <-ctx.Done():
					lastErr, stage = ctx.Err(), "timeout"
					break retry
				case <-time.After(time.Duration(attempt) * time.Second):
				}
			}
			if c.d.appdataEpoch(sess.Pubkey) != gen {
				return // logged out mid-retry
			}
			n, ok, _ := c.peek(sess.Pubkey)
			if !ok {
				return
			}
			ev, err := appdata.Event(c.ns, enc, c.toPayload(n))
			if err != nil {
				lastErr, stage = err, "encrypt" // NIP-44 encrypt (signer) failed; retry
				continue
			}
			if err := c.d.publish(ctx, sess, ev); err != nil {
				lastErr, stage = err, "publish" // sign + relay; retry
				continue
			}
			return // durably vaulted + on relays
		}
		// The write never reached the durable vault. Log it (previously silent, which is what
		// made the "wallpaper reverts" bug hard to trace): the value shows in the cookie/cache
		// now but a later hydrate will revert to the last persisted copy.
		if lastErr != nil {
			log.Printf("appdata: %s write did not persist after %d attempts (%s stage): %v", c.ns, appdataPublishAttempts, stage, lastErr)
		}
	}()
}

// hydrateAppDataAsync fetches EVERY app-data namespace in one relay round-trip and
// fills each cache, single-flight per pubkey so concurrent renders don't stampede.
func (d *Dashboard) hydrateAppDataAsync(sess *session.Session) {
	d.appdataMu.Lock()
	if d.appdataFetching[sess.Pubkey] {
		d.appdataMu.Unlock()
		return
	}
	d.appdataFetching[sess.Pubkey] = true
	gen := d.appdataGen[sess.Pubkey] // captured under the lock, before a logout can bump it
	d.appdataMu.Unlock()

	go func() {
		defer func() {
			d.appdataMu.Lock()
			delete(d.appdataFetching, sess.Pubkey)
			d.appdataMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		nss := make([]string, 0, len(d.appdataCaches))
		for _, c := range d.appdataCaches {
			nss = append(nss, c.namespace())
		}
		_, dec := d.appdataCrypto(ctx, sess)
		evs := d.fetchAppDataVaulted(ctx, sess, nss...)
		d.storeHydrated(sess.Pubkey, gen, evs, dec)
	}()
}

// storeHydrated fills every cache from one hydrate, but only if no logout has happened
// since gen was captured, so a fetch that lands after the user signs out can't
// resurrect their synced values (pins, private-file ids). The epoch check and the
// stores share appdataMu with forgetAppData, so a concurrent logout is all-or-nothing.
func (d *Dashboard) storeHydrated(pubkey string, gen uint64, evs map[string]*nostr.Event, dec appdata.DecryptFunc) {
	d.appdataMu.Lock()
	defer d.appdataMu.Unlock()
	if d.appdataGen[pubkey] != gen {
		return
	}
	for _, c := range d.appdataCaches {
		c.store(pubkey, evs[c.namespace()], dec)
	}
}

// appdataEpoch returns a pubkey's current logout generation. A write or hydrate
// goroutine captures it up front and re-checks before repopulating the cache, so a
// logout landing mid-flight can't resurrect a signed-out user's synced values.
func (d *Dashboard) appdataEpoch(pubkey string) uint64 {
	d.appdataMu.Lock()
	defer d.appdataMu.Unlock()
	return d.appdataGen[pubkey]
}

// forgetAppData drops every app-data cache entry for a pubkey and bumps its logout
// generation (called on logout, so no synced values, including pinned-private-file
// ids, linger in memory, and no in-flight goroutine can repopulate them afterward).
func (d *Dashboard) forgetAppData(pubkey string) {
	d.appdataMu.Lock()
	defer d.appdataMu.Unlock()
	for _, c := range d.appdataCaches {
		c.forget(pubkey)
	}
	delete(d.appdataFetching, pubkey)
	d.appdataGen[pubkey]++
}

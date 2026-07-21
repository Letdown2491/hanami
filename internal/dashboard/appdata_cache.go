package dashboard

import (
	"context"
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
// The four namespaces share one hydrate (see hydrateAppData), collapsing to a single
// relay round-trip. Generic over the payload type T.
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
	evs := c.d.fetchAppData(ctx, sess.Relays, sess.Pubkey, c.ns)
	c.store(sess.Pubkey, evs[c.ns], dec)
	if val, ok, _ := c.peek(sess.Pubkey); ok {
		return val
	}
	return c.def()
}

// writeSynced applies transform to the value and persists it: the cookie updates
// immediately (instant local reflection), and when sync is on the change is mirrored
// to relays in the background — applied to the HYDRATED value, so concurrent devices
// are never clobbered. transform captures the intent (e.g. "toggle pin Z", "set
// View=list") and is applied to whichever base is authoritative for each store.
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
	// Apply transform exactly once to the AUTHORITATIVE base. If the cache is warm, do
	// it synchronously so the change shows on this render (the base is the hydrated
	// value, so no clobber); if cold, the goroutine fetches the authoritative value
	// first (off the request, so no navigation latency). Publish always in background.
	var next T
	computed := false
	if val, ok, fresh := c.peek(sess.Pubkey); fresh {
		base := c.def()
		if ok {
			base = val
		}
		next = transform(base)
		c.setLocal(sess.Pubkey, next)
		computed = true
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		n := next
		if !computed {
			n = transform(c.loadCtx(ctx, sess))
			c.setLocal(sess.Pubkey, n)
		}
		enc, _ := c.d.appdataCrypto(ctx, sess)
		if ev, err := appdata.Event(c.ns, enc, c.toPayload(n)); err == nil {
			_ = c.d.publish(ctx, sess, ev)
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
		evs := d.fetchAppData(ctx, sess.Relays, sess.Pubkey, nss...)
		for _, c := range d.appdataCaches {
			c.store(sess.Pubkey, evs[c.namespace()], dec)
		}
	}()
}

// forgetAppData drops every app-data cache entry for a pubkey (called on logout, so
// no synced values, including pinned-private-file ids, linger in memory).
func (d *Dashboard) forgetAppData(pubkey string) {
	for _, c := range d.appdataCaches {
		c.forget(pubkey)
	}
	d.appdataMu.Lock()
	delete(d.appdataFetching, pubkey)
	d.appdataMu.Unlock()
}

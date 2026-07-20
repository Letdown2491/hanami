package dashboard

import (
	"context"
	"net/http"
	"time"

	"hanami/internal/appdata"
	"hanami/internal/session"
)

// appdataPrefsEntry is a session's browsing prefs as hydrated from hanami/prefs.
// ok is false when no such event exists yet (the user hasn't synced prefs), so the
// caller keeps using the local cookie rather than an empty doc.
type appdataPrefsEntry struct {
	prefs uiPrefs
	ok    bool
	at    time.Time
}

// appdataPrefsTTL bounds how long a hydrated prefs doc is reused before a background
// re-fetch. A write updates the cache immediately, so this only paces the pull side.
const appdataPrefsTTL = 60 * time.Second

// effectivePrefs resolves the browsing prefs to render with. When app-data sync is on
// and this user's hanami/prefs has hydrated, that identity-portable copy wins (so a
// change on another device follows you here); otherwise the local cookie, which is
// also the source while the pull is cold or sync is off. Reads are cheap: the pull is
// a background, single-flight, TTL'd fetch and never blocks the render.
func (d *Dashboard) effectivePrefs(r *http.Request) uiPrefs {
	cookie := readPrefs(r)
	if !d.appdataSyncOn(r) {
		return cookie
	}
	sess := d.sessions.ForRequest(r)
	if sess == nil || sess.Signer == nil {
		return cookie
	}
	if np, ok := d.appdataPrefsCached(sess); ok {
		return np
	}
	return cookie
}

// appdataPrefsCached returns the hydrated hanami/prefs, kicking off a background
// refresh when stale and serving the last-good meanwhile. The bool is false on a cold
// cache (caller falls back to the cookie) or when no prefs event exists.
func (d *Dashboard) appdataPrefsCached(sess *session.Session) (uiPrefs, bool) {
	d.mu.Lock()
	e, have := d.appdataPrefs[sess.Pubkey]
	fresh := have && time.Since(e.at) < appdataPrefsTTL
	d.mu.Unlock()
	if fresh {
		return e.prefs, e.ok
	}
	d.hydratePrefsAsync(sess)
	if have {
		return e.prefs, e.ok // stale-while-revalidate
	}
	return uiPrefs{}, false
}

// hydratePrefsAsync fetches and decrypts hanami/prefs into the cache in the
// background, single-flight per pubkey so concurrent renders don't stampede relays.
func (d *Dashboard) hydratePrefsAsync(sess *session.Session) {
	d.mu.Lock()
	if d.appdataPrefsFetching[sess.Pubkey] {
		d.mu.Unlock()
		return
	}
	d.appdataPrefsFetching[sess.Pubkey] = true
	d.mu.Unlock()

	go func() {
		defer func() {
			d.mu.Lock()
			delete(d.appdataPrefsFetching, sess.Pubkey)
			d.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, dec := d.appdataCrypto(ctx, sess)
		evs := d.fetchAppData(ctx, sess.Relays, sess.Pubkey, appdata.NSPrefs)
		p, ok := defaultPrefs(), false
		if ev := evs[appdata.NSPrefs]; ev != nil {
			var np uiPrefs
			if err := appdata.Parse(ev, dec, &np); err == nil {
				p, ok = np, true
			}
		}
		d.mu.Lock()
		d.appdataPrefs[sess.Pubkey] = appdataPrefsEntry{prefs: p, ok: ok, at: time.Now()}
		d.mu.Unlock()
	}()
}

// writePrefsSynced writes the local prefs cookie and, when sync is on, mirrors the
// prefs to hanami/prefs: it updates the in-memory cache immediately (so the change
// shows on this render, before relays index it) and publishes to relays in the
// background. Replaces writePrefs at every write site so no pref change is left local
// when sync is on.
func (d *Dashboard) writePrefsSynced(w http.ResponseWriter, r *http.Request, p uiPrefs) {
	writePrefs(w, p)
	if !d.appdataSyncOn(r) {
		return
	}
	sess := d.sessions.ForRequest(r)
	if sess == nil || sess.Signer == nil {
		return
	}
	d.mu.Lock()
	d.appdataPrefs[sess.Pubkey] = appdataPrefsEntry{prefs: p, ok: true, at: time.Now()}
	d.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		enc, _ := d.appdataCrypto(ctx, sess)
		ev, err := appdata.Event(appdata.NSPrefs, enc, p)
		if err != nil {
			return
		}
		_ = d.publish(ctx, sess, ev)
	}()
}

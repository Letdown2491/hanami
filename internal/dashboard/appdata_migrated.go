package dashboard

import (
	"context"
	"net/http"
	"time"

	"hanami/internal/appdata"
	"hanami/internal/session"
)

// migratedDoc is the Bloom->drive migration-complete marker: a durable fact that
// follows the npub, so any instance knows the migration is done without re-inferring
// it from a (flaky) drive-vs-legacy diff every render. See docs/plan-0.8.0.md.
type migratedDoc struct {
	CompletedAt int64 `json:"completedAt"` // unix seconds
	ItemCount   int   `json:"itemCount"`
}

type migratedEntry struct {
	doc migratedDoc
	ok  bool // a marker exists
	at  time.Time
}

const migratedTTL = 60 * time.Second

// migratedMarker returns the migration-complete marker and whether it's set. It's
// app-data, so it's absent (not set) when sync is off or the session can't decrypt.
func (d *Dashboard) migratedMarker(r *http.Request, sess *session.Session) (migratedDoc, bool) {
	if sess == nil || sess.Signer == nil || !d.appdataSyncOn(r) {
		return migratedDoc{}, false
	}
	return d.migratedCached(sess)
}

// migratedCached serves the marker from a TTL'd cache, refreshing in the background
// (single-flight) and serving the last-good meanwhile. False on a cold cache.
func (d *Dashboard) migratedCached(sess *session.Session) (migratedDoc, bool) {
	d.mu.Lock()
	e, have := d.appdataMigrated[sess.Pubkey]
	fresh := have && time.Since(e.at) < migratedTTL
	d.mu.Unlock()
	if fresh {
		return e.doc, e.ok
	}
	d.hydrateMigratedAsync(sess)
	if have {
		return e.doc, e.ok
	}
	return migratedDoc{}, false
}

func (d *Dashboard) hydrateMigratedAsync(sess *session.Session) {
	d.mu.Lock()
	if d.appdataMigratedFetching[sess.Pubkey] {
		d.mu.Unlock()
		return
	}
	d.appdataMigratedFetching[sess.Pubkey] = true
	d.mu.Unlock()

	go func() {
		defer func() {
			d.mu.Lock()
			delete(d.appdataMigratedFetching, sess.Pubkey)
			d.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, dec := d.appdataCrypto(ctx, sess)
		evs := d.fetchAppData(ctx, sess.Relays, sess.Pubkey, appdata.NSMigrated)
		doc, ok := migratedDoc{}, false
		if ev := evs[appdata.NSMigrated]; ev != nil {
			var md migratedDoc
			if err := appdata.Parse(ev, dec, &md); err == nil && md.CompletedAt > 0 {
				doc, ok = md, true
			}
		}
		d.mu.Lock()
		d.appdataMigrated[sess.Pubkey] = migratedEntry{doc: doc, ok: ok, at: time.Now()}
		d.mu.Unlock()
	}()
}

// markMigrated publishes the migration-complete marker (an explicit user action from
// the Bloom Migration modal) and caches it immediately. now is passed in so the
// caller stamps the time (kept out of this func for testability).
func (d *Dashboard) markMigrated(ctx context.Context, sess *session.Session, itemCount int, now time.Time) error {
	enc, _ := d.appdataCrypto(ctx, sess)
	doc := migratedDoc{CompletedAt: now.Unix(), ItemCount: itemCount}
	ev, err := appdata.Event(appdata.NSMigrated, enc, doc)
	if err != nil {
		return err
	}
	if err := d.publish(ctx, sess, ev); err != nil {
		return err
	}
	d.mu.Lock()
	d.appdataMigrated[sess.Pubkey] = migratedEntry{doc: doc, ok: true, at: time.Now()}
	d.mu.Unlock()
	return nil
}

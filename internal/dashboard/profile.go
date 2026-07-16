package dashboard

import (
	"context"
	"time"

	"hanami/internal/discovery"
	"hanami/internal/session"
)

type profEntry struct {
	prof discovery.Profile
	at   time.Time
	ok   bool // a fetch has completed at least once (even if it found nothing)
}

const (
	profileTTL   = 30 * time.Minute // how long a fetched profile is trusted
	profileRetry = 3 * time.Minute  // shorter re-try when the last fetch found no picture
)

// profileFor returns the cached kind:0 profile for the session's pubkey,
// kicking off a background refresh when it's missing or stale. It never blocks a
// render on the network, the first paint may show the identicon fallback until
// the fetch lands, then the avatar appears on a later navigation.
func (d *Dashboard) profileFor(sess *session.Session) discovery.Profile {
	if sess == nil {
		return discovery.Profile{}
	}
	pk := sess.Pubkey
	d.profileMu.Lock()
	e := d.profiles[pk]
	stale := !e.ok || time.Since(e.at) >= profileWindow(e)
	if stale && !d.profFetch[pk] && d.pool != nil && len(sess.Relays) > 0 {
		d.profFetch[pk] = true
		relays := sess.Relays
		go d.fetchProfile(pk, relays)
	}
	d.profileMu.Unlock()
	return e.prof
}

// profileWindow re-tries sooner when the last result had no picture, the user
// may have just set one, or the relay that had it was slow.
func profileWindow(e profEntry) time.Duration {
	if e.prof.Picture == "" {
		return profileRetry
	}
	return profileTTL
}

func (d *Dashboard) fetchProfile(pk string, relays []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	prof := discovery.FetchProfile(ctx, d.pool, relays, pk)
	d.profileMu.Lock()
	d.profiles[pk] = profEntry{prof: prof, at: time.Now(), ok: true}
	delete(d.profFetch, pk)
	d.profileMu.Unlock()
}

// profileForPubkey is profileFor for an arbitrary pubkey we have no session for
// (a share recipient): it resolves that pubkey's own NIP-65 relays and reads
// their kind:0 there. Same cache + non-blocking-fetch contract as profileFor, so
// the first render may show a fallback until the background fetch lands.
func (d *Dashboard) profileForPubkey(pk string) discovery.Profile {
	if pk == "" || d.pool == nil {
		return discovery.Profile{}
	}
	d.profileMu.Lock()
	e := d.profiles[pk]
	stale := !e.ok || time.Since(e.at) >= profileWindow(e)
	if stale && !d.profFetch[pk] {
		d.profFetch[pk] = true
		go d.fetchProfileVia65(pk)
	}
	d.profileMu.Unlock()
	return e.prof
}

func (d *Dashboard) fetchProfileVia65(pk string) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	prof := discovery.ResolveProfile(ctx, d.pool, pk)
	d.profileMu.Lock()
	d.profiles[pk] = profEntry{prof: prof, at: time.Now(), ok: true}
	delete(d.profFetch, pk)
	d.profileMu.Unlock()
}

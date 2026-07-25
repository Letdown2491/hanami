package dashboard

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"hanami/internal/atomicfile"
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
	d.storeProfile(pk, discovery.FetchProfile(ctx, d.pool, relays, pk))
}

// storeProfile records a fetched profile, but does NOT let a transient empty result (a
// kind:0 relay miss) blank one we already resolved: the last-good name/picture is kept, so
// the header avatar doesn't drop to the generic identicon on a flaky fetch. A newly-resolved
// non-empty profile is also persisted so it survives a restart or a later empty discovery.
// The disk write happens OUTSIDE profileMu (every render and avatar request contends on that
// lock, and a disk stall must not block them) and only when the profile actually changed
// (a picture-less member refetches every profileRetry; rewriting an identical file each time
// would be pure churn).
func (d *Dashboard) storeProfile(pk string, prof discovery.Profile) {
	d.profileMu.Lock()
	delete(d.profFetch, pk)
	prev := d.profiles[pk]
	if prof.Picture == "" && prof.Name == "" && prev.ok && (prev.prof.Picture != "" || prev.prof.Name != "") {
		d.profiles[pk] = profEntry{prof: prev.prof, at: time.Now(), ok: true} // keep last-good
		d.profileMu.Unlock()
		return
	}
	d.profiles[pk] = profEntry{prof: prof, at: time.Now(), ok: true}
	var snap map[string]persistedProfile
	if (prof.Picture != "" || prof.Name != "") && prof != prev.prof {
		snap = d.profileSnapshotLocked()
	}
	d.profileMu.Unlock()
	if snap != nil {
		d.persistProfiles(snap)
	}
}

// persistedProfile is the on-disk form of a resolved profile (DataDir/profiles.json).
type persistedProfile struct {
	Name    string `json:"name,omitempty"`
	Picture string `json:"picture,omitempty"`
	NIP05   string `json:"nip05,omitempty"`
}

func (d *Dashboard) profilesPath() string { return filepath.Join(d.cfg.DataDir, "profiles.json") }

// loadProfiles seeds the in-memory cache from disk at startup, so the avatar/name are shown
// immediately (before any relay fetch) and survive a restart or a discovery outage. Entries
// are marked resolved-but-old, so a background refresh still runs to pick up changes.
func (d *Dashboard) loadProfiles() {
	if d.cfg.DataDir == "" {
		return
	}
	b, err := os.ReadFile(d.profilesPath())
	if err != nil {
		return
	}
	var m map[string]persistedProfile
	if json.Unmarshal(b, &m) != nil {
		return
	}
	d.profileMu.Lock()
	for pk, p := range m {
		if _, have := d.profiles[pk]; have {
			continue
		}
		d.profiles[pk] = profEntry{prof: discovery.Profile{Name: p.Name, Picture: p.Picture, NIP05: p.NIP05}, ok: true}
	}
	d.profileMu.Unlock()
}

// profileSnapshotLocked copies the resolved, non-empty profiles for persistence. Caller
// holds profileMu; the actual marshal + disk write happen after unlock (persistProfiles).
func (d *Dashboard) profileSnapshotLocked() map[string]persistedProfile {
	if d.cfg.DataDir == "" {
		return nil
	}
	m := make(map[string]persistedProfile, len(d.profiles))
	for pk, e := range d.profiles {
		if !e.ok || (e.prof.Picture == "" && e.prof.Name == "") {
			continue
		}
		m[pk] = persistedProfile{Name: e.prof.Name, Picture: e.prof.Picture, NIP05: e.prof.NIP05}
	}
	return m
}

// persistProfiles writes a snapshot to disk, atomically and concurrency-safely (unique
// temp per write; concurrent persists race only over which complete copy wins).
func (d *Dashboard) persistProfiles(m map[string]persistedProfile) {
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	_ = atomicfile.WriteFile(d.profilesPath(), b)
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
	d.storeProfile(pk, discovery.ResolveProfile(ctx, d.pool, pk))
}

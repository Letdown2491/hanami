package dashboard

import (
	"sync"
	"time"
)

// placementTTL bounds how long a verified-present result is trusted to *add* a
// server the current /list no longer reports. A server can drop a blob (churn,
// Sunset, operator delete) out of band; without an expiry a stale "present" would
// keep an at-risk file looking healthy for the process lifetime. Verified-*absent*
// results are trusted regardless of age (dropping a copy only ever under-reports,
// the safe direction).
//
// Set to hours, not minutes: a server like blossom.nostr.build chronically
// under-reports /list (BUD-12 makes /list optional), so a short TTL kept expiring
// the HEAD truth and snapping the count back to the misleading /list estimate
// between checks. A background scrub (scrub_interval_min) re-verifies on a
// schedule, which is what keeps a longer trust window honest; a confirmed-absent
// HEAD or a delete still drops the fact immediately.
const placementTTL = 6 * time.Hour

// verifiedPlacement overlays HEAD-verified truth onto the /list-derived library
// view. BUD-12 marks /list optional and unreliable, so a server can hold a blob
// without listing it (under-report) or keep listing one it dropped (over-report).
// Every HEAD hanami already performs, during a copy, a durability scrub, or
// repair-on-read, records the ground truth here, and the library view corrects
// its copy counts with it. In-memory and best-effort: verified-present entries
// expire after placementTTL and are dropped on delete, so the overlay never
// reports a copy that has since gone.
type verifiedPlacement struct {
	mu   sync.RWMutex                        // reads (correctedServers) dominate the hot render path
	seen map[string]map[string]placementFact // sha -> server(trimmed) -> fact
	self string                              // this instance's own service_url (normalized), never recorded as a remote placement
}

// placementFact is one HEAD result plus when it was observed.
type placementFact struct {
	present bool
	at      time.Time
}

func newVerifiedPlacement(self string) *verifiedPlacement {
	return &verifiedPlacement{seen: map[string]map[string]placementFact{}, self: self}
}

// isSelf reports whether server is this instance's own service_url. The instance
// answers HEAD for its own blobs, so a probe would record it as a "remote" copy and
// then double-count it against the built-in "This server" (local) tally. The local
// store is tracked separately (it.Local / store.Has), so our own URL must never enter
// the remote-placement overlay.
func (v *verifiedPlacement) isSelf(server string) bool {
	return v.self != "" && normalizeServer(server) == v.self
}

// pkey scopes overlay facts to a member. Reads are public-by-hash, so two members
// can hold the same blob on different server sets; one member's HEAD truth must
// not bleed into another's copy counts (nor leak their server URLs into another's
// view). So the overlay is keyed per (member, sha), like repairSeen.
func pkey(pubkey, sha string) string { return pubkey + "\x00" + sha }

// record notes a single HEAD result for (member, sha, server).
func (v *verifiedPlacement) record(pubkey, sha, server string, present bool) {
	if v.isSelf(server) {
		return // our own URL is the local store, counted separately; never a remote copy
	}
	server = trimSlash(server)
	key := pkey(pubkey, sha)
	v.mu.Lock()
	defer v.mu.Unlock()
	m := v.seen[key]
	if m == nil {
		m = map[string]placementFact{}
		v.seen[key] = m
	}
	m[server] = placementFact{present: present, at: time.Now()}
}

// recordProbe records a full placement probe for member: every reachable server
// that answered, marked present iff it's in have.
func (v *verifiedPlacement) recordProbe(pubkey, sha string, have, reachable []string) {
	hs := make(map[string]bool, len(have))
	for _, s := range have {
		hs[trimSlash(s)] = true
	}
	now := time.Now()
	key := pkey(pubkey, sha)
	v.mu.Lock()
	defer v.mu.Unlock()
	m := v.seen[key]
	if m == nil {
		m = map[string]placementFact{}
		v.seen[key] = m
	}
	for _, srv := range reachable {
		if v.isSelf(srv) {
			continue // our own URL is the local store, counted separately; never a remote copy
		}
		k := trimSlash(srv)
		m[k] = placementFact{present: hs[k], at: now}
	}
}

// forget drops the overlay for member's sha (e.g. after a delete), so its
// placement is re-derived from a fresh /list + probe rather than reported from
// now-obsolete HEAD results.
func (v *verifiedPlacement) forget(pubkey, sha string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.seen, pkey(pubkey, sha))
}

// correctedServers adjusts a blob's /list server set with verified truth:
// verified-absent servers are dropped, verified-present ones appended. The /list
// order is preserved (the primary is still used for the direct URL and healing);
// verified-only servers come after. Returns listServers unchanged when nothing is
// known, so the common path allocates minimally.
func (v *verifiedPlacement) correctedServers(pubkey, sha string, listServers []string) []string {
	v.mu.RLock()
	defer v.mu.RUnlock()
	known := v.seen[pkey(pubkey, sha)]
	if len(known) == 0 {
		return listServers
	}
	fresh := time.Now().Add(-placementTTL)
	out := make([]string, 0, len(listServers)+len(known))
	inOut := make(map[string]bool, len(listServers)+len(known))
	for _, s := range listServers {
		k := trimSlash(s)
		if f, ok := known[k]; ok && !f.present {
			continue // HEAD says it's gone (trusted at any age: dropping under-reports)
		}
		if !inOut[k] {
			out = append(out, s)
			inOut[k] = true
		}
	}
	for srv, f := range known {
		// Only a FRESH verified-present result may add a server the /list omits; a
		// stale one may reflect a copy the server has since dropped.
		if f.present && f.at.After(fresh) && !inOut[srv] {
			out = append(out, srv)
			inOut[srv] = true
		}
	}
	return out
}

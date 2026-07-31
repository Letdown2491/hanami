package dashboard

import (
	"context"
	"sync"
	"time"

	"hanami/internal/blossom"
	"hanami/internal/library"
	"hanami/internal/session"
)

// scrubConcurrency bounds simultaneous HEAD/mirror probes so a scrub can't
// flood the network. scrubRepairCap bounds copies added per run (each pull is
// real bandwidth); the panel invites re-running to continue.
const (
	scrubConcurrency = 12
	scrubRepairCap   = 200
	// repairConcurrency bounds simultaneous repair-on-read HEAD probes (each opened
	// blob's first view may probe every server), so a burst of distinct-file views
	// can't spawn an unbounded probe storm the way the capped scrub can't.
	repairConcurrency = 8
	// drivePublishConcurrency is how many workers drain the coalescing drive-publish
	// queue (see publish.go): drive mutations vault synchronously then queue the relay
	// push, so at most this many pushes hit the relays at once while requests return
	// instantly regardless.
	drivePublishConcurrency = 8
	// repairSeenCap bounds the repair-on-read dedup map so it can't grow without limit
	// over a long-lived process (one entry per (member,sha) ever viewed). At the cap it
	// resets: the worst case is a few re-probes of currently-viewed blobs, all deduped
	// again immediately, which is cheaper than an unbounded map.
	repairSeenCap = 100000
	// sunsetSoon: a copy whose server advertises a Sunset within this window is
	// flagged as expiring (BUD-01), so the user is warned before it drops.
	sunsetSoon = 14 * 24 * time.Hour
)

// scrubStatus is the live state of a durability scrub: HEAD-verified placement
// across the user's servers, unlike the /list-derived summary (BUD-12 marks
// /list optional, so it can under-report). Guarded by Dashboard.scrubMu.
type scrubStatus struct {
	Running    bool
	Checked    int
	Total      int
	Repaired   int
	Healthy    int
	AtRisk     int
	Critical   int
	Missing    int
	Sunsetting int
	LastRun    time.Time
	Verified   bool // a scrub has completed at least once this session
}

// Pct is scan progress 0-100 (0 until the total is known).
func (s scrubStatus) Pct() int {
	if s.Total <= 0 {
		return 0
	}
	if s.Checked >= s.Total {
		return 100
	}
	return s.Checked * 100 / s.Total
}

type scrubTarget struct{ Sha, Type string }

// RunBackgroundScrub runs a periodic scrub on the settings-adjustable interval.
// The interval is read live each cycle, so changing it (or turning it off/on) in
// Settings takes effect without a restart. A scrub fires only while a signing
// session is live, a bunker that's disconnected simply skips that tick. Meant to
// be launched once at startup; it runs until ctx is cancelled.
func (d *Dashboard) RunBackgroundScrub(ctx context.Context) {
	// Scrub every signed-in member's blobs. (StartScrub is single-flight, so
	// per-member scheduling is a later refinement; today there is one signed-in
	// user in practice.)
	scrubAll := func() {
		for _, sess := range d.sessions.Sessions() {
			if sess.Signer != nil {
				d.StartScrub(sess, false)
			}
		}
	}
	// The first fire is a few minutes after boot (once), so it fills the placement
	// overlay without waiting a full interval, after session restore and server
	// discovery have settled. Later fires reschedule at the current interval.
	timer := time.NewTimer(3 * time.Minute)
	defer timer.Stop()
	stopTimer := func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.scrubWake:
			// The interval changed in Settings: reschedule the next fire (or, when
			// disabled, leave the timer stopped until re-enabled).
			stopTimer()
			if iv := d.scrubIntervalMin(); iv > 0 {
				timer.Reset(time.Duration(iv) * time.Minute)
			}
		case <-timer.C:
			if iv := d.scrubIntervalMin(); iv > 0 {
				scrubAll()
				timer.Reset(time.Duration(iv) * time.Minute)
			}
			// Disabled: leave the timer stopped; a settings change wakes us via scrubWake.
		}
	}
}

// scrubRun is one member's in-flight scrub: its status, a cancel handle, whether
// it's a full (fill-everywhere) run, and whether a full run was requested while it
// was in flight (so a manual "Check & repair" isn't lost behind a background scrub).
type scrubRun struct {
	status      scrubStatus
	cancel      context.CancelFunc
	full        bool
	pendingFull bool
}

// StartScrub launches a HEAD-verified scan + repair for this member in the
// background (single flight PER MEMBER). Returns false if one is already running
// for them or the session can't sign. full=true (a manual "Check & repair") tops
// every blob onto all reachable locations; full=false (background) maintains only
// redundancy_target.
func (d *Dashboard) StartScrub(sess *session.Session, full bool) bool {
	if sess == nil || sess.Signer == nil {
		return false
	}
	d.scrubMu.Lock()
	run := d.scrubByPK[sess.Pubkey]
	if run != nil && run.status.Running {
		if full && !run.full {
			run.pendingFull = true // a manual full repair; run it once this one finishes
		}
		d.scrubMu.Unlock()
		return false
	}
	if run == nil {
		run = &scrubRun{}
		d.scrubByPK[sess.Pubkey] = run
	}
	run.status = scrubStatus{Running: true, LastRun: run.status.LastRun, Verified: run.status.Verified}
	run.full = full
	ctx, cancel := context.WithCancel(context.Background())
	run.cancel = cancel
	d.scrubMu.Unlock()
	go d.runScrub(ctx, sess, full)
	return true
}

// SessionEnded stops a member's in-flight scrub once they have no live session
// left. A scrub signs (BUD-11 auth for every mirror/upload it does), so without a
// signer it can only fail, one 45s bunker timeout at a time, for as long as the
// blob list lasts. Worse, after the owner REMOVES a member it would keep
// replicating that member's blobs to their servers, which is hanami still acting
// for someone it was told to stop serving.
//
// Only when the last session goes: a member signed in on two devices who signs out
// of one can still sign from the other.
func (d *Dashboard) SessionEnded(pubkey string) {
	if d.hasSignerSession(pubkey) {
		return // another device can still sign for them
	}
	d.scrubMu.Lock()
	run := d.scrubByPK[pubkey]
	var cancel context.CancelFunc
	if run != nil && run.status.Running {
		cancel, run.cancel = run.cancel, nil
	}
	d.scrubMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// hasSignerSession reports whether pubkey still has a live session that can sign.
// Asked at teardown and again before any queued repair restarts, because a member
// can sign out and back in while a scrub is still unwinding: deciding either
// question from a flag captured earlier gets it wrong in both directions.
func (d *Dashboard) hasSignerSession(pubkey string) bool {
	for _, s := range d.sessions.Sessions() {
		if s.Pubkey == pubkey && s.CanUpload() {
			return true
		}
	}
	return false
}

// scrubSnapshot returns a copy of pubkey's scrub state (zero value if they've
// never scrubbed, so a member never sees another member's counts).
func (d *Dashboard) scrubSnapshot(pubkey string) scrubStatus {
	d.scrubMu.Lock()
	defer d.scrubMu.Unlock()
	if run := d.scrubByPK[pubkey]; run != nil {
		return run.status
	}
	return scrubStatus{}
}

func (d *Dashboard) runScrub(ctx context.Context, sess *session.Session, full bool) {
	defer func() {
		// A cancelled run (the member signed out or was removed) reached no
		// conclusion, so it must not overwrite LastRun/Verified: the UI would then
		// claim a verification that never finished, and the placement overlay would
		// be trusted on partial data.
		aborted := ctx.Err() != nil
		d.scrubMu.Lock()
		pendingFull := false
		if run := d.scrubByPK[sess.Pubkey]; run != nil {
			run.status.Running = false
			if aborted {
				// Keep the previous run's verdict and drop this one's partial counts:
				// pairing "verified 3 days ago" with counters from a run that was
				// killed at 2% reads as a completed result that never happened.
				run.status = scrubStatus{LastRun: run.status.LastRun, Verified: run.status.Verified}
			} else {
				run.status.LastRun = time.Now()
				run.status.Verified = true
			}
			run.cancel = nil
			pendingFull = run.pendingFull
			run.pendingFull = false
		}
		d.scrubMu.Unlock()
		d.invalidateCacheFor(sess.Pubkey) // placement changed; next view re-fetches
		// Restart a queued manual repair only if the member can still sign for it.
		// Gating on `aborted` instead was wrong twice over: it dropped a repair
		// requested after the member signed back in, and it let a run that finished
		// just as they signed out start a fresh FULL scrub for someone who is gone.
		if pendingFull && d.hasSignerSession(sess.Pubkey) {
			d.StartScrub(sess, true)
		}
	}()

	universe := d.hashUniverse(ctx, sess)
	// Clamp to what's achievable (servers + peers), so a target above the server count
	// doesn't drive endless futile repair attempts for a copy that can never be placed.
	target := d.effectiveTarget(sess)
	d.scrubMu.Lock()
	if run := d.scrubByPK[sess.Pubkey]; run != nil {
		run.status.Total = len(universe)
	}
	d.scrubMu.Unlock()

	sem := make(chan struct{}, scrubConcurrency)
	var wg sync.WaitGroup
	for _, t := range universe {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(t scrubTarget) {
			defer wg.Done()
			defer func() { <-sem }()
			d.scrubOne(ctx, sess, t, target, full)
		}(t)
	}
	wg.Wait()
}

// probePlacement HEAD-probes every declared server for a blob and classifies the
// answers (churn-aware): have = present now; durable = present and NOT expiring
// within sunsetSoon; reachable = answered at all (so it's a valid mirror target,
// not a confirmed gap); earliest = the nearest imminent Sunset (zero if none).
// The built-in store is folded in by callers, it never sunsets.
func (d *Dashboard) probePlacement(ctx context.Context, sess *session.Session, sha string) (have, durable, reachable []string, earliest time.Time) {
	// remoteServers folds out this instance's own service_url: it answers HEAD for its
	// own blobs, so probing it would count the local store a second time as a "remote"
	// copy (the built-in store is already counted via store.Has / it.Local).
	for _, srv := range d.remoteServers(sess.Servers) {
		present, sunset, err := blossom.HasBlob(ctx, srv, sha)
		if err != nil {
			continue // unreachable → unknown, not a confirmed gap
		}
		reachable = append(reachable, srv)
		if !present {
			continue
		}
		have = append(have, srv)
		if !sunset.IsZero() && time.Until(sunset) < sunsetSoon {
			if earliest.IsZero() || sunset.Before(earliest) {
				earliest = sunset
			}
			continue // present but expiring soon, not a durable copy
		}
		durable = append(durable, srv)
	}
	return
}

// scrubOne HEAD-probes every server for one blob, computes true placement +
// nearest Sunset, and tops it up toward the target (churn-aware: unreachable
// servers are neither counted as gaps nor used as mirror targets). A copy on a
// server advertising an imminent Sunset counts as present-now but NOT durable,
// so the blob is pre-emptively replaced before that copy expires.
func (d *Dashboard) scrubOne(ctx context.Context, sess *session.Session, t scrubTarget, target int, full bool) {
	have, durable, reachable, earliest := d.probePlacement(ctx, sess, t.Sha)
	d.verified.recordProbe(sess.Pubkey, t.Sha, have, reachable)
	local := d.store.Has(t.Sha) // the built-in store never sunsets → always durable
	rawCopies, durableCopies := len(have), len(durable)
	if local {
		rawCopies++
		durableCopies++
	}
	sunsetting := !earliest.IsZero()

	// A manual "Check & repair" (full) tops the blob up onto EVERY reachable
	// declared location, not just redundancy_target of them, someone who clicks
	// repair wants maximal durability, not the bare minimum. The background scrub
	// (full=false) only maintains the target. Health is always classified against
	// target regardless.
	repairTarget := target
	if full {
		repairTarget = len(reachable)
		if d.cfg.IsMember(sess.Pubkey) {
			repairTarget++ // the built-in store is a location too
		}
	}
	// Repair when the durable copy count is below the repair target, even if a
	// soon-to-expire copy still makes the raw count look safe (the pre-emptive case).
	repaired := false
	if rawCopies >= 1 && durableCopies < repairTarget && d.underRepairCap(sess.Pubkey) {
		it := &library.Item{SHA256: t.Sha, Type: t.Type, Servers: durable, Local: local}
		repaired = d.repairOne(ctx, sess, it, have, reachable, repairTarget)
	}
	d.recordScrub(sess.Pubkey, healthState(rawCopies, target), sunsetting, repaired)
}

func (d *Dashboard) underRepairCap(pubkey string) bool {
	d.scrubMu.Lock()
	defer d.scrubMu.Unlock()
	if run := d.scrubByPK[pubkey]; run != nil {
		return run.status.Repaired < scrubRepairCap
	}
	return true
}

func (d *Dashboard) recordScrub(pubkey, state string, sunsetting, repaired bool) {
	d.scrubMu.Lock()
	defer d.scrubMu.Unlock()
	run := d.scrubByPK[pubkey]
	if run == nil { // e.g. scrubOne driven directly (tests); create on demand
		run = &scrubRun{}
		d.scrubByPK[pubkey] = run
	}
	run.status.Checked++
	switch state {
	case healthHealthy:
		run.status.Healthy++
	case healthAtRisk:
		run.status.AtRisk++
	case healthCritical:
		run.status.Critical++
	case healthMissing:
		run.status.Missing++
	}
	if sunsetting {
		run.status.Sunsetting++
	}
	if repaired {
		run.status.Repaired++
	}
}

// repairOnRead tops up a single blob's replicas when it's opened, a passive,
// deduplicated self-heal that needs no background loop for anything you view.
// HEAD-verified and churn-aware, like the scrub, but it never touches the scrub
// counters. No-op without a signer or when the target is 1.
func (d *Dashboard) repairOnRead(sess *session.Session, sha, typ string) {
	if sess == nil || sess.Signer == nil || d.redundancyTarget() <= 1 || !isSHA256(sha) {
		return
	}
	// Dedup per member, not globally: a blob two members both hold may need topping
	// up across each member's different server set, so one member's repair must not
	// suppress another's.
	seenKey := sess.Pubkey + "|" + sha
	d.mu.Lock()
	if d.repairSeen[seenKey] {
		d.mu.Unlock()
		return
	}
	// Bound concurrent probe storms: a burst of first-views would otherwise each run a
	// full probePlacement. Take a slot without blocking; if none is free, skip WITHOUT
	// marking seen, so a later, quieter view retries this blob rather than losing it.
	select {
	case d.repairSem <- struct{}{}:
	default:
		d.mu.Unlock()
		return
	}
	if len(d.repairSeen) >= repairSeenCap {
		d.repairSeen = map[string]bool{} // bound the dedup map; see repairSeenCap
	}
	d.repairSeen[seenKey] = true
	d.mu.Unlock()
	defer func() { <-d.repairSem }()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	target := d.effectiveTarget(sess) // achievable target; see scrubOne
	have, durable, reachable, _ := d.probePlacement(ctx, sess, sha)
	d.verified.recordProbe(sess.Pubkey, sha, have, reachable)
	local := d.store.Has(sha)
	rawCopies, durableCopies := len(have), len(durable)
	if local {
		rawCopies++
		durableCopies++
	}
	if rawCopies >= 1 && durableCopies < target {
		it := &library.Item{SHA256: sha, Type: typ, Servers: durable, Local: local}
		if d.repairOne(ctx, sess, it, have, reachable, target) {
			d.invalidateCacheFor(sess.Pubkey)
		}
	}
}

// hashUniverse is every blob the user owns worth protecting, the union of the
// cross-server library, the private list, and folder membership, so the scrub
// covers blobs even on servers that don't implement /list.
func (d *Dashboard) hashUniverse(ctx context.Context, sess *session.Session) []scrubTarget {
	folderList, priv, lib := d.cachedView(ctx, sess)
	lib = d.withUnindexed(ctx, sess, lib) // loose blobs are protected too
	pubMeta := d.publicMeta(ctx, sess)    // drive-node type, for blobs a server lists without one
	seen := make(map[string]scrubTarget, len(lib.Items))
	for _, it := range lib.Items {
		seen[it.SHA256] = scrubTarget{Sha: it.SHA256, Type: effType(it.Type, pubMeta[it.SHA256].Type)}
	}
	for _, e := range priv.Entries {
		if _, ok := seen[e.SHA256]; !ok {
			seen[e.SHA256] = scrubTarget{Sha: e.SHA256, Type: e.Type}
		}
	}
	for _, f := range folderList {
		for _, sha := range f.SHAs {
			if _, ok := seen[sha]; !ok {
				seen[sha] = scrubTarget{Sha: sha, Type: pubMeta[sha].Type}
			}
		}
	}
	out := make([]scrubTarget, 0, len(seen))
	for _, t := range seen {
		out = append(out, t)
	}
	return out
}

package dashboard

import (
	"context"
	"log"
	"strconv"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/appdata"
	"hanami/internal/drive"
	"hanami/internal/eventvault"
	"hanami/internal/session"
)

// reseedCooldown throttles re-broadcasting one event to relays AFTER a relay accepted it,
// so a healthy steady state doesn't republish on every cold load. reseedRetry is the much
// shorter window charged when NO relay accepted (an outage): the next render may try again
// soon, so a recovering relay is repopulated promptly instead of waiting out the full
// cooldown per failed attempt.
const (
	reseedCooldown = 10 * time.Minute
	reseedRetry    = 30 * time.Second
)

// fetchAppDataVaulted returns app-data namespaces vault-first: the durable local copy is
// authoritative for the paint (instant, offline-capable, and signer-free), and the relays
// are reconciled behind it. So a restart, or a slow/again-down relay, never blocks reading
// the drive key (or prefs/pins): they come straight from hanami's own SQLite, and a change
// another device made lands on a later render once the background reconcile captures it. A
// namespace the vault doesn't hold yet (a fresh instance) falls back to a blocking relay
// read for that namespace, captured (signature-checked) so every later load is instant.
func (d *Dashboard) fetchAppDataVaulted(ctx context.Context, sess *session.Session, namespaces ...string) map[string]*nostr.Event {
	if d.vault == nil {
		return d.fetchAppData(ctx, sess.Relays, sess.Pubkey, namespaces...)
	}
	out := make(map[string]*nostr.Event, len(namespaces))
	var missing []string
	for _, ns := range namespaces {
		stored, err := d.vault.Get(sess.Pubkey, appdata.Kind, ns)
		if err != nil {
			log.Printf("eventvault: read %s: %v", ns, err)
		}
		if stored != nil {
			out[ns] = stored
			continue
		}
		missing = append(missing, ns)
	}
	if len(missing) > 0 {
		// Nothing durable for these yet (fresh disk): one blocking relay read so a first
		// load still resolves them, capturing each (signature-checked) so later loads serve
		// from the vault.
		relayEvs := d.fetchAppData(ctx, sess.Relays, sess.Pubkey, missing...)
		for _, ns := range missing {
			ev := relayEvs[ns]
			if ev == nil {
				continue
			}
			out[ns] = ev
			if acceptableVaultEvent(ev) {
				if e := d.vault.Put(ev, eventvault.Local); e != nil {
					log.Printf("eventvault: capture %s: %v", ns, e)
				}
			}
		}
	}
	d.reconcileAppDataAsync(sess, namespaces)
	return out
}

// reconcileAppDataAsync syncs the vault's app-data namespaces with the relays behind the
// paint (single-flight per session): a namespace the relays have fresher (another device
// wrote it) freshens the vault and refreshes the view; one the relays lost or lag on is
// re-seeded from the durable copy.
func (d *Dashboard) reconcileAppDataAsync(sess *session.Session, namespaces []string) {
	key := sess.Pubkey + "|appdata"
	if !d.beginReconcile(key) {
		return
	}
	go func() {
		defer d.endReconcile(key)
		ctx, cancel := context.WithTimeout(context.Background(), hydrateTimeout)
		defer cancel()
		if d.reconcileAppData(ctx, sess, namespaces) {
			d.refreshFromVault(sess.Pubkey)
		}
	}()
}

// reconcileAppData does the relay round-trip for reconcileAppDataAsync and returns true if
// the vault gained a newer event (so the caller can refresh the now-stale view). Read heal
// and re-seed both work off already-signed events, so neither needs the signer.
func (d *Dashboard) reconcileAppData(ctx context.Context, sess *session.Session, namespaces []string) bool {
	relayEvs := d.fetchAppData(ctx, sess.Relays, sess.Pubkey, namespaces...)
	freshened := false
	var reseed []nostr.Event
	for _, ns := range namespaces {
		relayEv := relayEvs[ns]
		stored, err := d.vault.Get(sess.Pubkey, appdata.Kind, ns)
		if err != nil {
			log.Printf("eventvault: read %s: %v", ns, err)
			continue
		}
		switch {
		case stored == nil:
			// Verify the relay event's signature before it enters the durable vault, so a
			// lying relay can't poison the system-of-record even if the pool's own
			// verification were ever disabled (defense in depth, matching the peer paths).
			if relayEv != nil && acceptableVaultEvent(relayEv) {
				if e := d.vault.Put(relayEv, eventvault.Local); e != nil {
					log.Printf("eventvault: capture %s: %v", ns, e)
				} else {
					freshened = true
				}
			}
		case relayEv == nil || stored.CreatedAt > relayEv.CreatedAt:
			reseed = append(reseed, *stored) // relays lost/lag: re-seed the durable copy
		case relayEv.CreatedAt > stored.CreatedAt:
			if acceptableVaultEvent(relayEv) { // relays ahead: freshen (signature-checked)
				if e := d.vault.Put(relayEv, eventvault.Local); e != nil {
					log.Printf("eventvault: freshen %s: %v", ns, e)
				} else {
					freshened = true
				}
			}
		}
	}
	d.reseedRelays(sess, reseed)
	return freshened
}

// fetchDriveNodesVaulted returns the drive's nodes vault-first: the durable local copy is
// authoritative for the paint (instant, offline-capable), and the relays are reconciled
// behind it. So a restart, or a slow/again-down relay, never blanks the drive: it renders
// from hanami's own SQLite immediately (every node the user writes is captured there before
// it ever reaches a relay, see publish), and a change made on another device (or a node a
// relay ran ahead on) lands on a later render once the background reconcile captures it. An
// empty vault (a fresh instance that hasn't captured the drive yet) falls back to a
// blocking relay read for this one paint, capturing it so every later load is instant.
func (d *Dashboard) fetchDriveNodesVaulted(ctx context.Context, sess *session.Session) []*nostr.Event {
	if d.vault == nil {
		return d.fetchDriveNodes(ctx, sess.Relays, sess.Pubkey)
	}
	stored, err := d.vault.AllFor(sess.Pubkey, eventvault.Local, drive.NodeKind)
	if err != nil {
		log.Printf("eventvault: load nodes: %v", err)
	}
	if len(stored) == 0 {
		// Nothing durable yet: a first load on a fresh disk. Do the blocking relay read so
		// the user still sees their drive, capturing it (signature-checked) so the next load
		// is served from the vault.
		relayEvs := d.fetchDriveNodes(ctx, sess.Relays, sess.Pubkey)
		var fresh []*nostr.Event
		for _, ev := range relayEvs {
			if ev != nil && acceptableVaultEvent(ev) {
				fresh = append(fresh, ev)
			}
		}
		if len(fresh) > 0 {
			if e := d.vault.PutMany(fresh); e != nil {
				log.Printf("eventvault: capture nodes: %v", e)
			}
		}
		return relayEvs
	}
	d.reconcileDriveNodesAsync(sess)
	return stored
}

// reconcileDriveNodesAsync syncs the vault's drive nodes with the relays behind the paint
// (single-flight per session): a node the relays have newer (a change from another device)
// is captured into the vault and the view refreshed; a node the relays lost or lag on is
// re-seeded from the durable copy.
func (d *Dashboard) reconcileDriveNodesAsync(sess *session.Session) {
	key := sess.Pubkey + "|nodes"
	if !d.beginReconcile(key) {
		return
	}
	go func() {
		defer d.endReconcile(key)
		ctx, cancel := context.WithTimeout(context.Background(), hydrateTimeout)
		defer cancel()
		if d.reconcileDriveNodes(ctx, sess) {
			d.refreshFromVault(sess.Pubkey)
		}
	}()
}

// reconcileDriveNodes does the relay round-trip for reconcileDriveNodesAsync and returns
// true if the vault gained a newer node (so the caller can refresh the now-stale view).
func (d *Dashboard) reconcileDriveNodes(ctx context.Context, sess *session.Session) bool {
	relayEvs := d.fetchDriveNodes(ctx, sess.Relays, sess.Pubkey)
	stored, err := d.vault.AllFor(sess.Pubkey, eventvault.Local, drive.NodeKind)
	if err != nil {
		log.Printf("eventvault: load nodes: %v", err)
	}
	storedByID := make(map[string]*nostr.Event, len(stored))
	for _, sv := range stored {
		storedByID[sv.Tags.GetD()] = sv
	}
	byID := make(map[string]*nostr.Event, len(relayEvs))
	for _, ev := range relayEvs {
		if ev == nil {
			continue
		}
		id := ev.Tags.GetD()
		if cur, ok := byID[id]; !ok || ev.CreatedAt > cur.CreatedAt {
			byID[id] = ev
		}
	}
	// Capture the delta the relays are ahead on (a node another device wrote), in one
	// transaction, off the render's hot path.
	var fresh []*nostr.Event
	for id, ev := range byID {
		if sv := storedByID[id]; sv == nil || ev.CreatedAt > sv.CreatedAt {
			if acceptableVaultEvent(ev) { // signature-check before the durable capture (defense in depth)
				fresh = append(fresh, ev)
			}
		}
	}
	freshened := false
	if len(fresh) > 0 {
		if e := d.vault.PutMany(fresh); e != nil {
			log.Printf("eventvault: capture nodes: %v", e)
		} else {
			freshened = true
		}
	}
	// Heal: re-seed any node the relays lost or lag on from the durable copy.
	var reseed []nostr.Event
	for _, sv := range stored {
		id := sv.Tags.GetD()
		if cur, ok := byID[id]; !ok || sv.CreatedAt > cur.CreatedAt {
			reseed = append(reseed, *sv)
		}
	}
	d.reseedRelays(sess, reseed)
	return freshened
}

// beginReconcile single-flights a background relay reconcile under key ("<pubkey>|nodes"
// or "<pubkey>|appdata") so overlapping vault-first renders don't each spawn a relay
// sweep. The caller must endReconcile when the goroutine finishes.
func (d *Dashboard) beginReconcile(key string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.reconcileInflight[key] {
		return false
	}
	d.reconcileInflight[key] = true
	return true
}

func (d *Dashboard) endReconcile(key string) {
	d.mu.Lock()
	d.reconcileInflight[key] = false
	d.mu.Unlock()
}

// refreshFromVault stale-marks the cached view and drops the cached drive-node set, so the
// next render rebuilds the tree from the freshened vault (a change reconciled in from the
// relays) while still serving the last-good view instantly in the meantime. Unlike a write
// (which keeps the node cache, its pending overlay carrying the change), a reconcile has no
// overlay, so the stale node cache must be dropped for the change to surface.
func (d *Dashboard) refreshFromVault(pubkey string) {
	d.mu.Lock()
	if c, ok := d.cache[pubkey]; ok {
		c.at = time.Time{} // zero time → not fresh → cachedView serves stale + kicks a background refresh
		d.cache[pubkey] = c
	}
	delete(d.driveNodes, pubkey)
	d.mu.Unlock()
}

// reseedRelays re-broadcasts already-signed vault events the relays were missing or
// stale on, in the background, so a relay that lost the drive index or key gets it
// back. The events keep their original signature and created_at (no re-sign), so an
// addressable-replaceable relay accepts them and a relay already holding a newer copy
// ignores them. A per-event cooldown stops a permanently-lost node from being
// republished on every cold load. Needs a live pool and the user's relays.
func (d *Dashboard) reseedRelays(sess *session.Session, evs []nostr.Event) {
	if len(evs) == 0 || sess == nil || d.pool == nil || len(sess.Relays) == 0 {
		return
	}
	now := time.Now()
	type item struct {
		key string
		ev  nostr.Event
	}
	var due []item
	d.reseedMu.Lock()
	for _, ev := range evs {
		k := sess.Pubkey + "|" + strconv.Itoa(ev.Kind) + ":" + ev.Tags.GetD()
		if next, ok := d.reseededAt[k]; ok && now.Before(next) {
			continue
		}
		// Charge only the SHORT retry window now; the full cooldown is charged below,
		// on an ACCEPTED publish. Charging the full cooldown up front, unverified, meant
		// that during a relay outage each failed reseed silently deferred the next real
		// attempt by the whole cooldown, hollowing out the durability mechanism the async
		// drive publish leans on.
		d.reseededAt[k] = now.Add(reseedRetry)
		due = append(due, item{key: k, ev: ev})
	}
	d.reseedMu.Unlock()
	if len(due) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		for _, it := range due {
			accepted := false
			for res := range d.pool.PublishMany(ctx, sess.Relays, it.ev) {
				if res.Error == nil {
					accepted = true // a relay took (or already had a newer copy of) the event
				}
			}
			if accepted {
				d.reseedMu.Lock()
				d.reseededAt[it.key] = time.Now().Add(reseedCooldown)
				d.reseedMu.Unlock()
			}
		}
	}()
}

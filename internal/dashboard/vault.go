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

// reseedCooldown throttles re-broadcasting one event to relays, so a node genuinely
// lost from every relay (relays that keep rejecting it) doesn't get republished on
// every cold load forever.
const reseedCooldown = 10 * time.Minute

// fetchAppDataVaulted loads app-data namespaces from relays, then reconciles the
// result with the durable vault (newest-wins). A namespace the relays lost or lag on
// is served from the vault and re-broadcast to relays in the background; a namespace
// the relays have fresher (e.g. another device just wrote it) refreshes the vault.
// Read heal and re-seed both work off already-signed events, so neither needs the
// signer; a signer-less session still sees and re-seeds its vaulted drive.
func (d *Dashboard) fetchAppDataVaulted(ctx context.Context, sess *session.Session, namespaces ...string) map[string]*nostr.Event {
	evs := d.fetchAppData(ctx, sess.Relays, sess.Pubkey, namespaces...)
	if d.vault == nil {
		return evs
	}
	var reseed []nostr.Event
	for _, ns := range namespaces {
		relayEv := evs[ns]
		stored, err := d.vault.Get(sess.Pubkey, appdata.Kind, ns)
		if err != nil {
			log.Printf("eventvault: read %s: %v", ns, err)
			continue
		}
		if stored == nil {
			// Verify the relay event's signature before it enters the durable vault, so a
			// lying relay can't poison the system-of-record even if the pool's own
			// verification were ever disabled (defense in depth, matching the peer paths).
			if relayEv != nil && acceptableVaultEvent(relayEv) {
				if e := d.vault.Put(relayEv, eventvault.Local); e != nil {
					log.Printf("eventvault: capture %s: %v", ns, e)
				}
			}
			continue
		}
		switch {
		case relayEv == nil || stored.CreatedAt > relayEv.CreatedAt:
			evs[ns] = stored // heal the read from the durable copy
			reseed = append(reseed, *stored)
		case relayEv.CreatedAt > stored.CreatedAt:
			if acceptableVaultEvent(relayEv) { // relays ahead: freshen (signature-checked)
				if e := d.vault.Put(relayEv, eventvault.Local); e != nil {
					log.Printf("eventvault: freshen %s: %v", ns, e)
				}
			}
		}
	}
	d.reseedRelays(sess, reseed)
	return evs
}

// fetchDriveNodesVaulted loads the drive's nodes from relays, captures only the ones
// new or newer than the vault (the delta, in one transaction, off the render's hot
// path), then heals the set with any node the vault holds that the relays lost or lag
// on, re-seeding those to relays. So a relay that dropped part (or all) of the drive
// index is transparently backfilled from hanami's own durable copy on the next load.
func (d *Dashboard) fetchDriveNodesVaulted(ctx context.Context, sess *session.Session) []*nostr.Event {
	relayEvs := d.fetchDriveNodes(ctx, sess.Relays, sess.Pubkey)
	if d.vault == nil {
		return relayEvs
	}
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
	// Capture only the delta the relays are ahead on (steady state is empty, so no
	// write burst on the common cold render).
	var fresh []*nostr.Event
	for id, ev := range byID {
		if sv := storedByID[id]; sv == nil || ev.CreatedAt > sv.CreatedAt {
			if acceptableVaultEvent(ev) { // signature-check before the durable capture (defense in depth)
				fresh = append(fresh, ev)
			}
		}
	}
	if len(fresh) > 0 {
		if e := d.vault.PutMany(fresh); e != nil {
			log.Printf("eventvault: capture nodes: %v", e)
		}
	}
	// Heal: pull in any node the relays lost or lag on, and re-seed those.
	var reseed []nostr.Event
	for _, sv := range stored {
		id := sv.Tags.GetD()
		if cur, ok := byID[id]; !ok || sv.CreatedAt > cur.CreatedAt {
			byID[id] = sv
			reseed = append(reseed, *sv)
		}
	}
	d.reseedRelays(sess, reseed)
	out := make([]*nostr.Event, 0, len(byID))
	for _, ev := range byID {
		out = append(out, ev)
	}
	return out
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
	var due []nostr.Event
	d.reseedMu.Lock()
	for _, ev := range evs {
		k := sess.Pubkey + "|" + strconv.Itoa(ev.Kind) + ":" + ev.Tags.GetD()
		if last, ok := d.reseededAt[k]; ok && now.Sub(last) < reseedCooldown {
			continue
		}
		d.reseededAt[k] = now
		due = append(due, ev)
	}
	d.reseedMu.Unlock()
	if len(due) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		for _, ev := range due {
			for res := range d.pool.PublishMany(ctx, sess.Relays, ev) {
				_ = res // best-effort; a relay that rejects (older/duplicate) is fine
			}
		}
	}()
}

package dashboard

import (
	"context"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/appdata"
	"hanami/internal/drive"
	"hanami/internal/session"
)

// fetchAppDataVaulted loads app-data namespaces from relays, then reconciles the
// result with the durable vault (newest-wins). A namespace the relays lost or lag on
// is served from the vault and re-published to relays in the background; a namespace
// the relays have fresher (e.g. another device just wrote it) refreshes the vault.
// Read heal needs no signer, so even a signer-less session sees its vaulted drive;
// the re-seed needs one and is skipped without it.
func (d *Dashboard) fetchAppDataVaulted(ctx context.Context, sess *session.Session, namespaces ...string) map[string]*nostr.Event {
	evs := d.fetchAppData(ctx, sess.Relays, sess.Pubkey, namespaces...)
	if d.vault == nil {
		return evs
	}
	var reseed []nostr.Event
	for _, ns := range namespaces {
		relayEv := evs[ns]
		stored, err := d.vault.Get(sess.Pubkey, appdata.Kind, ns)
		if err != nil || stored == nil {
			if relayEv != nil {
				_ = d.vault.Put(relayEv) // first sight from a relay: capture it
			}
			continue
		}
		switch {
		case relayEv == nil || stored.CreatedAt > relayEv.CreatedAt:
			evs[ns] = stored // heal the read from the durable copy
			reseed = append(reseed, *stored)
		case relayEv.CreatedAt > stored.CreatedAt:
			_ = d.vault.Put(relayEv) // relays are ahead: freshen the vault
		}
	}
	d.reseedRelays(sess, reseed)
	return evs
}

// fetchDriveNodesVaulted loads the drive's nodes from relays, freshens the vault with
// anything the relays have, then heals the set with any node the vault holds that the
// relays lost or lag on, re-seeding those to relays in the background. So a relay that
// dropped part (or all) of the drive index is transparently backfilled from hanami's
// own durable copy on the next load.
func (d *Dashboard) fetchDriveNodesVaulted(ctx context.Context, sess *session.Session) []*nostr.Event {
	relayEvs := d.fetchDriveNodes(ctx, sess.Relays, sess.Pubkey)
	if d.vault == nil {
		return relayEvs
	}
	byID := map[string]*nostr.Event{}
	for _, ev := range relayEvs {
		if ev == nil {
			continue
		}
		id := ev.Tags.GetD()
		if cur, ok := byID[id]; !ok || ev.CreatedAt > cur.CreatedAt {
			byID[id] = ev
		}
		_ = d.vault.Put(ev) // capture/freshen (newest-wins ignores an older copy)
	}
	stored, _ := d.vault.AllFor(sess.Pubkey, drive.NodeKind)
	var reseed []nostr.Event
	for _, sv := range stored {
		id := sv.Tags.GetD()
		if cur, ok := byID[id]; !ok || sv.CreatedAt > cur.CreatedAt {
			byID[id] = sv // heal: the vault has a node (or a newer version) the relays don't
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
// ignores them. Needs a live pool and the user's relays; a read-only load just skips.
func (d *Dashboard) reseedRelays(sess *session.Session, evs []nostr.Event) {
	if len(evs) == 0 || sess == nil || d.pool == nil || len(sess.Relays) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		for _, ev := range evs {
			for res := range d.pool.PublishMany(ctx, sess.Relays, ev) {
				_ = res // best-effort; a relay that rejects (older/duplicate) is fine
			}
		}
	}()
}

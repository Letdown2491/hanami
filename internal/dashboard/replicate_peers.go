package dashboard

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hanami/internal/blossom"
	"hanami/internal/signer"
)

// peersSectionData drives the "peers-oob" template fragment rendered by the live
// poll (PeersPoll). The full sidebar renders the Peers section from libraryData
// directly; this carries the same field names so the shared "peers-body"
// sub-template works for both.
type peersSectionData struct {
	Peers         []navPeer
	Collapsed     map[string]bool
	PeersPollHref string
}

// PeersPoll is the Peers section's live change-check: it returns 204 (no swap)
// while the backup status is unchanged, else re-renders the section so the
// sidebar percentages update without a page reload (see the seal line for the
// same pattern). Cheap: in-memory status + a tiny fragment.
func (d *Dashboard) PeersPoll(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	if !d.cfg.IsOwner(sess.Pubkey) { // peers are owner-only; don't leak topology to members
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ver := d.peerStatVersion()
	if since, _ := strconv.Atoi(r.URL.Query().Get("v")); since == ver {
		w.WriteHeader(http.StatusNoContent) // no change: the h-swap="none" poller ignores this
		return
	}
	// Changed: OOB-refresh the Peers section's contents (and the poller, whose URL
	// carries the new version so the next poll compares against it).
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.library.ExecuteTemplate(w, "peers-oob", peersSectionData{
		Peers:         d.navPeers(),
		Collapsed:     readSidebarCollapsed(r),
		PeersPollHref: fmt.Sprintf("/peers-poll?v=%d", ver),
	})
}

const (
	// peerReplicateInterval is how often the background peer-backup pass runs.
	// Peers are a durability tier, so a relaxed cadence is fine; HEAD-before-push
	// keeps a pass cheap once a peer is caught up.
	peerReplicateInterval = 30 * time.Minute
	// peerPushCap bounds the blobs attempted (pushed or failed) to one peer in a
	// single pass, so a large library backs up over several passes instead of one
	// big burst. Blobs the peer already has (per its /list) don't count against it.
	peerPushCap = 200
)

// peerBackup is the replication driver's last-known status for one peer: how many
// of the instance's local blobs are confirmed present, out of how many, and
// whether the peer answered at all. Surfaced in the sidebar + Settings.
type peerBackup struct {
	Present   int
	Total     int
	Reachable bool
	When      time.Time
}

// synced reports whether the peer holds every local blob (an empty library, Total
// == 0, counts as synced when reachable). Shared by the sidebar + settings views
// so they can't drift.
func (b peerBackup) synced() bool { return b.Reachable && b.Present >= b.Total }

// pct is the backed-up percentage (100 when there's nothing to back up).
func (b peerBackup) pct() int {
	if b.Total <= 0 {
		return 100
	}
	return b.Present * 100 / b.Total
}

func (d *Dashboard) setPeerStatus(url string, st peerBackup) {
	d.peerStatMu.Lock()
	defer d.peerStatMu.Unlock()
	d.peerStat[normalizeServer(url)] = st
	d.peerStatVer++
}

func (d *Dashboard) getPeerStatus(url string) (peerBackup, bool) {
	d.peerStatMu.Lock()
	defer d.peerStatMu.Unlock()
	st, ok := d.peerStat[normalizeServer(url)]
	return st, ok
}

// deletePeerStatus drops a peer's cached status (on removal), so it doesn't leak
// or briefly show a stale percentage if the same URL is re-added.
func (d *Dashboard) deletePeerStatus(url string) {
	d.peerStatMu.Lock()
	defer d.peerStatMu.Unlock()
	delete(d.peerStat, normalizeServer(url))
	d.peerStatVer++
}

// peerStatVersion is the current status revision; /peers-poll compares it to the
// caller's to decide whether anything changed (else 204, no swap).
func (d *Dashboard) peerStatVersion() int {
	d.peerStatMu.Lock()
	defer d.peerStatMu.Unlock()
	return d.peerStatVer
}

// touchPeerStat bumps the revision without a status write, so a peer add/remove
// is reflected by the live poll promptly (not only on the next backup pass).
func (d *Dashboard) touchPeerStat() {
	d.peerStatMu.Lock()
	defer d.peerStatMu.Unlock()
	d.peerStatVer++
}

// kickPeerReplication nudges the background driver to run a pass now (e.g. right
// after a peer is added), coalescing so repeated nudges collapse to one.
func (d *Dashboard) kickPeerReplication() {
	select {
	case d.peerWake <- struct{}{}:
	default:
	}
}

// RunPeerReplication periodically backs the instance's local blobs up to every
// configured peer, signing with the node key so it runs without a user session
// (and never triggers a signer prompt). Launched once at startup; runs until ctx
// is cancelled. A no-op when there is no node key.
//
// It preserves peer isolation: the bytes are streamed from this instance (the
// sole bridge), never by handing the peer a source URL that could be a public
// kind:10063 server. A peer accepts the backup once it has authorized this
// instance's node key (surfaced in Settings > Peers).
func (d *Dashboard) RunPeerReplication(ctx context.Context) {
	s := d.cfg.InstanceSigner()
	if s == nil {
		return
	}
	// First pass a couple of minutes after boot (once discovery + session restore
	// have settled), then on a relaxed interval or whenever nudged.
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.peerWake:
			d.replicateToPeersOnce(ctx, s)
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(peerReplicateInterval)
		case <-timer.C:
			d.replicateToPeersOnce(ctx, s)
			timer.Reset(peerReplicateInterval)
		}
	}
}

// replicateToPeersOnce pushes every local blob a peer is missing to that peer,
// once, and records each peer's backup status. It gets the peer's existing set in
// ONE request (GET /list for our node key) instead of a HEAD per blob, so a
// caught-up peer costs one request per pass rather than N; only the blobs the peer
// is missing are HEAD-then-pushed. Bounded (peerPushCap), idempotent, and
// resilient: a failing peer or blob is counted and skipped, never fatal.
func (d *Dashboard) replicateToPeersOnce(ctx context.Context, s signer.Signer) {
	peers := d.peerList()
	if len(peers) == 0 {
		return
	}
	// Back up only blobs a member/owner holds. Excluding blobs whose sole owners are
	// backup-peer node keys stops us re-replicating one peer's deposits outward to
	// every other peer (bandwidth amplification + misattribution under our key).
	peerKeys := make([]string, 0, len(peers))
	for _, p := range peers {
		if pk := p.Pubkey(); pk != "" {
			peerKeys = append(peerKeys, pk)
		}
	}
	blobs := d.store.AllOwnedOutside(peerKeys)
	node := s.PublicKey()
	moreWork := false
	for _, p := range peers {
		if ctx.Err() != nil {
			return
		}
		if p.URL == "" {
			continue // inbound-only peer (accept its backups, but nothing to push to)
		}
		// Back up the drive index (DK + nodes) to the peer first: it's tiny next to the
		// blobs and it's the part whose loss is unrecoverable, so it should never wait
		// behind a long blob backlog.
		d.replicateEventsToPeer(ctx, s, p.URL)
		have, reachable, lastErr := d.peerHave(ctx, s, p.URL, node)
		present, pushed, failed := 0, 0, 0
		// Skip the push loop for a peer that didn't answer: a HEAD/push per blob against a
		// down peer is pure waste (its unreachable status is recorded below regardless).
		for i := 0; reachable && i < len(blobs); i++ {
			if ctx.Err() != nil {
				return
			}
			b := blobs[i]
			if have[strings.ToLower(b.SHA256)] {
				present++
				continue // peer already lists it
			}
			// Cap PUSHES (real bandwidth), not HEAD confirmations: a peer that holds a blob
			// but omits it from /list (BUD-12 permits this) is confirmed present here without
			// spending the cap, so it can't get stuck "perpetually behind" nor re-spend the
			// whole cap re-verifying the same prefix every pass.
			if pushed >= peerPushCap {
				moreWork = true // genuine push backlog remains; continue next pass
				break
			}
			copied, r, err := d.replicateToPeer(ctx, s, p.URL, b.SHA256, b.Type)
			switch {
			case err != nil && !r:
				reachable, lastErr = false, err // peer went unreachable mid-pass: stop hammering it
			case err != nil:
				lastErr = err
				failed++
			case copied:
				pushed++
				present++
			default: // /list under-reported it, but HEAD found it present
				present++
			}
			// Publish progress mid-pass while actively pushing, so the sidebar climbs.
			if pushed > 0 && pushed%25 == 0 {
				d.setPeerStatus(p.URL, peerBackup{Present: present, Total: len(blobs), Reachable: true, When: time.Now()})
			}
		}
		d.setPeerStatus(p.URL, peerBackup{Present: present, Total: len(blobs), Reachable: reachable, When: time.Now()})
		if reachable {
			log.Printf("peer-backup: %s: %d/%d backed up (pushed %d, %d failed)", p.URL, present, len(blobs), pushed, failed)
		} else if lastErr != nil {
			log.Printf("peer-backup: %s: unreachable: %v", p.URL, lastErr)
		} else {
			log.Printf("peer-backup: %s: unreachable", p.URL)
		}
	}
	if moreWork {
		d.kickPeerReplication()
	}
}

// peerHave lists the blobs the peer already holds for our node key (one signed
// GET /list instead of a HEAD per blob), returning the sha set and whether the
// peer answered. A /list that fails with an HTTP status still counts as reachable
// (the peer responded, e.g. it hasn't authorized our node key yet); only a
// transport failure reads as unreachable.
func (d *Dashboard) peerHave(ctx context.Context, s signer.Signer, peer, node string) (map[string]bool, bool, error) {
	descs, err := blossom.ListServer(ctx, peer, node, s, blossom.PeerClient())
	if err != nil {
		return map[string]bool{}, httpResponded(err), err
	}
	have := make(map[string]bool, len(descs))
	for _, bd := range descs {
		have[strings.ToLower(bd.SHA256)] = true
	}
	return have, true, nil
}

// httpResponded reports whether err came from an HTTP status response (the peer
// answered, so it's reachable) rather than a transport failure (down). The
// blossom client formats status errors with "HTTP <code>".
func httpResponded(err error) bool {
	return err != nil && strings.Contains(err.Error(), "HTTP")
}

// replicateToPeer ensures one local blob exists on a peer, streaming the bytes
// itself so no source URL is disclosed to the peer (isolation). Returns copied =
// true when it actually uploaded (false when the peer already had it), and
// reachable = true if the peer answered at all (even to refuse). Signed with the
// node key s.
func (d *Dashboard) replicateToPeer(ctx context.Context, s signer.Signer, peer, sha, typ string) (copied, reachable bool, err error) {
	present, _, herr := blossom.HasBlob(ctx, peer, sha, blossom.PeerClient())
	if herr == nil {
		reachable = true
		if present {
			return false, true, nil
		}
	} else if httpResponded(herr) {
		reachable = true
	}
	// Read the bytes from the local store (servers=nil: never pull from, or hand
	// the peer, a public server).
	data, ferr := blossom.FetchBlob(ctx, d.store, nil, sha, s)
	if ferr != nil {
		return false, reachable, errNotStored
	}
	if typ == "" {
		typ = sniffType(data)
	}
	if _, uerr := blossom.Upload(ctx, peer, data, typ, s, blossom.PeerClient()); uerr != nil {
		if httpResponded(uerr) {
			reachable = true
		}
		return false, reachable, uerr
	}
	return true, true, nil
}

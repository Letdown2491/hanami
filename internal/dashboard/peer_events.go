package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/appdata"
	"hanami/internal/blossom"
	"hanami/internal/drive"
	"hanami/internal/eventvault"
	"hanami/internal/signer"
)

// peerVaultRowCap bounds how many event rows one source (peer node key) may store
// here, so an authorized-but-hostile peer can't fill the disk. Generous enough for a
// very large drive; mirrors the intent of the blob peer quota.
const peerVaultRowCap = 200000

// peerEventBatchCap bounds events accepted in one POST, so a single request can't force
// a burst of tens of thousands of signature verifications.
const peerEventBatchCap = 5000

// maxVaultedEventContent caps the encrypted-content size of a single vaulted event.
// A drive node is a few KB; an app-data event (prefs/pins) is at most tens of KB.
// This rejects an absurdly large event before it's durably stored, so an authorized
// peer can't burn disk with a handful of multi-MB events under the row cap.
const maxVaultedEventContent = 512 << 10 // 512 KiB

// acceptableVaultEvent reports whether ev may be durably vaulted: a non-nil event
// of a vaulted kind, within the per-event size cap, with a verifying signature.
// Shared by the peer-POST and restore-pull ingest paths.
func acceptableVaultEvent(ev *nostr.Event) bool {
	if ev == nil || !vaultedKind(ev.Kind) || len(ev.Content) > maxVaultedEventContent {
		return false
	}
	ok, _ := ev.CheckSignature()
	return ok
}

// vaultedKind reports whether an event kind is durably vaulted: NIP-78 app-data (the
// drive key AND the rest, prefs/pins/server-names, which get free durability) and
// drive nodes. Bounds what a peer may deposit and what this instance captures.
func vaultedKind(k int) bool { return k == appdata.Kind || k == drive.NodeKind }

// eventKey identifies a replaceable event within one owner: kind + d-tag.
func eventKey(ev *nostr.Event) string { return strconv.Itoa(ev.Kind) + ":" + ev.Tags.GetD() }

// peerAuthed verifies a request carries a valid Blossom (kind 24242) auth signed by a
// node key this instance has authorized as a peer (or a member), and returns that
// pubkey. The node key is distinct from the drive-event owners, and it is the "source"
// a peer's backups are stored and served under. The token must also be meant for this
// server and this action (`list` to read, `upload` to store), or another peer that
// received one could replay it here as the peer that signed it.
func (d *Dashboard) peerAuthed(w http.ResponseWriter, r *http.Request) (string, bool) {
	auth, err := blossom.ParseAuth(r.Header.Get("Authorization"))
	if err != nil || auth == nil {
		http.Error(w, "authorization required: sign a Blossom (kind 24242) event", http.StatusUnauthorized)
		return "", false
	}
	if d.tokenAudienceMismatch(auth) {
		http.Error(w, errForeignAudience, http.StatusUnauthorized)
		return "", false
	}
	verb := "upload"
	if r.Method == http.MethodGet {
		verb = "list"
	}
	if auth.Tags.FindWithValue("t", verb) == nil {
		http.Error(w, "authorization must be a t="+verb+" token", http.StatusForbidden)
		return "", false
	}
	// Authorized PEERS only, not members. The drive-event backup protocol is
	// node-to-node (each instance signs with its own node key, which the other has
	// authorized as a peer); a member never has a legitimate reason to push/pull a
	// backup batch, and admitting them let a whitelisted member fill vault rows
	// under their own source (a per-member storage-DoS).
	if !d.cfg.IsAuthorizedPeer(auth.PubKey) {
		http.Error(w, "not an authorized peer of this server", http.StatusForbidden)
		return "", false
	}
	return auth.PubKey, true
}

// PeerEvents is the peer-facing drive-event backup endpoint (node-key authed):
//   - GET  /peer/events?owner=<pubkey> serves ONLY the events the requesting peer
//     itself pushed here for that owner (source-scoped), for its restore pull or diff.
//   - POST /peer/events stores a batch a peer backs up here under that peer's source;
//     each event is verified (owner signature, a vaulted kind) and the peer's total is
//     quota'd, so an authorized peer can only deposit real events, bounded.
func (d *Dashboard) PeerEvents(w http.ResponseWriter, r *http.Request) {
	peer, ok := d.peerAuthed(w, r)
	if !ok {
		return
	}
	if d.vault == nil {
		http.Error(w, "vault unavailable", http.StatusServiceUnavailable)
		return
	}
	switch r.Method {
	case http.MethodGet:
		owner := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("owner")))
		if !isSHA256(owner) { // a pubkey is 64 lowercase hex, same shape as a sha
			http.Error(w, "bad owner", http.StatusBadRequest)
			return
		}
		evs, err := d.vault.AllFor(owner, peer) // scoped to what THIS peer pushed
		if err != nil {
			http.Error(w, "vault error", http.StatusInternalServerError)
			return
		}
		if evs == nil {
			evs = []*nostr.Event{}
		}
		w.Header().Set("content-type", "application/json")
		_ = json.NewEncoder(w).Encode(evs)
	case http.MethodPost:
		var evs []*nostr.Event
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(&evs); err != nil {
			http.Error(w, "invalid body (need a JSON array of events)", http.StatusBadRequest)
			return
		}
		if len(evs) > peerEventBatchCap {
			http.Error(w, "batch too large", http.StatusRequestEntityTooLarge)
			return
		}
		if n, err := d.vault.Count(peer); err == nil && n >= peerVaultRowCap {
			http.Error(w, "peer storage quota reached", http.StatusInsufficientStorage)
			return
		}
		stored := 0
		for _, ev := range evs {
			if !acceptableVaultEvent(ev) { // vaulted kind, size-capped, signature verifies
				continue
			}
			if err := d.vault.Put(ev, peer); err == nil { // stored under the peer's source
				stored++
			}
		}
		w.Header().Set("content-type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int{"stored": stored})
	default:
		http.Error(w, "peer/events accepts GET or POST", http.StatusMethodNotAllowed)
	}
}

// peerEvents fetches the drive events a peer holds for one owner (its GET
// /peer/events), signed with our node key. Returns the events and whether the peer was
// reachable (answered at all), so a restore can tell "confirmed empty" from "couldn't
// check" and not latch on a transient outage.
func (d *Dashboard) peerEvents(ctx context.Context, s signer.Signer, peerURL, owner string) ([]*nostr.Event, bool) {
	u := strings.TrimRight(peerURL, "/") + "/peer/events?owner=" + owner
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, false
	}
	hdr, err := blossom.AuthHeader(ctx, s, "list", peerURL, "")
	if err != nil {
		return nil, false
	}
	req.Header.Set("Authorization", hdr)
	resp, err := blossom.PeerClient().Do(req)
	if err != nil {
		return nil, false // transport failure: not reachable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, true // answered (reachable), just no data / refused
	}
	var evs []*nostr.Event
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&evs); err != nil {
		return nil, true
	}
	return evs, true
}

// pushEventsToPeer sends a batch of drive events to a peer's POST /peer/events, signed
// with our node key.
func (d *Dashboard) pushEventsToPeer(ctx context.Context, s signer.Signer, peerURL string, evs []*nostr.Event) error {
	body, err := json.Marshal(evs)
	if err != nil {
		return err
	}
	u := strings.TrimRight(peerURL, "/") + "/peer/events"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	hdr, err := blossom.AuthHeader(ctx, s, "upload", peerURL, "")
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", hdr)
	req.Header.Set("content-type", "application/json")
	resp, err := blossom.PeerClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("peer events push: HTTP %d", resp.StatusCode)
	}
	return nil
}

// replicateEventsToPeer backs this instance's own vaulted drive events up to one peer:
// for each owner, it fetches what the peer already holds (for us), then pushes only the
// events the peer is missing or stale on (newest-wins). Logs a one-line result so the
// operator can see the index backup is happening, mirroring the blob path.
func (d *Dashboard) replicateEventsToPeer(ctx context.Context, s signer.Signer, peerURL string) {
	if d.vault == nil {
		return
	}
	owners, err := d.vault.Owners()
	if err != nil {
		return
	}
	pushed, failed := 0, 0
	for _, owner := range owners {
		if ctx.Err() != nil {
			return
		}
		mine, err := d.vault.AllFor(owner, eventvault.Local)
		if err != nil || len(mine) == 0 {
			continue
		}
		peerHas, _ := d.peerEvents(ctx, s, peerURL, owner)
		have := map[string]nostr.Timestamp{}
		for _, ev := range peerHas {
			if ev != nil {
				have[eventKey(ev)] = ev.CreatedAt
			}
		}
		var toPush []*nostr.Event
		for _, ev := range mine {
			if ev.CreatedAt > have[eventKey(ev)] {
				toPush = append(toPush, ev)
			}
		}
		if len(toPush) > 0 {
			if err := d.pushEventsToPeer(ctx, s, peerURL, toPush); err != nil {
				failed += len(toPush)
			} else {
				pushed += len(toPush)
			}
		}
	}
	if pushed > 0 || failed > 0 {
		log.Printf("peer-backup: %s: drive index %d event(s) pushed, %d failed", peerURL, pushed, failed)
	}
}

// restoreFromPeers pulls one owner's drive events back from peers into the vault, for
// when this instance has lost its local copy (a fresh disk). Returns whether anything
// was restored, and whether the outcome is DEFINITIVE (every backup peer answered, so
// "nothing found" is trustworthy rather than a transient outage). Each event is
// re-verified before it enters the vault as this instance's own copy.
func (d *Dashboard) restoreFromPeers(ctx context.Context, owner string) (restored, definitive bool) {
	if d.vault == nil {
		return false, false
	}
	s := d.cfg.InstanceSigner()
	if s == nil {
		return false, false
	}
	urlPeers, reachable := 0, 0
	for _, p := range d.peerList() {
		if p.URL == "" || ctx.Err() != nil {
			continue
		}
		urlPeers++
		evs, ok := d.peerEvents(ctx, s, p.URL, owner)
		if ok {
			reachable++
		}
		for _, ev := range evs {
			if !acceptableVaultEvent(ev) {
				continue
			}
			// We are restoring THIS owner's drive: only events the owner themselves
			// signed belong. A hostile peer answering our pull could otherwise return
			// events validly signed by attacker-controlled keys, which we'd store as
			// Local rows (never surfaced in the owner's drive, but unbounded disk junk).
			if ev.PubKey != owner {
				continue
			}
			if err := d.vault.Put(ev, eventvault.Local); err != nil {
				log.Printf("eventvault: restore put: %v", err)
			} else {
				restored = true
			}
		}
	}
	definitive = urlPeers > 0 && reachable == urlPeers
	return restored, definitive
}

// hasBackupPeers reports whether any peer has an outbound URL (a peer we can pull a
// restore from). Drives the ensureDriveKey guard: don't mint a fresh drive key while a
// drive might still exist on a backup peer we haven't been able to check.
func (d *Dashboard) hasBackupPeers() bool {
	for _, p := range d.peerList() {
		if p.URL != "" {
			return true
		}
	}
	return false
}

// restoreRetryCooldown throttles restore retries so that, while backup peers are
// unreachable on a fresh disk, loadDriveKey (which runs on every render) doesn't re-pull
// from peers on every single render.
const restoreRetryCooldown = 30 * time.Second

// shouldRestore decides whether to attempt a peer restore for owner now: only when
// backup peers exist, no definitive outcome has been reached, no attempt is already in
// flight (single-flight, so concurrent loads don't stampede the peers), and the last
// attempt was not within the cooldown. It marks an attempt in flight; the caller must
// call finishRestore.
func (d *Dashboard) shouldRestore(owner string) bool {
	if !d.hasBackupPeers() {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.restoreDone[owner] || d.restoreInflight[owner] {
		return false
	}
	if t, ok := d.restoreAt[owner]; ok && time.Since(t) < restoreRetryCooldown {
		return false
	}
	d.restoreInflight[owner] = true
	d.restoreAt[owner] = time.Now()
	return true
}

// finishRestore clears the in-flight flag and, when the outcome was definitive, latches
// it so we don't re-hit peers for the process lifetime. A non-definitive outcome (a peer
// was unreachable) leaves the door open to retry on the next load.
func (d *Dashboard) finishRestore(owner string, definitive bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.restoreInflight[owner] = false
	if definitive {
		d.restoreDone[owner] = true
	}
}

// restoreConfirmed reports whether a definitive restore outcome has been reached for
// owner (drive restored, or all backup peers reached and confirmed no drive).
func (d *Dashboard) restoreConfirmed(owner string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.restoreDone[owner]
}

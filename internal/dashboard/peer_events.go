package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/appdata"
	"hanami/internal/blossom"
	"hanami/internal/drive"
	"hanami/internal/signer"
)

// driveCriticalKind reports whether an event kind is one the vault backs up: the
// drive key (app-data) and drive nodes. Bounds what a peer may deposit and what this
// instance captures, so the vault never fills with unrelated events.
func driveCriticalKind(k int) bool { return k == appdata.Kind || k == drive.NodeKind }

// eventKey identifies a replaceable event within one owner: kind + d-tag.
func eventKey(ev *nostr.Event) string { return strconv.Itoa(ev.Kind) + ":" + ev.Tags.GetD() }

// peerAuthed verifies a request carries a valid Blossom (kind 24242) auth signed by a
// node key this instance has authorized as a peer (or a member). This is the same
// trust gate /mirror uses; the node key is distinct from the drive-event owners.
func (d *Dashboard) peerAuthed(w http.ResponseWriter, r *http.Request) bool {
	auth, err := blossom.ParseAuth(r.Header.Get("Authorization"))
	if err != nil || auth == nil {
		http.Error(w, "authorization required: sign a Blossom (kind 24242) event", http.StatusUnauthorized)
		return false
	}
	if !d.cfg.IsMember(auth.PubKey) && !d.cfg.IsAuthorizedPeer(auth.PubKey) {
		http.Error(w, "not a member or authorized peer of this server", http.StatusForbidden)
		return false
	}
	return true
}

// PeerEvents is the peer-facing drive-event backup endpoint (node-key authed):
//   - GET  /peer/events?owner=<pubkey> serves the events this instance holds for one
//     owner, for a peer's restore pull or its push diff.
//   - POST /peer/events stores a batch of drive events a peer backs up here; each is
//     verified (valid owner signature, a drive-critical kind) before it enters the
//     vault, so an authorized peer can only deposit real owner-signed events.
func (d *Dashboard) PeerEvents(w http.ResponseWriter, r *http.Request) {
	if !d.peerAuthed(w, r) {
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
		evs, err := d.vault.AllFor(owner)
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
		stored := 0
		for _, ev := range evs {
			if ev == nil || !driveCriticalKind(ev.Kind) {
				continue
			}
			if ok, _ := ev.CheckSignature(); !ok {
				continue // never store an event whose owner signature doesn't verify
			}
			if err := d.vault.Put(ev); err == nil {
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
// /peer/events), signed with our node key. Returns nil on any failure (unreachable,
// unauthorized, malformed) so the caller just moves on.
func (d *Dashboard) peerEvents(ctx context.Context, s signer.Signer, peerURL, owner string) []*nostr.Event {
	u := strings.TrimRight(peerURL, "/") + "/peer/events?owner=" + owner
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	hdr, err := blossom.AuthHeader(ctx, s, "list", peerURL, "")
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", hdr)
	resp, err := blossom.PeerClient().Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var evs []*nostr.Event
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&evs); err != nil {
		return nil
	}
	return evs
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

// replicateEventsToPeer backs this instance's vaulted drive events up to one peer: for
// each owner, it fetches what the peer already holds, then pushes only the events the
// peer is missing or stale on (newest-wins by created_at). Best-effort; a peer that
// hasn't authorized our node key simply refuses.
func (d *Dashboard) replicateEventsToPeer(ctx context.Context, s signer.Signer, peerURL string) {
	if d.vault == nil {
		return
	}
	owners, err := d.vault.Owners()
	if err != nil {
		return
	}
	for _, owner := range owners {
		if ctx.Err() != nil {
			return
		}
		mine, err := d.vault.AllFor(owner)
		if err != nil || len(mine) == 0 {
			continue
		}
		have := map[string]nostr.Timestamp{}
		for _, ev := range d.peerEvents(ctx, s, peerURL, owner) {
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
			_ = d.pushEventsToPeer(ctx, s, peerURL, toPush)
		}
	}
}

// restoreFromPeers pulls one owner's drive events back from peers into the vault, for
// when this instance has lost its local copy (a fresh disk): the next drive load then
// heals from the vault and re-seeds relays. Best-effort across every reachable peer;
// each event is re-verified before it enters the vault.
func (d *Dashboard) restoreFromPeers(ctx context.Context, owner string) {
	if d.vault == nil {
		return
	}
	s := d.cfg.InstanceSigner()
	if s == nil {
		return
	}
	for _, p := range d.peerList() {
		if p.URL == "" || ctx.Err() != nil {
			continue
		}
		for _, ev := range d.peerEvents(ctx, s, p.URL, owner) {
			if ev == nil || !driveCriticalKind(ev.Kind) {
				continue
			}
			if ok, _ := ev.CheckSignature(); !ok {
				continue
			}
			_ = d.vault.Put(ev)
		}
	}
}

// tryRestore reports whether a peer restore for owner should be attempted now,
// recording that it was so a brand-new user (genuinely no drive) doesn't re-hit peers
// on every load. Once per owner per process.
func (d *Dashboard) tryRestore(owner string) bool {
	if len(d.peerList()) == 0 {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.restoreTried[owner] {
		return false
	}
	d.restoreTried[owner] = true
	return true
}

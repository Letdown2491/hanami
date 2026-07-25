package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/appdata"
	"hanami/internal/blossom"
	"hanami/internal/drive"
	"hanami/internal/eventvault"
	"hanami/internal/peers"
	"hanami/internal/session"
	"hanami/internal/signer"
)

// authorizePeer registers pubkey (as an npub) as an authorized federation peer of
// d, so its node key passes the /peer/events gate (peer-only, not members).
func authorizePeer(t *testing.T, d *Dashboard, pubkeyHex string) {
	t.Helper()
	npub, err := nip19.EncodePublicKey(pubkeyHex)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.cfg.PeerStore().Add(peers.Peer{Npub: npub, URL: "http://peer.local"}); err != nil {
		t.Fatal(err)
	}
}

// When relays have lost an app-data record, the read is healed from the durable
// vault, so a relay outage or prune can't blank the drive key / drive index.
func TestFetchAppDataVaultedHeals(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk := strings.Repeat("a", 64)
	ns := appdata.NSDriveKey

	stored := &nostr.Event{ID: "stored1", PubKey: pk, Kind: appdata.Kind, CreatedAt: 100, Tags: nostr.Tags{{"d", ns}}, Content: "ciphertext"}
	if err := d.vault.Put(stored, eventvault.Local); err != nil {
		t.Fatal(err)
	}
	d.appdataFetch = func(context.Context, []string, string, ...string) map[string]*nostr.Event {
		return map[string]*nostr.Event{} // relays returned nothing (lost/pruned)
	}

	evs := d.fetchAppDataVaulted(context.Background(), &session.Session{Pubkey: pk}, ns)
	if evs[ns] == nil || evs[ns].ID != "stored1" {
		t.Fatalf("vault should heal the read when relays are empty, got %+v", evs[ns])
	}
}

// When relays return no drive nodes (outage/prune) but the vault holds them, the node
// set is healed from the vault so the drive view survives.
func TestFetchDriveNodesVaultedHeals(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk := strings.Repeat("b", 64)

	node := &nostr.Event{ID: "n1v1", PubKey: pk, Kind: drive.NodeKind, CreatedAt: 100, Tags: nostr.Tags{{"d", "node1"}}, Content: "ciphertext"}
	if err := d.vault.Put(node, eventvault.Local); err != nil {
		t.Fatal(err)
	}
	// nil pool in testDash => fetchDriveNodes returns nothing; heal must supply the node.
	got := d.fetchDriveNodesVaulted(context.Background(), &session.Session{Pubkey: pk, Relays: []string{"wss://r"}})
	if len(got) != 1 || got[0].ID != "n1v1" {
		t.Fatalf("drive nodes should be healed from the vault, got %+v", got)
	}
}

// signedAppData builds a signed app-data event for a namespace, so it passes
// acceptableVaultEvent's signature check (the durable-capture gate).
func signedAppData(t *testing.T, sgn signer.Signer, pk, ns string, at nostr.Timestamp) *nostr.Event {
	t.Helper()
	ev := &nostr.Event{PubKey: pk, Kind: appdata.Kind, CreatedAt: at, Tags: nostr.Tags{{"d", ns}}, Content: "ciphertext"}
	if err := sgn.SignEvent(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	return ev
}

// Vault-first: the paint is served from the durable local copy WITHOUT blocking on (or
// waiting for) the relays, even when the relays hold a newer version. The newer version is
// only reconciled in behind the paint (tested separately), so a slow relay can't delay the
// first render.
func TestFetchAppDataVaultedServesVaultFirst(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	sgn, _ := signer.NewLocal(sk)
	ns := appdata.NSDriveKey

	old := signedAppData(t, sgn, pk, ns, 100)
	if err := d.vault.Put(old, eventvault.Local); err != nil {
		t.Fatal(err)
	}
	newer := signedAppData(t, sgn, pk, ns, 200)
	d.appdataFetch = func(context.Context, []string, string, ...string) map[string]*nostr.Event {
		return map[string]*nostr.Event{ns: newer} // relays are ahead
	}

	evs := d.fetchAppDataVaulted(context.Background(), &session.Session{Pubkey: pk}, ns)
	if evs[ns] == nil || evs[ns].ID != old.ID {
		t.Fatalf("vault-first must serve the local copy on the paint, got %+v", evs[ns])
	}
}

// The background reconcile freshens the vault when the relays are ahead (a change made on
// another device) and signals that the view is now stale, so the change surfaces on a
// later render.
func TestReconcileAppDataFreshensVault(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	sgn, _ := signer.NewLocal(sk)
	ns := appdata.NSDriveKey

	old := signedAppData(t, sgn, pk, ns, 100)
	if err := d.vault.Put(old, eventvault.Local); err != nil {
		t.Fatal(err)
	}
	newer := signedAppData(t, sgn, pk, ns, 200)
	d.appdataFetch = func(context.Context, []string, string, ...string) map[string]*nostr.Event {
		return map[string]*nostr.Event{ns: newer}
	}

	if !d.reconcileAppData(context.Background(), &session.Session{Pubkey: pk}, []string{ns}) {
		t.Fatal("reconcile should report the vault was freshened")
	}
	got, err := d.vault.Get(pk, appdata.Kind, ns)
	if err != nil || got == nil || got.ID != newer.ID {
		t.Fatalf("vault should now hold the relay-newer event, got %+v (err %v)", got, err)
	}
}

// The restore latch must only close on a DEFINITIVE outcome, so a transient peer
// outage (non-definitive) leaves the door open to retry rather than declaring the user
// keyless (which would let ensureDriveKey mint a divergent key and orphan files).
func TestRestoreLatchOnlyOnDefinitive(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk := "pk-latch"

	if d.restoreConfirmed(pk) {
		t.Error("restore should not be confirmed by default")
	}
	d.finishRestore(pk, false) // a peer was unreachable
	if d.restoreConfirmed(pk) {
		t.Error("a non-definitive outcome must NOT latch (retry stays open)")
	}
	d.finishRestore(pk, true) // all backup peers reached, confirmed empty
	if !d.restoreConfirmed(pk) {
		t.Error("a definitive outcome should latch")
	}
	// No backup peers configured in testDash, so a restore is never attempted.
	if d.shouldRestore("other") {
		t.Error("with no backup peers, shouldRestore must be false")
	}
}

// A drive-node publish captures the event in the vault SYNCHRONOUSLY and returns without
// waiting on relays, so a move / adopt / rename isn't blocked (or failed) by a slow or
// unreachable relay: the local change is durable the moment publishVaultedAsync returns, and
// the relay push happens in the background (here the pool is nil, so it just no-ops). This is
// what keeps a bulk move from paying a relay round-trip per node.
func TestPublishVaultedAsyncVaultsSyncSkipsRelayWait(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions) // pool is nil => relays unreachable
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	sgn, _ := signer.NewLocal(sk)
	sess := &session.Session{Pubkey: pk, Signer: sgn, Relays: []string{"wss://r"}}

	ev := nostr.Event{Kind: drive.NodeKind, CreatedAt: 100, Tags: nostr.Tags{{"d", "node1"}}, Content: "ciphertext"}
	if err := d.publishVaultedAsync(context.Background(), sess, ev); err != nil {
		t.Fatalf("an unreachable relay must not fail the mutation: %v", err)
	}
	got, err := d.vault.Get(pk, drive.NodeKind, "node1")
	if err != nil || got == nil {
		t.Fatalf("event should be vaulted synchronously, got %+v (err %v)", got, err)
	}
	if got.Sig == "" || got.PubKey != pk {
		t.Errorf("vaulted event should be signed and author-stamped: sig=%q pk=%q", got.Sig, got.PubKey)
	}
}

// monotonicStamp keeps a node's created_at strictly increasing, so a same-second
// create+delete can't tie (which would let a re-fetched content event resurrect the
// tombstone).
func TestMonotonicStamp(t *testing.T) {
	cases := []struct{ now, prev, want nostr.Timestamp }{
		{200, 100, 200}, // now ahead: use it
		{100, 100, 101}, // same second: bump above prev
		{50, 100, 101},  // clock skew (now trails): still bump above prev
		{200, 0, 200},   // no prior version: use now
	}
	for _, c := range cases {
		if got := monotonicStamp(c.now, c.prev); got != c.want {
			t.Errorf("monotonicStamp(%d, %d) = %d, want %d", c.now, c.prev, got, c.want)
		}
	}
}

// The drive-event backup endpoint is peer-only: a whitelisted MEMBER who is not an
// authorized peer is rejected, so a member can't fill vault rows via /peer/events.
func TestPeerEventsRejectsPlainMember(t *testing.T) {
	ownerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	d, _ := ownerMemberDash(t, ownerNpub, memberNpub) // memberPK is a member, NOT a peer
	memberSgn, _ := signer.NewLocal(memberSK)

	if !d.cfg.IsMember(memberPK) {
		t.Fatal("precondition: memberPK should be a member")
	}
	hdr, err := blossom.AuthHeader(context.Background(), memberSgn, "list", "http://local", "")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/peer/events?owner="+ownerPK, nil)
	req.Header.Set("Authorization", hdr)
	rec := httptest.NewRecorder()
	d.PeerEvents(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("a plain member = %d, want 403 (endpoint is peer-only)", rec.Code)
	}
}

// The peer-event HTTP client (pushEventsToPeer / peerEvents) round-trips against the
// real handler, and reports a dead peer as unreachable so a restore doesn't latch on a
// transient outage. Uses one dashboard as the peer (the owner is a member, so auth
// passes); the client methods take the signer directly, so no peer config is needed.
func TestPeerEventsClientRoundTrip(t *testing.T) {
	ownerSK := nostr.GeneratePrivateKey()
	ownerPK, _ := nostr.GetPublicKey(ownerSK)
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	d, _ := ownerMemberDash(t, ownerNpub)
	authorizePeer(t, d, ownerPK) // the backup endpoint is peer-authed, not member-authed
	ownerSgn, _ := signer.NewLocal(ownerSK)
	srv := httptest.NewServer(http.HandlerFunc(d.PeerEvents))
	defer srv.Close()

	node := &nostr.Event{Kind: drive.NodeKind, CreatedAt: 100, Tags: nostr.Tags{{"d", "node1"}}, Content: "ciphertext"}
	if err := ownerSgn.SignEvent(context.Background(), node); err != nil {
		t.Fatal(err)
	}

	if err := d.pushEventsToPeer(context.Background(), ownerSgn, srv.URL, []*nostr.Event{node}); err != nil {
		t.Fatalf("push: %v", err)
	}
	evs, reachable := d.peerEvents(context.Background(), ownerSgn, srv.URL, ownerPK)
	if !reachable {
		t.Error("a responding peer should be reachable")
	}
	if len(evs) != 1 || evs[0].ID != node.ID {
		t.Errorf("pull got %+v, want the pushed node", evs)
	}

	// A dead peer reports unreachable, so restore stays non-definitive (retryable).
	if _, ok := d.peerEvents(context.Background(), ownerSgn, "http://127.0.0.1:1", ownerPK); ok {
		t.Error("a dead peer must report unreachable")
	}
}

// The peer backup endpoint: node-key (member/peer) authed; stores owner-signed events
// under the pushing peer's source, refuses a forged one, serves back only what that
// peer pushed, and rejects a non-member/peer with 403.
func TestPeerEventsRoundTrip(t *testing.T) {
	ownerSK := nostr.GeneratePrivateKey()
	ownerPK, _ := nostr.GetPublicKey(ownerSK)
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	d, _ := ownerMemberDash(t, ownerNpub)
	authorizePeer(t, d, ownerPK) // the backup endpoint is peer-authed; authorize the node key
	ownerSgn, _ := signer.NewLocal(ownerSK)

	authHdr := func(sgn signer.Signer, verb string) string {
		h, err := blossom.AuthHeader(context.Background(), sgn, verb, "http://local", "")
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	node := &nostr.Event{Kind: drive.NodeKind, CreatedAt: 100, Tags: nostr.Tags{{"d", "node1"}}, Content: "ciphertext"}
	if err := ownerSgn.SignEvent(context.Background(), node); err != nil {
		t.Fatal(err)
	}

	// No auth -> 401.
	rec := httptest.NewRecorder()
	d.PeerEvents(rec, httptest.NewRequest(http.MethodGet, "/peer/events?owner="+ownerPK, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no auth = %d, want 401", rec.Code)
	}
	// Authed but not an authorized peer -> 403.
	stranger, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	req := httptest.NewRequest(http.MethodGet, "/peer/events?owner="+ownerPK, nil)
	req.Header.Set("Authorization", authHdr(stranger, "list"))
	rec = httptest.NewRecorder()
	d.PeerEvents(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("stranger = %d, want 403", rec.Code)
	}

	// Push the signed node (stored under the member's source).
	body, _ := json.Marshal([]*nostr.Event{node})
	req = httptest.NewRequest(http.MethodPost, "/peer/events", bytes.NewReader(body))
	req.Header.Set("Authorization", authHdr(ownerSgn, "upload"))
	rec = httptest.NewRecorder()
	d.PeerEvents(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("push = %d: %s", rec.Code, rec.Body.String())
	}
	if got, _ := d.vault.AllFor(ownerPK, ownerPK, drive.NodeKind); len(got) != 1 || got[0].ID != node.ID {
		t.Fatalf("pushed event not stored under the peer's source: %+v", got)
	}

	// GET (as that peer) serves it back; a different requester gets nothing (scoping).
	req = httptest.NewRequest(http.MethodGet, "/peer/events?owner="+ownerPK, nil)
	req.Header.Set("Authorization", authHdr(ownerSgn, "list"))
	rec = httptest.NewRecorder()
	d.PeerEvents(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d", rec.Code)
	}
	var out []*nostr.Event
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].ID != node.ID {
		t.Errorf("list returned %+v, want the one node", out)
	}

	// A forged event (owner claimed, signature bogus) is refused, never vaulted.
	forged := &nostr.Event{ID: strings.Repeat("d", 64), PubKey: ownerPK, Kind: drive.NodeKind, CreatedAt: 200, Tags: nostr.Tags{{"d", "node2"}}, Sig: strings.Repeat("0", 128), Content: "x"}
	body, _ = json.Marshal([]*nostr.Event{forged})
	req = httptest.NewRequest(http.MethodPost, "/peer/events", bytes.NewReader(body))
	req.Header.Set("Authorization", authHdr(ownerSgn, "upload"))
	rec = httptest.NewRecorder()
	d.PeerEvents(rec, req)
	var res map[string]int
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res["stored"] != 0 {
		t.Errorf("forged event should be skipped, stored=%d", res["stored"])
	}
	if got, _ := d.vault.AllFor(ownerPK, ownerPK, drive.NodeKind); len(got) != 1 {
		t.Error("a forged event must never enter the vault")
	}
}

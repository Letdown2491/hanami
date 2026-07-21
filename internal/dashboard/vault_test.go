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
	"hanami/internal/session"
	"hanami/internal/signer"
)

// When relays have lost an app-data record, the read is healed from the durable
// vault, so a relay outage or prune can't blank the drive key / drive index.
func TestFetchAppDataVaultedHeals(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk := strings.Repeat("a", 64)
	ns := appdata.NSDriveKey

	stored := &nostr.Event{ID: "stored1", PubKey: pk, Kind: appdata.Kind, CreatedAt: 100, Tags: nostr.Tags{{"d", ns}}, Content: "ciphertext"}
	if err := d.vault.Put(stored); err != nil {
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

// The peer backup endpoint: node-key (member/peer) authed; it stores owner-signed
// drive events, refuses a forged one, and serves them back for restore.
func TestPeerEventsRoundTrip(t *testing.T) {
	ownerSK := nostr.GeneratePrivateKey()
	ownerPK, _ := nostr.GetPublicKey(ownerSK)
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	d, _ := ownerMemberDash(t, ownerNpub) // owner counts as a member -> peerAuthed
	ownerSgn, _ := signer.NewLocal(ownerSK)

	authHdr := func(verb string) string {
		h, err := blossom.AuthHeader(context.Background(), ownerSgn, verb, "http://local", "")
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

	// Push the signed node.
	body, _ := json.Marshal([]*nostr.Event{node})
	req := httptest.NewRequest(http.MethodPost, "/peer/events", bytes.NewReader(body))
	req.Header.Set("Authorization", authHdr("upload"))
	rec = httptest.NewRecorder()
	d.PeerEvents(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("push = %d: %s", rec.Code, rec.Body.String())
	}
	if got, _ := d.vault.Get(ownerPK, drive.NodeKind, "node1"); got == nil || got.ID != node.ID {
		t.Fatalf("pushed event was not vaulted: %+v", got)
	}

	// GET serves it back (the restore path).
	req = httptest.NewRequest(http.MethodGet, "/peer/events?owner="+ownerPK, nil)
	req.Header.Set("Authorization", authHdr("list"))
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
	req.Header.Set("Authorization", authHdr("upload"))
	rec = httptest.NewRecorder()
	d.PeerEvents(rec, req)
	var res map[string]int
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res["stored"] != 0 {
		t.Errorf("forged event should be skipped, stored=%d", res["stored"])
	}
	if got, _ := d.vault.Get(ownerPK, drive.NodeKind, "node2"); got != nil {
		t.Error("a forged event must never enter the vault")
	}
}

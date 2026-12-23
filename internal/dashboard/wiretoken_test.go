package dashboard

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blossom"
)

// wireToken signs a BUD-11 token with exactly the given tags plus an expiry, for the
// shapes hanami's own client never sends.
func wireToken(t *testing.T, sk string, createdAt nostr.Timestamp, tags ...nostr.Tag) string {
	t.Helper()
	ev := nostr.Event{Kind: 24242, CreatedAt: createdAt, Content: "test", Tags: append(nostr.Tags{
		{"expiration", strconv.FormatInt(int64(nostr.Now())+300, 10)}}, tags...)}
	if err := ev.Sign(sk); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(&ev)
	if err != nil {
		t.Fatal(err)
	}
	return "Nostr " + base64.StdEncoding.EncodeToString(b)
}

func newKey(t *testing.T) (sk, pk, npub string) {
	t.Helper()
	sk = nostr.GeneratePrivateKey()
	pk, _ = nostr.GetPublicKey(sk)
	npub, _ = nip19.EncodePublicKey(pk)
	return sk, pk, npub
}

// Mirroring a blob another member already stores must leave the caller owning it, or
// it vanishes with the other member's copy after hanami said it was safe.
func TestMirrorOfHeldBlobTakesOwnership(t *testing.T) {
	_, alicePK, aliceNpub := newKey(t)
	bobSK, bobPK, bobNpub := newKey(t)
	d, _ := ownerMemberDash(t, aliceNpub, bobNpub)
	ctx := context.Background()

	body := []byte("a file alice already stored")
	sha := blossom.SHA256Hex(body)
	if err := d.keepLocal(ctx, alicePK, sha, "", "text/plain", body); err != nil {
		t.Fatal(err)
	}
	mirror := func(url string, tags ...nostr.Tag) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/mirror", strings.NewReader(`{"url":"`+url+`"}`))
		req.Header.Set("Authorization", wireToken(t, bobSK, nostr.Now(), append(tags, nostr.Tag{"t", "upload"})...))
		rec := httptest.NewRecorder()
		d.MirrorInbound(rec, req)
		return rec
	}

	// Two files on one token, and the source names the one hanami doesn't have: the
	// held one must not be returned in its place. (The fetch itself fails: 502.)
	other := strings.Repeat("c", 64)
	if rec := mirror("http://127.0.0.1:1/"+other, nostr.Tag{"x", sha}, nostr.Tag{"x", other}); rec.Code != http.StatusBadGateway {
		t.Errorf("mirror of the file not held = %d %s, want 502", rec.Code, rec.Body)
	}
	if d.store.IsOwner(sha, bobPK) {
		t.Error("bob owns a file he didn't ask for")
	}

	for i := 0; i < 2; i++ { // the second time bob already owns it
		rec := mirror("http://127.0.0.1:1/"+sha, nostr.Tag{"x", other}, nostr.Tag{"x", sha})
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"size":`+strconv.Itoa(len(body))) {
			t.Fatalf("mirror of a held blob = %d %s, want 200 with its size", rec.Code, rec.Body)
		}
	}
	if !d.store.IsOwner(sha, bobPK) {
		t.Fatal("bob was told the copy is safe but doesn't own it")
	}
	if err := d.store.Release(ctx, sha, alicePK); err != nil {
		t.Fatal(err)
	}
	if !d.store.Has(sha) {
		t.Error("bob's copy vanished with alice's")
	}
	if rec := mirror("http://127.0.0.1:1/" + sha); rec.Code != http.StatusForbidden {
		t.Errorf("token naming no blob = %d, want 403 before any fetch", rec.Code)
	}
}

// Claiming a held blob still counts towards the claimer's quota.
func TestMirrorOfHeldBlobRespectsQuota(t *testing.T) {
	_, alicePK, aliceNpub := newKey(t)
	bobSK, bobPK, bobNpub := newKey(t)
	d, _ := ownerMemberDash(t, aliceNpub, bobNpub)
	body := []byte("bigger than bob's quota")
	sha := blossom.SHA256Hex(body)
	if err := d.keepLocal(context.Background(), alicePK, sha, "", "text/plain", body); err != nil {
		t.Fatal(err)
	}
	if err := d.cfg.SetMemberQuota(bobPK, int64(len(body))-1); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, "/mirror", strings.NewReader(`{"url":"http://127.0.0.1:1/`+sha+`"}`))
	req.Header.Set("Authorization", wireToken(t, bobSK, nostr.Now(), nostr.Tag{"t", "upload"}, nostr.Tag{"x", sha}))
	rec := httptest.NewRecorder()
	d.MirrorInbound(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge || d.store.IsOwner(sha, bobPK) {
		t.Errorf("over quota = %d, owner %v; want 413 and no ownership", rec.Code, d.store.IsOwner(sha, bobPK))
	}
}

// A peer's token is only good for the server and the action it was signed for, so
// another peer that received it can't replay it here.
func TestPeerEventsTokenScope(t *testing.T) {
	_, _, ownerNpub := newKey(t)
	peerSK, peerPK, _ := newKey(t)
	d, _ := ownerMemberDash(t, ownerNpub)
	authorizePeer(t, d, peerPK)

	for _, tc := range []struct {
		method, server, verb string
		want                 int
	}{
		{http.MethodGet, "local", "list", http.StatusOK},
		{http.MethodPost, "local", "upload", http.StatusOK},
		{http.MethodGet, "other-peer.example", "list", http.StatusUnauthorized},
		{http.MethodPost, "other-peer.example", "upload", http.StatusUnauthorized},
		{http.MethodGet, "local", "upload", http.StatusForbidden},
		{http.MethodPost, "local", "list", http.StatusForbidden},
	} {
		req := httptest.NewRequest(tc.method, "/peer/events?owner="+peerPK, strings.NewReader("[]"))
		req.Header.Set("Authorization", wireToken(t, peerSK, nostr.Now(), nostr.Tag{"server", tc.server}, nostr.Tag{"t", tc.verb}))
		rec := httptest.NewRecorder()
		d.PeerEvents(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s server=%s t=%s = %d, want %d", tc.method, tc.server, tc.verb, rec.Code, tc.want)
		}
	}
}

// On a private instance only a read token, for this blob if it names any, may learn
// whether a blob exists.
func TestPrivateReadTokenScope(t *testing.T) {
	sk, _, npub := newKey(t)
	d, _ := ownerMemberDash(t, npub)
	sha, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, tc := range []struct {
		name string
		tags []nostr.Tag
		want bool
	}{
		{"get", []nostr.Tag{{"t", "get"}}, true},
		{"get for this blob", []nostr.Tag{{"t", "get"}, {"x", other}, {"x", sha}}, true},
		{"get for another blob", []nostr.Tag{{"t", "get"}, {"x", other}}, false},
		{"list", []nostr.Tag{{"t", "list"}}, false},
	} {
		for _, path := range []string{"/" + sha, "/" + sha + ".png"} {
			req := httptest.NewRequest(http.MethodHead, path, nil)
			req.Header.Set("Authorization", wireToken(t, sk, nostr.Now(), tc.tags...))
			if got := d.hasMemberWireAuth(req); got != tc.want {
				t.Errorf("%s token on %.6s = %v, want %v", tc.name, path, got, tc.want)
			}
		}
	}
}

// BUD-11: created_at must be in the past, give or take a signer's clock.
func TestFutureTokenRefused(t *testing.T) {
	sk, _, _ := newKey(t)
	for ahead, ok := range map[nostr.Timestamp]bool{-60: true, 60: true, 3600: false} {
		_, err := blossom.ParseAuth(wireToken(t, sk, nostr.Now()+ahead, nostr.Tag{"t", "get"}))
		if (err == nil) != ok {
			t.Errorf("token dated %ds ahead: err = %v, want ok = %v", ahead, err, ok)
		}
	}
}

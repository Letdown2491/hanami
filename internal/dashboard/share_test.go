package dashboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/privblob"
	"hanami/internal/session"
	"hanami/internal/shares"
)

// An npub-gated share serves a sign-in page until the recipient proves (via the
// NIP-98 dance) they control the target npub, then a grant unlocks it; the wrong
// key gets nothing.
func TestShareNpubGate(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions)

	plain := []byte("gated secret")
	keyB64, ivB64, ct, err := privblob.Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(ct)
	sha := hex.EncodeToString(sum[:])
	if err := store.Put(context.Background(),
		khatrublossom.BlobDescriptor{SHA256: sha, Size: len(ct), Uploaded: nostr.Now()}, "owner", "", ct); err != nil {
		t.Fatal(err)
	}
	recipSK := nostr.GeneratePrivateKey()
	recipPK, _ := nostr.GetPublicKey(recipSK)
	sh, err := d.shares.Create(shares.Share{
		Owner: "owner", SHA: sha, Key: keyB64, IV: ivB64, Name: "g.txt", Mime: "text/plain",
		Recipient: recipPK, Created: time.Now().Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}

	route := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		d.ShareRoute(rec, req)
		return rec
	}

	// No grant: the landing prompts sign-in; raw is forbidden.
	if rec := route(httptest.NewRequest(http.MethodGet, "/s/"+sh.ID, nil)); !strings.Contains(rec.Body.String(), "Sign in with Nostr") {
		t.Error("gated landing should prompt sign-in")
	}
	if rec := route(httptest.NewRequest(http.MethodGet, "/s/"+sh.ID+"/raw", nil)); rec.Code != http.StatusForbidden {
		t.Errorf("gated raw without grant = %d, want 403", rec.Code)
	}

	// POST a signed NIP-98 event to /verify; returns the share cookie (if granted).
	verify := func(sk string) *http.Cookie {
		ev := nostr.Event{Kind: 27235, CreatedAt: nostr.Now(),
			Tags: nostr.Tags{{"u", "http://example.com/s/" + sh.ID + "/verify"}, {"method", "POST"}}}
		if err := ev.Sign(sk); err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(ev)
		rec := route(httptest.NewRequest(http.MethodPost, "/s/"+sh.ID+"/verify", bytes.NewReader(body)))
		for _, c := range rec.Result().Cookies() {
			if c.Name == shareCookie && c.Value != "" {
				return c
			}
		}
		return nil
	}

	// The wrong key earns no grant.
	if verify(nostr.GeneratePrivateKey()) != nil {
		t.Error("a non-recipient key should not receive a grant")
	}
	// The recipient's key does.
	grant := verify(recipSK)
	if grant == nil {
		t.Fatal("the recipient should receive a share grant cookie")
	}
	req := httptest.NewRequest(http.MethodGet, "/s/"+sh.ID+"/raw", nil)
	req.AddCookie(grant)
	if rec := route(req); rec.Code != http.StatusOK || rec.Body.String() != string(plain) {
		t.Errorf("granted raw = %d %q, want 200 + plaintext", rec.Code, rec.Body.String())
	}
}

// A bearer share serves the decrypted plaintext at /s/<id>/raw and a landing at
// /s/<id>; unknown/revoked/expired links are 410 and never serve bytes.
func TestShareServing(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions)

	plain := []byte("secret share payload")
	keyB64, ivB64, ct, err := privblob.Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(ct)
	sha := hex.EncodeToString(sum[:])
	if err := store.Put(context.Background(),
		khatrublossom.BlobDescriptor{SHA256: sha, Size: len(ct), Uploaded: nostr.Now()}, "owner", "", ct); err != nil {
		t.Fatal(err)
	}
	sh, err := d.shares.Create(shares.Share{
		Owner: "owner", SHA: sha, Key: keyB64, IV: ivB64, Name: "note.txt", Mime: "text/plain", Created: time.Now().Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	get := func(p string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		d.ShareRoute(rec, httptest.NewRequest(http.MethodGet, p, nil))
		return rec
	}

	// /raw decrypts and serves the plaintext.
	if rec := get("/s/" + sh.ID + "/raw"); rec.Code != http.StatusOK || rec.Body.String() != string(plain) {
		t.Fatalf("raw = %d %q, want 200 + plaintext", rec.Code, rec.Body.String())
	}
	// Landing renders the filename.
	if rec := get("/s/" + sh.ID); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "note.txt") {
		t.Errorf("landing = %d, want 200 with the name", rec.Code)
	}
	// Unknown id → gone, no bytes.
	if rec := get("/s/deadbeefdeadbeef"); rec.Code != http.StatusGone {
		t.Errorf("unknown id = %d, want 410", rec.Code)
	}
	// Revoked → gone on both surfaces.
	d.shares.Revoke(sh.ID, "owner")
	if rec := get("/s/" + sh.ID + "/raw"); rec.Code != http.StatusGone || rec.Body.String() == string(plain) {
		t.Errorf("revoked raw = %d, want 410 and no plaintext", rec.Code)
	}
	if rec := get("/s/" + sh.ID); rec.Code != http.StatusGone {
		t.Errorf("revoked landing = %d, want 410", rec.Code)
	}
}

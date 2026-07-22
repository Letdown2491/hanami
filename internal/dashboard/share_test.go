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
			Tags: nostr.Tags{{"u", "http://example.com/s/" + sh.ID + "/verify"}, {"method", "POST"}, {"challenge", d.nonces.issue()}}}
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

// The Shared links page renders a per-file kind glyph on every row and, for a
// gated share, an avatar image pointed at /avatar?pk=<recipient> plus the
// recipient's name (a short npub until the profile fetch lands). The /avatar
// endpoint only resolves pubkeys that are a recipient of the caller's shares.
func TestSharesPageRowRendering(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	recipSK := nostr.GeneratePrivateKey()
	recipPK, _ := nostr.GetPublicKey(recipSK)
	if _, err := d.shares.Create(shares.Share{
		Owner: "owner", SHA: "aa", Key: "k", IV: "i", Name: "notes.pdf", Mime: "application/pdf",
		Recipient: recipPK, Created: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.shares.Create(shares.Share{
		Owner: "owner", SHA: "bb", Key: "k", IV: "i", Name: "clip.mp4", Mime: "video/mp4",
		Created: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	rows := d.activeShareRows("owner")
	if len(rows) != 2 {
		t.Fatalf("want 2 rows, got %d", len(rows))
	}
	var gated *shareRow
	for i := range rows {
		if rows[i].Gated {
			gated = &rows[i]
		}
	}
	if gated == nil {
		t.Fatal("expected one gated row")
	}
	if gated.RecipientPK != recipPK {
		t.Errorf("gated RecipientPK = %q, want %q", gated.RecipientPK, recipPK)
	}
	if gated.Kind != "doc" {
		t.Errorf("pdf Kind = %q, want doc", gated.Kind)
	}

	// With no relay pool, the recipient profile never resolves, so the page is
	// "pending" and carries the one-shot self-refresher. A bearer-only page isn't.
	if !d.recipientsPending("owner") {
		t.Error("a gated share with an unresolved recipient profile should be pending")
	}
	var buf bytes.Buffer
	if err := d.library.ExecuteTemplate(&buf, "shares-pane", libraryData{Shares: rows, SharesPending: d.recipientsPending("owner")}); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	for _, want := range []string{"share-ic k-doc", "share-ic k-video", "share-av", "/avatar?pk=" + recipPK, "load delay:2s"} {
		if !strings.Contains(html, want) {
			t.Errorf("shares pane missing %q", want)
		}
	}

	// /avatar?pk= gate: the recipient resolves (identicon, since no pool/picture),
	// a stranger's pubkey is rejected the same way but must never be proxied.
	if !d.isShareRecipient("owner", recipPK) {
		t.Error("recipient of an active share should pass the avatar gate")
	}
	strangerSK := nostr.GeneratePrivateKey()
	strangerPK, _ := nostr.GetPublicKey(strangerSK)
	if d.isShareRecipient("owner", strangerPK) {
		t.Error("a non-recipient pubkey must not pass the avatar gate")
	}
}

// A public file can be shared server-mediated too: the share carries no key, so
// /s/<id>/raw serves the blob as-is (no decryption), and the landing renders.
func TestPublicFileShareServesAsIs(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions)

	body := []byte("hello, public world")
	sum := sha256.Sum256(body)
	sha := hex.EncodeToString(sum[:])
	if err := store.Put(context.Background(),
		khatrublossom.BlobDescriptor{SHA256: sha, Size: len(body), Uploaded: nostr.Now()}, "owner", "", body); err != nil {
		t.Fatal(err)
	}
	sh, err := d.shares.Create(shares.Share{
		Owner: "owner", SHA: sha, Name: "hello.txt", Mime: "text/plain", Created: time.Now().Unix(),
		// no Key/IV: a public share
	})
	if err != nil {
		t.Fatal(err)
	}
	get := func(p string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		d.ShareRoute(rec, httptest.NewRequest(http.MethodGet, p, nil))
		return rec
	}
	if rec := get("/s/" + sh.ID + "/raw"); rec.Code != http.StatusOK || rec.Body.String() != string(body) {
		t.Errorf("public raw = %d %q, want 200 + bytes as-is", rec.Code, rec.Body.String())
	}
	if rec := get("/s/" + sh.ID); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello.txt") {
		t.Errorf("public landing = %d, want 200 with the name", rec.Code)
	}
}

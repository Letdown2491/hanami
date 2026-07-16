package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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

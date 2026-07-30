package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blossom"
	"hanami/internal/signer"
)

// Inbound BUD-04 /mirror: verify auth, gate to a member first, fetch guarded +
// bounded, verify the hash against a committed x tag, then store.
func TestMirrorInbound(t *testing.T) {
	ownerSK := nostr.GeneratePrivateKey()
	ownerPK, _ := nostr.GetPublicKey(ownerSK)
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	d, _ := ownerMemberDash(t, ownerNpub) // owner is a member
	ownerSgn, _ := signer.NewLocal(ownerSK)

	blob := []byte("mirror me: a small content-addressed blob")
	sum := sha256.Sum256(blob)
	sha := hex.EncodeToString(sum[:])

	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write(blob)
	}))
	defer src.Close()

	authHdr := func(sgn signer.Signer, verb, x string) string {
		h, err := blossom.AuthHeader(context.Background(), sgn, verb, "http://local", x)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	put := func(hdr, url string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/mirror", strings.NewReader(`{"url":"`+url+`"}`))
		if hdr != "" {
			req.Header.Set("Authorization", hdr)
		}
		rec := httptest.NewRecorder()
		d.MirrorInbound(rec, req)
		return rec
	}

	if rec := put("", src.URL); rec.Code != http.StatusUnauthorized {
		t.Errorf("no auth = %d, want 401", rec.Code)
	}
	strangerSgn, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	if rec := put(authHdr(strangerSgn, "upload", sha), src.URL); rec.Code != http.StatusForbidden {
		t.Errorf("non-member = %d, want 403", rec.Code)
	}
	if rec := put(authHdr(ownerSgn, "get", sha), src.URL); rec.Code != http.StatusForbidden {
		t.Errorf("wrong verb = %d, want 403", rec.Code)
	}
	// Token commits to a different hash than the source serves → refused (BUD-04
	// names this exact case 409 Conflict).
	if rec := put(authHdr(ownerSgn, "upload", strings.Repeat("b", 64)), src.URL); rec.Code != http.StatusConflict {
		t.Errorf("hash mismatch = %d, want 409", rec.Code)
	}
	if d.store.Has(sha) {
		t.Fatal("nothing should be stored on the rejected paths")
	}

	// BUD-08: the mirror descriptor carries nip94 too, and never an empty tag value.
	// Happy path: member + committed hash → stored, descriptor returned.
	rec := put(authHdr(ownerSgn, "upload", sha), src.URL)
	if rec.Code != http.StatusOK {
		t.Fatalf("happy path = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if !d.store.Has(sha) {
		t.Error("blob should be stored after a successful mirror")
	}
	var desc struct {
		SHA256 string     `json:"sha256"`
		NIP94  [][]string `json:"nip94"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &desc)
	if desc.SHA256 != sha {
		t.Errorf("descriptor sha = %q, want %q", desc.SHA256, sha)
	}
	assertNIP94 := func(where string, tags [][]string, wantX string) {
		seen := map[string]bool{}
		for _, tag := range tags {
			if len(tag) < 2 {
				t.Fatalf("%s: nip94 entry %v needs at least 2 elements", where, tag)
			}
			if tag[1] == "" {
				t.Errorf("%s: nip94 %q has an empty value, which a client would copy into a kind:1063 event", where, tag[0])
			}
			seen[tag[0]] = true
		}
		if !seen["x"] || !seen["url"] {
			t.Errorf("%s: nip94 should carry at least url and x, got %v", where, tags)
		}
	}
	assertNIP94("mirror", desc.NIP94, sha)

	// Idempotent: already held → 200 without touching the (now-bogus) source URL.
	// This path builds its descriptor from the stored row, where the type can be
	// missing, so it is the one most likely to emit an empty nip94 value.
	rec = put(authHdr(ownerSgn, "upload", sha), "http://198.51.100.7/unused")
	if rec.Code != http.StatusOK {
		t.Errorf("already-held = %d, want 200 (should skip the fetch)", rec.Code)
	}
	desc.NIP94 = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &desc)
	assertNIP94("mirror (already held)", desc.NIP94, sha)
}

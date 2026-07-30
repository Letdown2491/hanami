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

	// Happy path: member + committed hash → stored, descriptor returned.
	rec := put(authHdr(ownerSgn, "upload", sha), src.URL)
	if rec.Code != http.StatusOK {
		t.Fatalf("happy path = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if !d.store.Has(sha) {
		t.Error("blob should be stored after a successful mirror")
	}
	var desc struct {
		SHA256 string `json:"sha256"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &desc)
	if desc.SHA256 != sha {
		t.Errorf("descriptor sha = %q, want %q", desc.SHA256, sha)
	}

	// Idempotent: already held → 200 without touching the (now-bogus) source URL.
	if rec := put(authHdr(ownerSgn, "upload", sha), "http://198.51.100.7/unused"); rec.Code != http.StatusOK {
		t.Errorf("already-held = %d, want 200 (should skip the fetch)", rec.Code)
	}
}

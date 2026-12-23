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

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blossom"
	"hanami/internal/signer"
)

// BUD-05 /media as identity optimization: t=media token, member gate, X-SHA-256
// verification, descriptor response, and the BUD-06-style HEAD pre-check.
func TestMediaInbound(t *testing.T) {
	ownerSK := nostr.GeneratePrivateKey()
	ownerPK, _ := nostr.GetPublicKey(ownerSK)
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	d, _ := ownerMemberDash(t, ownerNpub)
	ownerSgn, _ := signer.NewLocal(ownerSK)

	blob := []byte("media bytes: stored verbatim, no transcoding")
	sum := sha256.Sum256(blob)
	sha := hex.EncodeToString(sum[:])

	authHdr := func(sgn signer.Signer, verb, x string) string {
		h, err := blossom.AuthHeader(context.Background(), sgn, verb, "http://local", x)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	put := func(hdr string, body []byte, xsha string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/media", bytes.NewReader(body))
		req.Header.Set("Content-Type", "text/plain")
		if hdr != "" {
			req.Header.Set("Authorization", hdr)
		}
		if xsha != "" {
			req.Header.Set("X-SHA-256", xsha)
		}
		rec := httptest.NewRecorder()
		d.MediaInbound(rec, req)
		return rec
	}

	if rec := put("", blob, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no auth = %d, want 401", rec.Code)
	}
	if rec := put(authHdr(ownerSgn, "upload", sha), blob, ""); rec.Code != http.StatusForbidden {
		t.Errorf("wrong verb = %d, want 403", rec.Code)
	}
	strangerSgn, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	if rec := put(authHdr(strangerSgn, "media", sha), blob, ""); rec.Code != http.StatusForbidden {
		t.Errorf("non-member = %d, want 403", rec.Code)
	}
	// Declared X-SHA-256 must match the body (BUD-05: 409 Conflict).
	if rec := put(authHdr(ownerSgn, "media", strings.Repeat("0", 64)), blob, strings.Repeat("0", 64)); rec.Code != http.StatusConflict {
		t.Errorf("X-SHA-256 mismatch = %d, want 409", rec.Code)
	}
	if d.store.Has(sha) {
		t.Fatal("nothing should be stored on the rejected paths")
	}

	// Happy path: identity store, descriptor carries the original hash.
	rec := put(authHdr(ownerSgn, "media", sha), blob, sha)
	if rec.Code != http.StatusOK {
		t.Fatalf("media upload = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var bd struct {
		SHA256 string `json:"sha256"`
		Size   int    `json:"size"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &bd); err != nil {
		t.Fatal(err)
	}
	if bd.SHA256 != sha || bd.Size != len(blob) {
		t.Errorf("descriptor = %s/%d, want %s/%d", bd.SHA256, bd.Size, sha, len(blob))
	}
	if !d.store.Has(sha) {
		t.Fatal("blob should be stored")
	}

	// HEAD /media: declared-header validation, then auth; 200 when acceptable.
	head := func(hdr string, hdrs map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodHead, "/media", nil)
		if hdr != "" {
			req.Header.Set("Authorization", hdr)
		}
		for k, v := range hdrs {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		d.MediaInbound(rec, req)
		return rec
	}
	full := map[string]string{"X-SHA-256": sha, "X-Content-Type": "text/plain", "X-Content-Length": "44"}
	if rec := head(authHdr(ownerSgn, "media", sha), full); rec.Code != http.StatusOK {
		t.Errorf("HEAD /media = %d, want 200", rec.Code)
	}
	if rec := head(authHdr(ownerSgn, "media", sha), map[string]string{"X-SHA-256": sha}); rec.Code != http.StatusLengthRequired {
		t.Errorf("HEAD /media missing length = %d, want 411", rec.Code)
	}
}

package dashboard

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blossom"
	"hanami/internal/signer"
)

// BUD-01 feature discovery, through the real middleware stack: every wire endpoint
// names exactly the methods it supports in both lists, and answers 405 with Allow
// for the rest, even to a cross-origin request with no token.
func TestWireFeatureDiscovery(t *testing.T) {
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	d, _ := ownerMemberDash(t, npub)
	h := Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("%s %s reached the relay", r.Method, r.URL.Path)
	}), d)
	do := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Host = "local"
		req.Header.Set("Origin", "https://app.example")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	sha := strings.Repeat("a", 64)
	for _, tc := range []struct{ path, methods, unsupported string }{
		{"/" + sha, "GET, HEAD, DELETE, OPTIONS", "PUT POST PATCH"},
		{"/" + sha + ".png", "GET, HEAD, DELETE, OPTIONS", "PUT POST PATCH"},
		{"/upload", "HEAD, PUT, OPTIONS", "GET POST DELETE"},
		{"/media", "HEAD, PUT, OPTIONS", "GET POST DELETE"},
		{"/mirror", "PUT, OPTIONS", "GET HEAD POST"},
		{"/report", "OPTIONS", "GET PUT POST"},
		{"/list/" + sha, "GET, OPTIONS", "HEAD PUT POST DELETE"},
		{"/peer/events", "GET, POST, OPTIONS", "PUT DELETE"},
	} {
		rec := do(http.MethodOptions, tc.path)
		if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Errorf("OPTIONS %s = %d with %d body bytes, want an empty 204", tc.path, rec.Code, rec.Body.Len())
		}
		for header, want := range map[string]string{
			"Allow":                         tc.methods,
			"Access-Control-Allow-Methods":  tc.methods,
			"Access-Control-Allow-Origin":   "*",
			"Access-Control-Expose-Headers": "Allow, Sunset",
		} {
			if got := rec.Header().Get(header); got != want {
				t.Errorf("OPTIONS %s: %s = %q, want %q", tc.path, header, got, want)
			}
		}
		if got := rec.Header().Get("Access-Control-Allow-Headers"); !strings.HasPrefix(got, "Authorization, *") {
			t.Errorf("OPTIONS %s: allowed headers = %q, want Authorization and the wildcard", tc.path, got)
		}
		for _, m := range strings.Fields(tc.unsupported) {
			rec := do(m, tc.path)
			if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != tc.methods {
				t.Errorf("%s %s = %d, Allow %q; want 405 with %q", m, tc.path, rec.Code, rec.Header().Get("Allow"), tc.methods)
			}
		}
	}

	// Elsewhere there is nothing to discover, and dashboard mutations stay guarded.
	if rec := do(http.MethodOptions, "/"); rec.Header().Get("Allow") != "" {
		t.Errorf("OPTIONS / advertises Allow %q", rec.Header().Get("Allow"))
	}
	if rec := do(http.MethodPost, "/app/delete"); rec.Code != http.StatusForbidden {
		t.Errorf("cross-origin POST /app/delete = %d, want 403", rec.Code)
	}
}

// BUD-11: an upload token must carry an x tag for the blob being stored, whether or
// not the client also declares the hash in X-SHA-256.
func TestUploadTokenMustCoverBlob(t *testing.T) {
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	npub, _ := nip19.EncodePublicKey(pk)
	d, _ := ownerMemberDash(t, npub)
	sgn, _ := signer.NewLocal(sk)
	h := Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), d)

	body := []byte("bytes the token never mentioned")
	sha := blossom.SHA256Hex(body)
	other := strings.Repeat("b", 64)

	send := func(method, path, verb, x, declared string) int {
		hdr, err := blossom.AuthHeader(context.Background(), sgn, verb, "http://local", x)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Host = "local"
		req.Header.Set("Authorization", hdr)
		if declared != "" {
			req.Header.Set("X-SHA-256", declared)
		}
		req.Header.Set("X-Content-Length", strconv.Itoa(len(body)))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	for path, verb := range map[string]string{"/upload": "upload", "/media": "media"} {
		for _, x := range []string{other, ""} {
			for _, declared := range []string{"", sha} {
				if got := send(http.MethodPut, path, verb, x, declared); got != http.StatusForbidden {
					t.Errorf("PUT %s x=%.4q declared=%.4q = %d, want 403", path, x, declared, got)
				}
			}
			if got := send(http.MethodHead, path, verb, x, sha); got != http.StatusForbidden {
				t.Errorf("HEAD %s x=%.4q = %d, want 403", path, x, got)
			}
		}
		if d.store.Has(sha) {
			t.Fatalf("%s stored a blob its token didn't cover", path)
		}
	}
	if got := send(http.MethodHead, "/upload", "upload", sha, sha); got != http.StatusOK {
		t.Errorf("HEAD with a matching token = %d, want 200", got)
	}
	if got := send(http.MethodPut, "/upload", "upload", sha, ""); got != http.StatusOK {
		t.Errorf("PUT with a matching token = %d, want 200", got)
	}
}

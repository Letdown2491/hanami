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

	"hanami/internal/blossom"
	"hanami/internal/signer"
)

// A 1x1 PNG, so content sniffing has something real to identify.
var wirePNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
	0x42, 0x60, 0x82,
}

// hanami owns PUT/HEAD /upload (BUD-02/06) and /media (BUD-05). Both run one
// implementation, so this covers the shared gates plus the two behaviors that had
// to survive taking the endpoint over from khatru: a content type derived by
// SNIFFING the bytes rather than trusting the client, and a descriptor URL that
// still carries the extension.
func TestUploadInbound(t *testing.T) {
	ownerSK := nostr.GeneratePrivateKey()
	ownerPK, _ := nostr.GetPublicKey(ownerSK)
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	d, _ := ownerMemberDash(t, ownerNpub)
	ownerSgn, _ := signer.NewLocal(ownerSK)
	d.cfg.MaxBlobSize = 1 << 20

	sha := blossom.SHA256Hex(wirePNG)
	authHdr := func(sgn signer.Signer, verb, x string) string {
		h, err := blossom.AuthHeader(context.Background(), sgn, verb, "http://local", x)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	put := func(path, hdr string, body []byte, extra map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, path, bytes.NewReader(body))
		req.Host = "local"                           // matches service_url, so hostGuard admits it
		req.Header.Set("Content-Type", "text/plain") // deliberately a lie, see below
		if hdr != "" {
			req.Header.Set("Authorization", hdr)
		}
		for k, v := range extra {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), d).ServeHTTP(rec, req)
		return rec
	}

	if rec := put("/upload", "", wirePNG, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("no auth = %d, want 401", rec.Code)
	}
	if rec := put("/upload", authHdr(ownerSgn, "media", sha), wirePNG, nil); rec.Code != http.StatusForbidden {
		t.Errorf("wrong verb on /upload = %d, want 403", rec.Code)
	}
	strangerSgn, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	if rec := put("/upload", authHdr(strangerSgn, "upload", sha), wirePNG, nil); rec.Code != http.StatusForbidden {
		t.Errorf("non-member = %d, want 403", rec.Code)
	}
	// The token covers the declared hash, but the body is something else.
	if rec := put("/upload", authHdr(ownerSgn, "upload", strings.Repeat("0", 64)), wirePNG,
		map[string]string{"X-SHA-256": strings.Repeat("0", 64)}); rec.Code != http.StatusConflict {
		t.Errorf("X-SHA-256 mismatch = %d, want 409", rec.Code)
	}
	if d.store.Has(sha) {
		t.Fatal("nothing should be stored on the rejected paths")
	}

	// Happy path.
	rec := put("/upload", authHdr(ownerSgn, "upload", sha), wirePNG, map[string]string{"X-SHA-256": sha})
	if rec.Code != http.StatusOK {
		t.Fatalf("upload = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var desc struct {
		URL    string      `json:"url"`
		SHA256 string      `json:"sha256"`
		Size   int         `json:"size"`
		Type   string      `json:"type"`
		NIP94  [][]string  `json:"nip94"`
		Extra  interface{} `json:"-"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &desc); err != nil {
		t.Fatal(err)
	}
	if desc.SHA256 != sha || desc.Size != len(wirePNG) {
		t.Errorf("descriptor = %s/%d, want %s/%d", desc.SHA256, desc.Size, sha, len(wirePNG))
	}
	// Sniffed, NOT the client's declared text/plain.
	if desc.Type != "image/png" {
		t.Errorf("type = %q, want image/png (sniffed, not the client's claim)", desc.Type)
	}
	// The URL keeps the extension khatru used to emit.
	if !strings.HasSuffix(desc.URL, sha+".png") {
		t.Errorf("url = %q, want it to end in %s.png", desc.URL, sha)
	}
	if !d.store.Has(sha) {
		t.Fatal("blob should be stored")
	}

	// BUD-08: nip94 tags present, and every value agrees with the descriptor.
	got := map[string]string{}
	for _, tag := range desc.NIP94 {
		if len(tag) < 2 {
			t.Fatalf("nip94 entry %v must have at least 2 elements", tag)
		}
		got[tag[0]] = tag[1]
	}
	for k, want := range map[string]string{"url": desc.URL, "x": desc.SHA256, "m": desc.Type} {
		if got[k] != want {
			t.Errorf("nip94 %q = %q, want %q", k, got[k], want)
		}
	}
	if got["size"] == "" {
		t.Error("nip94 should carry a size tag")
	}

	// /media is the same implementation with a t=media token.
	other := []byte("plain bytes for the media endpoint")
	if rec := put("/media", authHdr(ownerSgn, "upload", blossom.SHA256Hex(other)), other, nil); rec.Code != http.StatusForbidden {
		t.Errorf("wrong verb on /media = %d, want 403", rec.Code)
	}
	rec = put("/media", authHdr(ownerSgn, "media", blossom.SHA256Hex(other)), other, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("media upload = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if !d.store.Has(blossom.SHA256Hex(other)) {
		t.Error("media blob should be stored verbatim")
	}

	// An oversize declaration is refused before the token is even verified, so a
	// flood of them costs no signature checks. Note the deliberately invalid token.
	req := httptest.NewRequest(http.MethodPut, "/upload", strings.NewReader("x"))
	req.Host = "local"
	req.Header.Set("Authorization", "Nostr not-a-token")
	req.ContentLength = d.cfg.MaxBlobSize + 1
	rec = httptest.NewRecorder()
	Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), d).ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversize = %d, want 413 (before auth)", rec.Code)
	}
}

// The stored content type and URL extension are derived from the BYTES, with the
// client's declared type consulted only where sniffing is structurally blind.
// This table is the guard against silently changing what gets stored: taking over
// PUT /upload from khatru first flattened JSON and CSV to text/plain (extension
// .asc) and turned APKs into plain zips, because http.DetectContentType answers
// text/plain for any printable bytes and application/zip for an APK.
func TestSniffBlobType(t *testing.T) {
	apk := "application/vnd.android.package-archive"
	zip := append([]byte{0x50, 0x4b, 0x03, 0x04}, bytes.Repeat([]byte{0}, 40)...)
	cases := []struct {
		name     string
		body     []byte
		declared string
		wantType string
		wantExt  string
	}{
		{"png beats a lying declared type", wirePNG, "text/plain", "image/png", ".png"},
		{"json keeps its declared type", []byte(`{"a":1}`), "application/json", "application/json", ".json"},
		{"csv keeps its declared type", []byte("a,b\n1,2\n"), "text/csv", "text/csv", ".csv"},
		{"plain text stays plain", []byte("just words\n"), "text/plain", "text/plain", ".txt"},
		{"text with no declared type stays plain", []byte("just words\n"), "", "text/plain", ".txt"},
		{"an apk is not a plain zip", zip, apk, apk, ".apk"},
		{"a zip stays a zip", zip, "application/zip", "application/zip", ".zip"},
		{"binary text cannot be relabelled as html", []byte{0x00, 0x01, 0x02, 0x03}, "text/html", "text/html", ".html"},
		{"printable bytes cannot be relabelled as a binary type", []byte("hello there"), "application/octet-stream", "text/plain", ".txt"},
		{"unknown bytes with no claim fall back", []byte{0x00, 0x01, 0x02, 0x03}, "", "application/octet-stream", ".bin"},
	}
	for _, c := range cases {
		gotType, gotExt := sniffBlobType(c.body, c.declared)
		if gotType != c.wantType {
			t.Errorf("%s: type = %q, want %q", c.name, gotType, c.wantType)
		}
		if gotExt != c.wantExt {
			t.Errorf("%s: ext = %q, want %q", c.name, gotExt, c.wantExt)
		}
	}
	// /mirror hands over a source server's raw header, parameters included.
	if _, ext := "", wireBlobExt("image/jpeg; charset=binary"); ext != ".jpg" {
		t.Errorf("wireBlobExt with parameters = %q, want .jpg", ext)
	}
}

// HEAD /upload is BUD-06's pre-flight. Its contract with the real upload matters:
// hanami's own client treats a 413 here as final and never sends the bytes, so a
// false "full" is worse than no pre-flight at all.
func TestUploadWouldAccept(t *testing.T) {
	ownerSK := nostr.GeneratePrivateKey()
	ownerPK, _ := nostr.GetPublicKey(ownerSK)
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	d, _ := ownerMemberDash(t, ownerNpub)
	ownerSgn, _ := signer.NewLocal(ownerSK)
	d.cfg.MaxBlobSize = 1 << 20

	sha := blossom.SHA256Hex(wirePNG)
	head := func(hdrs map[string]string, withAuth bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodHead, "/upload", nil)
		req.Host = "local"
		if withAuth {
			h, err := blossom.AuthHeader(context.Background(), ownerSgn, "upload", "http://local", sha)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", h)
		}
		for k, v := range hdrs {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), d).ServeHTTP(rec, req)
		return rec
	}
	full := map[string]string{"X-SHA-256": sha, "X-Content-Type": "image/png", "X-Content-Length": "67"}

	if rec := head(full, true); rec.Code != http.StatusOK {
		t.Errorf("valid pre-flight = %d, want 200", rec.Code)
	}
	if rec := head(full, false); rec.Code != http.StatusUnauthorized {
		t.Errorf("no auth = %d, want 401", rec.Code)
	}
	// BUD-06 per-header codes, checked before auth so the client learns the real problem.
	for _, c := range []struct {
		name string
		hdrs map[string]string
		want int
	}{
		{"missing length", map[string]string{"X-SHA-256": sha}, http.StatusLengthRequired},
		{"malformed length", map[string]string{"X-SHA-256": sha, "X-Content-Length": "abc"}, http.StatusBadRequest},
		{"missing sha", map[string]string{"X-Content-Length": "67"}, http.StatusBadRequest},
		{"malformed sha", map[string]string{"X-SHA-256": "nope", "X-Content-Length": "67"}, http.StatusBadRequest},
		{"over the size cap", map[string]string{"X-SHA-256": sha, "X-Content-Length": "99999999"}, http.StatusRequestEntityTooLarge},
	} {
		if rec := head(c.hdrs, true); rec.Code != c.want {
			t.Errorf("%s = %d, want %d", c.name, rec.Code, c.want)
		}
	}

	// Quota: the pre-flight must agree with the enforcer. A member whose quota is
	// full is told 413, but a re-upload of a blob they ALREADY own is free and must
	// pre-clear, since the real upload would accept it.
	if err := d.cfg.SetMemberQuota(ownerPK, 100); err != nil {
		t.Fatal(err)
	}
	if rec := head(map[string]string{"X-SHA-256": sha, "X-Content-Length": "99999"}, true); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("over-quota pre-flight = %d, want 413", rec.Code)
	}
	if err := d.keepLocal(context.Background(), ownerPK, sha, ".png", "image/png", wirePNG); err != nil {
		t.Fatal(err)
	}
	if rec := head(full, true); rec.Code != http.StatusOK {
		t.Errorf("re-upload of an owned blob = %d, want 200 (dedup is free)", rec.Code)
	}
}

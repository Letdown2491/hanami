package blossom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A BUD-06 HEAD /upload that rejects the content (415) stops Upload before the
// PUT, so we never waste the transfer on a server that would reject it.
func TestUploadPrecheckRejectsBeforePut(t *testing.T) {
	s := testSigner(t)
	putHit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodHead && r.URL.Path == "/upload":
			w.Header().Set("x-reason", "unsupported media type")
			w.WriteHeader(http.StatusUnsupportedMediaType)
		case r.Method == http.MethodPut && r.URL.Path == "/upload":
			putHit = true
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	_, err := Upload(context.Background(), srv.URL, []byte("payload"), "application/octet-stream", s)
	if err == nil {
		t.Fatal("Upload should fail when the server rejects the content in HEAD /upload")
	}
	if !strings.Contains(err.Error(), "won't accept") {
		t.Errorf("error = %q, want a won't-accept message", err)
	}
	if putHit {
		t.Error("PUT /upload should not be sent after a 415 pre-check")
	}
}

// A server without BUD-06 (HEAD /upload → 404) is not blocked: the PUT is
// authoritative and proceeds.
func TestUploadPrecheckProceedsWhenUnimplemented(t *testing.T) {
	s := testSigner(t)
	putHit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodHead && r.URL.Path == "/upload":
			w.WriteHeader(http.StatusNotFound) // endpoint not implemented
		case r.Method == http.MethodPut && r.URL.Path == "/upload":
			putHit = true
			_ = json.NewEncoder(w).Encode(BlobDescriptor{SHA256: SHA256Hex([]byte("payload"))})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	if _, err := Upload(context.Background(), srv.URL, []byte("payload"), "", s); err != nil {
		t.Fatalf("Upload should proceed when HEAD /upload is unimplemented: %v", err)
	}
	if !putHit {
		t.Error("PUT /upload should be sent when the pre-check does not reject")
	}
}

// FetchBlob retries a read that a server gates behind BUD-11 auth: a bare GET 401s
// and, given a signer, a second GET carrying a token succeeds.
func TestFetchBlobAuthOn401(t *testing.T) {
	s := testSigner(t)
	body := []byte("gated blob bytes")
	sha := SHA256Hex(body)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/"+sha {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	// With a signer: the 401 is retried with a get token and succeeds.
	got, err := FetchBlob(context.Background(), nil, []string{srv.URL}, sha, s)
	if err != nil {
		t.Fatalf("FetchBlob with a signer should succeed against a gated server: %v", err)
	}
	if string(got) != string(body) {
		t.Errorf("body = %q, want %q", got, body)
	}

	// Without a signer: no retry, the 401 stands.
	if _, err := FetchBlob(context.Background(), nil, []string{srv.URL}, sha); err == nil {
		t.Error("FetchBlob without a signer should fail against a gated server")
	}
}

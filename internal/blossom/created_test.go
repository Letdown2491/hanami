package blossom

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// BUD-02 and BUD-04 answer 201 Created for a newly stored blob and 200 for one the
// server already had. Both mean the blob is there; anything else is a failure.
func TestUploadAndMirrorAcceptCreated(t *testing.T) {
	s := testSigner(t)
	ctx := context.Background()
	body := []byte("a newly stored blob")
	sha := SHA256Hex(body)

	for _, tc := range []struct {
		status int
		ok     bool
	}{
		{http.StatusOK, true},
		{http.StatusCreated, true},
		{http.StatusAccepted, false},
		{http.StatusForbidden, false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			if r.Method == http.MethodHead {
				return // BUD-06 pre-check: go ahead
			}
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, `{"sha256":"`+sha+`"}`)
		}))
		_, upErr := Upload(ctx, srv.URL, body, "text/plain", s)
		_, streamErr := UploadStream(ctx, srv.URL, strings.NewReader(string(body)), sha, int64(len(body)), "text/plain", s)
		mirrorErr := Mirror(ctx, srv.URL, "https://example.com/"+sha, sha, s)
		srv.Close()
		for name, err := range map[string]error{"Upload": upErr, "UploadStream": streamErr, "Mirror": mirrorErr} {
			if (err == nil) != tc.ok {
				t.Errorf("%s on HTTP %d: err = %v, want ok = %v", name, tc.status, err, tc.ok)
			}
		}
	}
}

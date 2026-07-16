package dashboard

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hanami/internal/session"
)

// posterURLs returns a cached-poster URL once one exists on disk, and a capture
// source (the right blob URL, public vs private) until then.
func TestPosterURLs(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	const pk = "pubkeyhex"
	sha := strings.Repeat("a", 64)

	// Public: no poster yet → capture from /blob.
	if thumb, cap := d.posterURLs(pk, sha, false); thumb != "" || cap != "/blob?sha="+sha {
		t.Errorf("public uncached = (%q,%q), want capture from /blob", thumb, cap)
	}
	// Public: poster cached → served via /thumb, no capture.
	writeFile(t, d.thumbPath(sha))
	if thumb, cap := d.posterURLs(pk, sha, false); thumb != "/thumb?sha="+sha || cap != "" {
		t.Errorf("public cached = (%q,%q), want /thumb, no capture", thumb, cap)
	}

	// Private: no poster yet → capture from the decrypt-serving blob URL.
	if thumb, cap := d.posterURLs(pk, sha, true); thumb != "" || cap != "/app/private-blob?sha="+sha {
		t.Errorf("private uncached = (%q,%q), want capture from /app/private-blob", thumb, cap)
	}
	// Private: poster cached under the per-owner path → served via /thumb?p=1.
	writeFile(t, d.privateThumbPath(pk, sha))
	if thumb, cap := d.posterURLs(pk, sha, true); thumb != "/thumb?sha="+sha+"&p=1" || cap != "" {
		t.Errorf("private cached = (%q,%q), want /thumb&p=1, no capture", thumb, cap)
	}
	// A different member has no poster for the same sha (per-owner isolation).
	if thumb, _ := d.posterURLs("otherpk", sha, true); thumb != "" {
		t.Errorf("another member should not see the owner's private poster, got %q", thumb)
	}
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

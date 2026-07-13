package blobstore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A traversal "sha" must never become a filesystem path — StoreBlob/LoadBlob/
// DeleteBlob reject anything that isn't 64-char lowercase hex.
func TestStoreRejectsTraversalSHA(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	bad := []string{
		"../../../../tmp/evil",
		strings.Repeat("../", 20) + "etc/x",
		"AB" + strings.Repeat("a", 62), // uppercase
		"short",
		strings.Repeat("g", 64), // non-hex
	}
	for _, sha := range bad {
		if err := s.StoreBlob(ctx, sha, "", []byte("x")); err == nil {
			t.Errorf("StoreBlob(%q) should be rejected", sha)
		}
		if s.Has(sha) {
			t.Errorf("Has(%q) should be false", sha)
		}
	}
	// Nothing escaped the data dir.
	if _, err := os.Stat(filepath.Join(dir, "..", "tmp", "evil")); err == nil {
		t.Error("a traversal write escaped the data directory")
	}

	// A valid sha still works.
	good := strings.Repeat("a", 64)
	if err := s.StoreBlob(ctx, good, "", []byte("ok")); err != nil {
		t.Errorf("valid sha rejected: %v", err)
	}
	if !s.Has(good) {
		t.Error("valid blob should be present")
	}
}

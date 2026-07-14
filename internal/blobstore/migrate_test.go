package blobstore

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A legacy index.json is imported on first open, then kept as a .migrated backup.
func TestMigrateFromJSON(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "blobs"), 0o700); err != nil {
		t.Fatal(err)
	}
	sha := hex64('a')
	legacy := map[string]any{
		sha: map[string]any{
			"descriptor": map[string]any{
				"sha256": sha, "size": 123, "type": "text/plain",
				"uploaded": 42, "url": "http://x/" + sha,
			},
			"owners": map[string]bool{"alice": true, "bob": true},
		},
	}
	data, _ := json.Marshal(legacy)
	if err := os.WriteFile(filepath.Join(dir, "index.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	d, _ := s.Get(ctx, sha)
	if d == nil || d.Size != 123 || d.Type != "text/plain" || d.URL != "http://x/"+sha {
		t.Fatalf("descriptor not migrated faithfully: %+v", d)
	}
	// Both owners imported; usage counts the shared blob for each.
	if u := s.UsageByOwner(); u["alice"] != 123 || u["bob"] != 123 {
		t.Errorf("owners not migrated: %+v", u)
	}
	// The JSON file is renamed to a backup, not deleted.
	if _, err := os.Stat(filepath.Join(dir, "index.json")); !os.IsNotExist(err) {
		t.Error("index.json should be renamed after migration")
	}
	if _, err := os.Stat(filepath.Join(dir, "index.json.migrated")); err != nil {
		t.Error("index.json.migrated backup should exist")
	}

	// Reopen: DB is non-empty and there's no index.json, so nothing re-imports and
	// the data persists.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if d, _ := s2.Get(ctx, sha); d == nil {
		t.Error("data should persist across reopen")
	}
}

// With no legacy file, Open just starts empty (no migration, no error).
func TestOpenFreshNoMigration(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if c, b := s.Stats(); c != 0 || b != 0 {
		t.Errorf("fresh store should be empty, got count=%d bytes=%d", c, b)
	}
}

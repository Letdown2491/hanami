package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"hanami/internal/config"
)

// Load must tighten a pre-existing, loosely-permissioned data dir to 0700 (F24),
// so the SQLite stores + node key under it aren't readable by other local users
// even when the dir was created by a host/volume mount at a wider mode.
func TestLoadHardensDataDir(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil { // pre-existing, world-readable
		t.Fatal(err)
	}
	if err := os.Chmod(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(root, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("data_dir = \""+dataDir+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := config.Load(cfgPath); err != nil {
		t.Fatal(err)
	}

	fi, err := os.Stat(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o700 {
		t.Errorf("data dir perm = %04o, want 0700 (Load must tighten a pre-existing loose dir)", perm)
	}
}

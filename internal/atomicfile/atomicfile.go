// Package atomicfile provides the one small-state persistence primitive hanami's
// JSON sidecar files (durability prefs, instance prefs, profiles, peers, sessions)
// share: an atomic, crash-safe, CONCURRENCY-safe file replace.
//
// The pattern it replaces, writing to a fixed "<path>.tmp" then renaming, is atomic
// against crashes but NOT against concurrent writers: two goroutines writing the same
// fixed temp name interleave their bytes and then rename a corrupt file into place
// (that exact failure corrupted session.json once concurrent discovery persisted it;
// see session.FileStore.SaveAll). This helper writes each call to a UNIQUE temp file
// (os.CreateTemp) in the destination's directory, so concurrent callers can only race
// over which complete, well-formed copy wins the final rename, never produce a torn one.
package atomicfile

import (
	"os"
	"path/filepath"
)

// WriteFile atomically replaces path with data (mode 0600, for hanami's private state
// files). Safe for concurrent callers: each write goes to its own temp file; last
// complete write wins the rename. The destination directory must exist.
func WriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // harmless no-op after a successful rename; cleans up on error
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

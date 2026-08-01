// Package blobstore is hanami's content-addressed blob storage. Bytes live at
// <dir>/blobs/<sha256>; the ownership index (which member owns which blob, plus
// the descriptor metadata that /list returns) lives in a SQLite database at
// <dir>/index.db. The Store both implements khatru/blossom.BlobIndex and supplies
// the StoreBlob/LoadBlob/DeleteBlob byte operations the BlossomServer calls, the
// two halves khatru keeps separate (metadata vs. bytes).
//
// Bytes stay deliberately filesystem-first: a blob is identified by its sha256 and
// dedupes for free. Only the index is in SQLite, so listing and per-member usage
// are indexed queries that scale to many thousands of blobs, without pulling blob
// bytes into the database.
package blobstore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// validSHA reports whether s is a 64-char lowercase-hex content address. Every
// byte operation gates on it so a traversal string (e.g. "../../etc/cron.d/x")
// can never become a filesystem path via blobPath, defense in depth behind the
// handlers' own isSHA256 checks, and the backstop for shas that arrive from a
// remote server's /list response (which the dashboard handlers don't pre-validate).
func validSHA(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// Store is a content-addressed blob store (bytes on disk) + a SQLite ownership
// index.
type Store struct {
	dir string
	db  *sql.DB
	// gcMu serializes ownership creation (Keep) against orphan byte-deletion
	// (Release/ReleaseAllFor). The index (SQLite) and the bytes (filesystem) are
	// separate stores; without this a re-upload of identical content committing
	// between an orphan's index-delete and its byte-delete could be left with an
	// index row but no bytes. Always acquired BEFORE the DB connection, so it never
	// deadlocks with the DB's own serialization. Read paths don't take it.
	gcMu sync.Mutex

	// Per-pubkey memo of UsedBytes. The uncached query sums a JOIN across every
	// blob a member owns, on a single SQLite connection, and the quota gate runs it
	// on every upload; a long scan there also queues blob GETs behind it. Guarded by
	// a per-pubkey generation counter rather than plain invalidation, so a slow read
	// that raced a commit cannot write its stale sum back into the cache afterwards.
	//
	// INVARIANT: every write that can change a pubkey's owned bytes must call
	// usedDirty with that pubkey after it commits. The paths are Keep (keepRow),
	// Delete, releaseOne, and both branches of ReleaseAllFor. Miss one and that
	// member's quota is enforced against a stale total until the process restarts.
	usedMu  sync.Mutex
	usedGen map[string]uint64
	used    map[string]usedEntry
}

// usedEntry is a cached UsedBytes result, tagged with the generation it was
// computed at so a racing write invalidates it.
type usedEntry struct {
	gen   uint64
	bytes int64
}

// Open readies the store rooted at dir: the blob directory and the SQLite index.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "blobs"), 0o700); err != nil {
		return nil, err
	}
	db, err := openDB(filepath.Join(dir, "index.db"))
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir, db: db, usedGen: map[string]uint64{}, used: map[string]usedEntry{}}, nil
}

// Close releases the index database. The blob bytes need no closing.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) blobPath(sha string) string { return filepath.Join(s.dir, "blobs", sha) }

// --- byte operations (wired to BlossomServer.StoreBlob/LoadBlob/DeleteBlob) ---

// StoreBlob writes the blob bytes. Content-addressed, so the same sha256
// overwrites identical content harmlessly. The write is atomic (temp file then
// rename) so a disk-full or a kill mid-write never leaves a truncated file at the
// canonical sha path, which Has() would report present, hiding the corruption
// from healing. A unique temp name avoids collisions when two uploads of the same
// content race.
func (s *Store) StoreBlob(ctx context.Context, sha256 string, ext string, body []byte) error {
	if !validSHA(sha256) {
		return fmt.Errorf("blobstore: refusing non-hex sha %q", sha256)
	}
	final := s.blobPath(sha256)
	f, err := os.CreateTemp(filepath.Dir(final), ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(body); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	// Flush the bytes to disk BEFORE the rename commits, so a power loss can't leave the
	// rename durable over unflushed (zero/torn) data blocks under a valid sha.
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return err
	}
	return fsyncDir(filepath.Dir(final))
}

// fsyncDir flushes a directory's entries so a rename into it survives power loss, not
// just a process crash. Best paired with an f.Sync() of the file before the rename.
func fsyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		d.Close()
		return err
	}
	return d.Close()
}

// StoreBlobStream writes bytes from r to a content-addressed blob, computing the
// sha256 as it streams, so a large blob is never held in memory and the caller
// need not know the hash in advance. Returns the computed sha and byte count.
// Atomic like StoreBlob (temp file, then rename to the sha path). Ownership is
// NOT recorded, the caller checks the returned size against quota, then either
// Keep()s the blob or DeleteBlob()s the unclaimed bytes.
func (s *Store) StoreBlobStream(ctx context.Context, r io.Reader) (sha string, size int64, err error) {
	dir := filepath.Dir(s.blobPath("0"))
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", 0, err
	}
	tmp := f.Name()
	h := sha256.New()
	n, err := io.Copy(f, io.TeeReader(r, h))
	if err != nil {
		f.Close()
		os.Remove(tmp)
		return "", 0, err
	}
	// Flush before the rename commits (power-loss durability); see StoreBlob.
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return "", 0, err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return "", 0, err
	}
	sha = hex.EncodeToString(h.Sum(nil))
	final := s.blobPath(sha)
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return "", 0, err
	}
	if err := fsyncDir(filepath.Dir(final)); err != nil {
		return "", 0, err
	}
	return sha, n, nil
}

// LoadBlob opens the blob for reading. The returned *os.File is an io.ReadSeeker
// so khatru's http.ServeContent can honour Range requests (media seeking).
//
// NOTE: khatru's blob handler does not Close the reader it receives. Go's
// runtime finalizer on *os.File reclaims the fd at GC, so this is not a
// permanent leak, but a later custom handler should close explicitly to bound
// fd usage under load. Tracked as a migration follow-up.
func (s *Store) LoadBlob(ctx context.Context, sha256 string, ext string) (io.ReadSeeker, error) {
	if !validSHA(sha256) {
		return nil, fmt.Errorf("blobstore: invalid sha %q", sha256)
	}
	f, err := os.Open(s.blobPath(sha256))
	if err != nil {
		return nil, err
	}
	return f, nil
}

// Has reports whether the blob bytes are present locally. Used by the client's
// in-process fast-path to skip the network for blobs this instance holds.
func (s *Store) Has(sha256 string) bool {
	if !validSHA(sha256) {
		return false
	}
	_, err := os.Stat(s.blobPath(sha256))
	return err == nil
}

// removeBytes deletes the blob bytes unconditionally. The caller has already
// decided, under gcMu, that the blob is orphaned. Absence is not an error.
func (s *Store) removeBytes(sha256 string) error {
	if !validSHA(sha256) {
		return fmt.Errorf("blobstore: invalid sha %q", sha256)
	}
	err := os.Remove(s.blobPath(sha256))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// DeleteBlob removes the blob bytes, but only if no index row still claims the sha
// (checked under gcMu). khatru's wire DELETE path removes ownership and then, in a
// SEPARATE call, deletes the bytes; a re-upload of identical content can re-create
// the row in that gap, so this guard refuses to delete bytes a live row points to.
// Idempotent. hanami's own delete paths use Release (refcounted) instead.
func (s *Store) DeleteBlob(ctx context.Context, sha256 string, ext string) error {
	if !validSHA(sha256) {
		return fmt.Errorf("blobstore: invalid sha %q", sha256)
	}
	s.gcMu.Lock()
	defer s.gcMu.Unlock()
	if s.hasRow(sha256) {
		return nil // a row still claims these bytes; keep them
	}
	return s.removeBytes(sha256)
}

// StoredBlob is a blob the instance holds, for the operator dashboard.
type StoredBlob struct {
	SHA256   string
	Size     int64
	Type     string
	Uploaded int64
	URL      string
	Owners   []string
}

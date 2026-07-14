// Package blobstore is hanami's content-addressed blob storage. Bytes live at
// <dir>/blobs/<sha256>; an ownership index (which member uploaded which blob,
// plus the descriptor metadata that /list returns) is persisted as JSON at
// <dir>/index.json. The Store both implements khatru/blossom.BlobIndex and
// supplies the StoreBlob/LoadBlob/DeleteBlob byte operations the BlossomServer
// calls, the two halves khatru keeps separate (metadata vs. bytes).
//
// This is deliberately filesystem-first to match hanami's design: a blob is
// identified by its sha256 and dedupes for free. A future revision can swap the
// JSON index for an embedded KV store without changing the interface.
package blobstore

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/fiatjaf/khatru/blossom"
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

type record struct {
	Descriptor blossom.BlobDescriptor `json:"descriptor"`
	Owners     map[string]bool        `json:"owners"` // pubkey -> owns
}

// Store is a content-addressed blob store + ownership index.
type Store struct {
	dir     string
	mu      sync.RWMutex
	index   map[string]*record // sha256 -> record
	writeMu sync.Mutex         // serializes index-file writes (flush runs off s.mu)
}

// Open readies the store rooted at dir, loading any existing index.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "blobs"), 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, index: map[string]*record{}}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) indexPath() string          { return filepath.Join(s.dir, "index.json") }
func (s *Store) blobPath(sha string) string { return filepath.Join(s.dir, "blobs", sha) }

func (s *Store) load() error {
	data, err := os.ReadFile(s.indexPath())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, &s.index)
}

// flush persists the index to disk. It snapshots the index under a read lock,
// then marshals and writes the bytes OUTSIDE any lock, so a single upload/delete
// no longer holds the store lock across a full marshal + file write (which used
// to serialize every concurrent store operation behind it). writeMu serializes
// the file writes themselves. Callers must NOT hold s.mu.
func (s *Store) flush() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.RLock()
	snap := make(map[string]*record, len(s.index))
	for sha, r := range s.index {
		cp := *r
		cp.Owners = maps.Clone(r.Owners)
		snap[sha] = &cp
	}
	s.mu.RUnlock()

	data, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	tmp := s.indexPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.indexPath())
}

// --- byte operations (wired to BlossomServer.StoreBlob/LoadBlob/DeleteBlob) ---

// StoreBlob writes the blob bytes. Content-addressed, so the same sha256
// overwrites identical content harmlessly.
func (s *Store) StoreBlob(ctx context.Context, sha256 string, ext string, body []byte) error {
	if !validSHA(sha256) {
		return fmt.Errorf("blobstore: refusing non-hex sha %q", sha256)
	}
	return os.WriteFile(s.blobPath(sha256), body, 0o600)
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

// StoredBlob is a blob the instance holds, for the operator dashboard.
type StoredBlob struct {
	SHA256   string
	Size     int64
	Type     string
	Uploaded int64
	URL      string
	Owners   []string
}

// All returns every stored blob, newest first, the dashboard's in-process read
// of the local store (the torii "dashboard reads the store directly" pattern).
func (s *Store) All() []StoredBlob {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]StoredBlob, 0, len(s.index))
	for sha, r := range s.index {
		owners := make([]string, 0, len(r.Owners))
		for pk := range r.Owners {
			owners = append(owners, pk)
		}
		out = append(out, StoredBlob{
			SHA256:   sha,
			Size:     int64(r.Descriptor.Size),
			Type:     r.Descriptor.Type,
			Uploaded: int64(r.Descriptor.Uploaded),
			URL:      r.Descriptor.URL,
			Owners:   owners,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Uploaded > out[j].Uploaded })
	return out
}

// Stats returns the blob count and total stored bytes.
func (s *Store) Stats() (count int, totalBytes int64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.index {
		count++
		totalBytes += int64(r.Descriptor.Size)
	}
	return count, totalBytes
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

// DeleteBlob removes the blob bytes. Absence is not an error (idempotent).
func (s *Store) DeleteBlob(ctx context.Context, sha256 string, ext string) error {
	if !validSHA(sha256) {
		return fmt.Errorf("blobstore: invalid sha %q", sha256)
	}
	err := os.Remove(s.blobPath(sha256))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// --- blossom.BlobIndex (metadata / ownership) ---

// Keep records that pubkey owns the described blob.
func (s *Store) Keep(ctx context.Context, blob blossom.BlobDescriptor, pubkey string) error {
	s.mu.Lock()
	r := s.index[blob.SHA256]
	if r == nil {
		r = &record{Owners: map[string]bool{}}
		s.index[blob.SHA256] = r
	}
	// Never downgrade a known content-type to empty (a repair that lacked the
	// type would otherwise blank a good one, turning the file into "Other").
	if blob.Type == "" && r.Descriptor.Type != "" {
		blob.Type = r.Descriptor.Type
	}
	r.Descriptor = blob
	r.Owners[pubkey] = true
	s.mu.Unlock()
	return s.flush()
}

// BackfillTypes fills a content-type for any stored blob that lacks one (or has
// the generic application/octet-stream) by sniffing its first bytes. Returns the
// number updated. A one-time repair for blobs an earlier durability repair
// stored without a MIME; encrypted private ciphertext sniffs as octet-stream, so
// it's left untouched. Files are read without holding the lock.
func (s *Store) BackfillTypes() (int, error) {
	s.mu.RLock()
	var candidates []string
	for sha, r := range s.index {
		if t := r.Descriptor.Type; t == "" || t == "application/octet-stream" {
			candidates = append(candidates, sha)
		}
	}
	s.mu.RUnlock()

	detected := make(map[string]string, len(candidates))
	for _, sha := range candidates {
		f, err := os.Open(s.blobPath(sha))
		if err != nil {
			continue
		}
		head := make([]byte, 512)
		n, _ := f.Read(head)
		f.Close()
		if t := http.DetectContentType(head[:n]); t != "" && t != "application/octet-stream" {
			detected[sha] = t
		}
	}
	if len(detected) == 0 {
		return 0, nil
	}

	s.mu.Lock()
	n := 0
	for sha, t := range detected {
		if r := s.index[sha]; r != nil && r.Descriptor.Type != t {
			r.Descriptor.Type = t
			n++
		}
	}
	s.mu.Unlock()
	if n == 0 {
		return 0, nil
	}
	return n, s.flush()
}

// List streams the descriptors owned by pubkey.
func (s *Store) List(ctx context.Context, pubkey string) (chan blossom.BlobDescriptor, error) {
	s.mu.RLock()
	var out []blossom.BlobDescriptor
	for _, r := range s.index {
		if r.Owners[pubkey] {
			out = append(out, r.Descriptor)
		}
	}
	s.mu.RUnlock()

	ch := make(chan blossom.BlobDescriptor)
	go func() {
		defer close(ch)
		for _, d := range out {
			select {
			case ch <- d:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}

// Get returns the descriptor for a sha256, or (nil, nil) if unknown.
func (s *Store) Get(ctx context.Context, sha256 string) (*blossom.BlobDescriptor, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r := s.index[sha256]
	if r == nil {
		return nil, nil
	}
	d := r.Descriptor
	return &d, nil
}

// Delete drops pubkey's ownership; when the last owner is gone the index entry
// is removed. (The byte deletion is handled separately via DeleteBlob.)
func (s *Store) Delete(ctx context.Context, sha256 string, pubkey string) error {
	s.mu.Lock()
	r := s.index[sha256]
	if r == nil {
		s.mu.Unlock()
		return nil
	}
	delete(r.Owners, pubkey)
	if len(r.Owners) == 0 {
		delete(s.index, sha256)
	}
	s.mu.Unlock()
	return s.flush()
}

// Release drops pubkey's ownership of sha and removes the bytes only when no
// other owner remains (refcounted deletion). Absence is not an error. The
// dashboard's own delete paths use this instead of DeleteBlob so one member's
// delete can't remove a blob another member also owns. Byte removal happens
// after the index update (not under the lock), matching the wire path's
// Delete-then-DeleteBlob pattern.
func (s *Store) Release(ctx context.Context, sha256, pubkey string) error {
	if !validSHA(sha256) {
		return fmt.Errorf("blobstore: invalid sha %q", sha256)
	}
	s.mu.Lock()
	r := s.index[sha256]
	if r != nil {
		delete(r.Owners, pubkey)
	}
	orphaned := r == nil || len(r.Owners) == 0
	if orphaned {
		delete(s.index, sha256)
	}
	s.mu.Unlock()
	if err := s.flush(); err != nil {
		return err
	}
	if orphaned {
		return s.DeleteBlob(ctx, sha256, "")
	}
	return nil
}

// UsageByOwner returns the total bytes each pubkey owns. Usage is logical: a blob
// shared by several members counts toward each. Backs per-member quotas + the
// admin view.
func (s *Store) UsageByOwner() map[string]int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]int64{}
	for _, r := range s.index {
		for pk := range r.Owners {
			out[pk] += int64(r.Descriptor.Size)
		}
	}
	return out
}

// OverQuota reports whether storing addBytes for pubkey would push them past
// quota (quota <= 0 means unlimited). A blob pubkey already owns (matched by sha)
// is a re-store of bytes already counted, so it never trips the limit. Usage is
// logical, matching UsageByOwner.
func (s *Store) OverQuota(pubkey, sha string, addBytes, quota int64) bool {
	if quota <= 0 {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if r := s.index[sha]; r != nil && r.Owners[pubkey] {
		return false
	}
	var used int64
	for _, r := range s.index {
		if r.Owners[pubkey] {
			used += int64(r.Descriptor.Size)
		}
	}
	return used+addBytes > quota
}

// ReleaseAllFor drops pubkey's ownership of every blob it owns, removing the
// bytes of any blob left with no owner (refcounted, so a blob another member
// also owns is kept). Returns how many blobs' bytes were freed. Used to purge a
// removed member's files.
func (s *Store) ReleaseAllFor(ctx context.Context, pubkey string) (int, error) {
	s.mu.Lock()
	var orphaned []string
	for sha, r := range s.index {
		if !r.Owners[pubkey] {
			continue
		}
		delete(r.Owners, pubkey)
		if len(r.Owners) == 0 {
			delete(s.index, sha)
			orphaned = append(orphaned, sha)
		}
	}
	s.mu.Unlock()
	if err := s.flush(); err != nil {
		return 0, err
	}
	for _, sha := range orphaned {
		_ = s.DeleteBlob(ctx, sha, "")
	}
	return len(orphaned), nil
}

// Package shares is hanami's server-side share-link store: the persisted state
// that makes expiring, revocable share links possible (docs / memory: "Model P").
//
// A fragment-key link (key in the URL, recipient decrypts) can never expire — the
// recipient keeps the key and decrypts the immutable ciphertext forever. Real
// expiry/revocation requires the server to mediate every access, so a share
// records the file's decryption key (captured at creation, while the owner is
// signed in and the daemon can decrypt their list) plus a policy (expiry, an
// optional recipient npub, a revoked flag). The public /s/<id> endpoint checks
// the policy, decrypts, and serves — the owner need not be online at access time.
//
// The stored key is the deliberate cost of on-demand serving: it lets the trusted
// daemon decrypt a file its owner chose to share. Blossom/relays still only ever
// hold ciphertext.
package shares

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Share is one share link's record.
type Share struct {
	ID      string   `json:"id"`                // unguessable; the bearer capability
	Owner   string   `json:"owner"`             // pubkey (hex) whose private file this is
	SHA     string   `json:"sha"`               // ciphertext hash (Blossom address)
	Key     string   `json:"key"`               // base64 AES-256 key, captured at creation
	IV      string   `json:"iv"`                // base64 GCM nonce
	Name    string   `json:"name"`              // plaintext filename, for the recipient
	Mime    string   `json:"mime"`              // plaintext MIME type
	Servers []string `json:"servers,omitempty"` // placement hints for the ciphertext
	// Recipient, when set (hex pubkey), gates the share: only that npub, after
	// signing a challenge, may view it. Empty = a bearer link (anyone with it).
	Recipient string `json:"recipient,omitempty"`
	Expiry    int64  `json:"expiry,omitempty"` // unix seconds; 0 = never expires
	Created   int64  `json:"created"`
	Revoked   bool   `json:"revoked,omitempty"`
}

// Expired reports whether the share is past its expiry as of now.
func (s Share) Expired(now time.Time) bool {
	return s.Expiry > 0 && now.Unix() >= s.Expiry
}

// Active reports whether the share can currently be accessed (not revoked, not
// expired). Recipient gating is checked separately by the caller.
func (s Share) Active(now time.Time) bool { return !s.Revoked && !s.Expired(now) }

// Store is a persisted set of shares, keyed by id.
type Store struct {
	mu   sync.RWMutex
	path string
	byID map[string]*Share
}

// Open loads (or initializes) the share store at path.
func Open(path string) (*Store, error) {
	s := &Store{path: path, byID: map[string]*Share{}}
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, err
	}
	var list []*Share
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	for _, sh := range list {
		if sh.ID != "" {
			s.byID[sh.ID] = sh
		}
	}
	return s, nil
}

// newID returns an unguessable 128-bit hex id.
func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Create assigns an id, stores the share, and persists. Created is stamped by the
// caller (pass time.Now().Unix()) so this stays deterministic for tests.
func (s *Store) Create(sh Share) (*Share, error) {
	id, err := newID()
	if err != nil {
		return nil, err
	}
	sh.ID = id
	s.mu.Lock()
	s.byID[id] = &sh
	err = s.saveLocked()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return &sh, nil
}

// Get returns a copy of the share with id, if present.
func (s *Store) Get(id string) (Share, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if sh, ok := s.byID[id]; ok {
		return *sh, true
	}
	return Share{}, false
}

// List returns the owner's shares, newest first.
func (s *Store) List(owner string) []Share {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Share
	for _, sh := range s.byID {
		if sh.Owner == owner {
			out = append(out, *sh)
		}
	}
	sortByCreatedDesc(out)
	return out
}

// Revoke marks the owner's share revoked. Returns false if it isn't theirs or
// doesn't exist (so a member can't revoke another's share).
func (s *Store) Revoke(id, owner string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	sh, ok := s.byID[id]
	if !ok || sh.Owner != owner {
		return false
	}
	sh.Revoked = true
	_ = s.saveLocked()
	return true
}

func (s *Store) saveLocked() error {
	list := make([]*Share, 0, len(s.byID))
	for _, sh := range s.byID {
		list = append(list, sh)
	}
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(s.path, b, 0o600)
}

func sortByCreatedDesc(sh []Share) {
	for i := 1; i < len(sh); i++ {
		for j := i; j > 0 && sh[j].Created > sh[j-1].Created; j-- {
			sh[j], sh[j-1] = sh[j-1], sh[j]
		}
	}
}

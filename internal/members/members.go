// Package members holds hanami's whitelist of npubs allowed to use the instance:
// mutable, persisted, and shared by the dashboard and the Blossom server (the
// server consults it through the *config.Config that embeds it). Seeded from
// config on first run; after that members.json is authoritative and the owner
// manages the list from the admin UI. The owner is always present, is re-derived
// from config every startup, and cannot be removed.
package members

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/nbd-wtf/go-nostr/nip19"
)

// Member is one whitelisted npub.
type Member struct {
	Pubkey string `json:"pubkey"`          // hex
	Npub   string `json:"npub"`            // bech32
	Quota  int64  `json:"quota,omitempty"` // byte quota; 0 = unlimited (enforced later)
	Owner  bool   `json:"owner,omitempty"` // the instance owner; always present, unremovable
	Added  int64  `json:"added"`           // unix seconds
}

// Store is the mutable, persisted whitelist.
type Store struct {
	mu      sync.RWMutex
	byPK    map[string]*Member
	ownerPK string
	path    string // "" disables persistence (tests)
}

func decodeNpub(npub string) (string, error) {
	prefix, value, err := nip19.Decode(npub)
	if err != nil || prefix != "npub" {
		return "", fmt.Errorf("%q is not a valid npub", npub)
	}
	pk, _ := value.(string)
	return pk, nil
}

// Open loads the whitelist from path, or seeds it from ownerNpub + seedNpubs on
// first run. ownerNpub may be "" (no owner set yet). A malformed seed npub is a
// fatal error. path "" disables persistence.
func Open(path, ownerNpub string, seedNpubs []string) (*Store, error) {
	s := &Store{byPK: map[string]*Member{}, path: path}
	loaded, err := s.load()
	if err != nil {
		return nil, err
	}
	if !loaded {
		for _, np := range seedNpubs {
			pk, err := decodeNpub(np)
			if err != nil {
				return nil, err
			}
			if s.byPK[pk] == nil {
				s.byPK[pk] = &Member{Pubkey: pk, Npub: np, Added: time.Now().Unix()}
			}
		}
	}
	// The owner is config-driven and re-derived every startup: ensure it's present
	// and the sole Owner.
	if ownerNpub != "" {
		pk, err := decodeNpub(ownerNpub)
		if err != nil {
			return nil, err
		}
		s.ownerPK = pk
		if s.byPK[pk] == nil {
			s.byPK[pk] = &Member{Pubkey: pk, Npub: ownerNpub, Added: time.Now().Unix()}
		}
		s.byPK[pk].Owner = true
	}
	if !loaded {
		if err := s.save(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) IsMember(pk string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.byPK[pk] != nil
}

func (s *Store) IsOwner(pk string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ownerPK != "" && pk == s.ownerPK
}

func (s *Store) OwnerPubkey() (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ownerPK, s.ownerPK != ""
}

func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.byPK)
}

// List returns every member, owner first then by add time.
func (s *Store) List() []Member {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Member, 0, len(s.byPK))
	for _, m := range s.byPK {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Owner != out[j].Owner {
			return out[i].Owner
		}
		if out[i].Added != out[j].Added {
			return out[i].Added < out[j].Added
		}
		return out[i].Npub < out[j].Npub
	})
	return out
}

// Add whitelists an npub. Returns an error for a malformed npub or an existing
// member.
func (s *Store) Add(npub string) (Member, error) {
	pk, err := decodeNpub(npub)
	if err != nil {
		return Member{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byPK[pk] != nil {
		return Member{}, fmt.Errorf("already a member")
	}
	m := &Member{Pubkey: pk, Npub: npub, Added: time.Now().Unix()}
	s.byPK[pk] = m
	if err := s.save(); err != nil {
		delete(s.byPK, pk)
		return Member{}, err
	}
	return *m, nil
}

// Remove drops a member. The owner cannot be removed. Removing an unknown pubkey
// is a no-op.
func (s *Store) Remove(pk string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.byPK[pk]
	if m == nil {
		return nil
	}
	if m.Owner {
		return fmt.Errorf("the owner can't be removed")
	}
	delete(s.byPK, pk)
	return s.save()
}

// SetQuota sets a member's byte quota (0 = unlimited). Unknown pubkey is a no-op.
func (s *Store) SetQuota(pk string, quota int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.byPK[pk]
	if m == nil {
		return nil
	}
	if quota < 0 {
		quota = 0
	}
	m.Quota = quota
	return s.save()
}

// Quota returns a member's byte quota (0 = unlimited).
func (s *Store) Quota(pk string) int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if m := s.byPK[pk]; m != nil {
		return m.Quota
	}
	return 0
}

func (s *Store) load() (bool, error) {
	if s.path == "" {
		return false, nil
	}
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var list []Member
	if err := json.Unmarshal(data, &list); err != nil {
		return false, err
	}
	for i := range list {
		m := list[i]
		m.Owner = false // ownership is re-derived from config
		s.byPK[m.Pubkey] = &m
	}
	return true, nil
}

// save writes the whole set atomically. The caller holds the lock.
func (s *Store) save() error {
	if s.path == "" {
		return nil
	}
	list := make([]Member, 0, len(s.byPK))
	for _, m := range s.byPK {
		list = append(list, *m)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

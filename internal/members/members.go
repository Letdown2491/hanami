// Package members holds hanami's whitelist of npubs allowed to use the instance:
// mutable, persisted, and shared by the dashboard and the Blossom server (the
// server consults it through the *config.Config that embeds it). Seeded from
// config on first run; after that the store is authoritative and the owner
// manages the list from the admin UI. The owner is always present, is re-derived
// from config every startup, and cannot be removed.
//
// Backed by SQLite (the same pure-Go modernc driver as the blob index and share
// store). The whitelist is kept as an in-memory map for the hot IsMember auth
// path; the DB is the durable copy, updated per mutation. A legacy members.json
// is imported on first open.
package members

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nbd-wtf/go-nostr/nip19"

	_ "modernc.org/sqlite" // registers the pure-Go "sqlite" driver
)

const schema = `
CREATE TABLE IF NOT EXISTS members (
  pubkey TEXT PRIMARY KEY,
  npub   TEXT    NOT NULL,
  quota  INTEGER NOT NULL DEFAULT 0,
  added  INTEGER NOT NULL DEFAULT 0
);`

// Member is one whitelisted npub. Owner is runtime-derived from config each
// startup (never persisted), so a config change always wins.
type Member struct {
	Pubkey string `json:"pubkey"`          // hex
	Npub   string `json:"npub"`            // bech32
	Name   string `json:"name,omitempty"`  // owner-assigned display label (optional)
	Quota  int64  `json:"quota,omitempty"` // byte quota; 0 = unlimited (enforced later)
	Owner  bool   `json:"owner,omitempty"` // the instance owner; always present, unremovable
	Added  int64  `json:"added"`           // unix seconds
}

// Store is the mutable, persisted whitelist.
type Store struct {
	mu      sync.RWMutex
	db      *sql.DB
	byPK    map[string]*Member // in-memory working copy (hot IsMember path)
	ownerPK string
}

func decodeNpub(npub string) (string, error) {
	prefix, value, err := nip19.Decode(npub)
	if err != nil || prefix != "npub" {
		return "", fmt.Errorf("%q is not a valid npub", npub)
	}
	pk, _ := value.(string)
	return pk, nil
}

// Open readies the whitelist DB at path (":memory:" semantics for path ""),
// seeding from a legacy members.json or config's seedNpubs on first run and
// re-deriving the owner from ownerNpub. A malformed npub is fatal.
func Open(path, ownerNpub string, seedNpubs []string) (*Store, error) {
	dsn := path
	preExisted := false
	if path == "" {
		dsn = ":memory:"
	} else {
		if _, err := os.Stat(path); err == nil {
			preExisted = true
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{"PRAGMA journal_mode=WAL", "PRAGMA busy_timeout=5000", "PRAGMA synchronous=NORMAL"} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("members: %s: %w", pragma, err)
		}
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("members: schema: %w", err)
	}
	// Additive migration: `name` was added after the initial schema, so an
	// existing DB needs the column. A fresh CREATE already lacks it too (kept out
	// of the base schema so this one path covers both). Ignore "already exists".
	if _, err := db.Exec(`ALTER TABLE members ADD COLUMN name TEXT NOT NULL DEFAULT ''`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column") {
		db.Close()
		return nil, fmt.Errorf("members: add name column: %w", err)
	}
	s := &Store{db: db, byPK: map[string]*Member{}}
	if err := s.loadAll(); err != nil {
		db.Close()
		return nil, err
	}

	// First run (no DB yet): import a legacy members.json if present (preserves a
	// whitelist built in the UI before the SQLite switch), else seed from config.
	if !preExisted {
		imported, err := s.importLegacy(legacyJSONPath(path))
		if err != nil {
			db.Close()
			return nil, err
		}
		if !imported {
			for _, np := range seedNpubs {
				pk, err := decodeNpub(np)
				if err != nil {
					db.Close()
					return nil, err
				}
				if s.byPK[pk] == nil {
					if err := s.putLocked(&Member{Pubkey: pk, Npub: np, Added: time.Now().Unix()}); err != nil {
						db.Close()
						return nil, err
					}
				}
			}
		}
	}

	// The owner is config-driven and re-derived every startup: ensure it's present
	// and the sole Owner.
	if ownerNpub != "" {
		pk, err := decodeNpub(ownerNpub)
		if err != nil {
			db.Close()
			return nil, err
		}
		s.ownerPK = pk
		if s.byPK[pk] == nil {
			if err := s.putLocked(&Member{Pubkey: pk, Npub: ownerNpub, Added: time.Now().Unix()}); err != nil {
				db.Close()
				return nil, err
			}
		}
		s.byPK[pk].Owner = true
	}
	return s, nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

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

// Add whitelists an npub with an optional display name. Returns an error for a
// malformed npub or an existing member.
func (s *Store) Add(npub, name string) (Member, error) {
	pk, err := decodeNpub(npub)
	if err != nil {
		return Member{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byPK[pk] != nil {
		return Member{}, fmt.Errorf("already a member")
	}
	m := &Member{Pubkey: pk, Npub: npub, Name: strings.TrimSpace(name), Added: time.Now().Unix()}
	if err := s.putLocked(m); err != nil {
		return Member{}, err
	}
	return *m, nil
}

// SetName sets a member's display label ("" clears it). Unknown pubkey is a no-op.
func (s *Store) SetName(pk, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.byPK[pk]
	if m == nil {
		return nil
	}
	name = strings.TrimSpace(name)
	if _, err := s.db.Exec(`UPDATE members SET name=? WHERE pubkey=?`, name, pk); err != nil {
		return err
	}
	m.Name = name
	return nil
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
	if _, err := s.db.Exec(`DELETE FROM members WHERE pubkey=?`, pk); err != nil {
		return err
	}
	delete(s.byPK, pk)
	return nil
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
	if _, err := s.db.Exec(`UPDATE members SET quota=? WHERE pubkey=?`, quota, pk); err != nil {
		return err
	}
	m.Quota = quota
	return nil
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

// loadAll reads the DB into the in-memory map (Owner stays false, re-derived).
func (s *Store) loadAll() error {
	rows, err := s.db.Query(`SELECT pubkey,npub,quota,added,name FROM members`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		m := &Member{}
		if err := rows.Scan(&m.Pubkey, &m.Npub, &m.Quota, &m.Added, &m.Name); err != nil {
			return err
		}
		s.byPK[m.Pubkey] = m
	}
	return rows.Err()
}

// putLocked inserts m into the DB and the map. The caller holds the lock (or is
// Open, before the store is shared).
func (s *Store) putLocked(m *Member) error {
	if _, err := s.db.Exec(`INSERT OR REPLACE INTO members(pubkey,npub,quota,added,name) VALUES(?,?,?,?,?)`,
		m.Pubkey, m.Npub, m.Quota, m.Added, m.Name); err != nil {
		return err
	}
	s.byPK[m.Pubkey] = m
	return nil
}

// legacyJSONPath is the pre-SQLite members.json alongside the DB (for migration).
func legacyJSONPath(dbPath string) string {
	if dbPath == "" {
		return ""
	}
	return strings.TrimSuffix(dbPath, ".db") + ".json"
}

// importLegacy loads a legacy members.json (if present) into the store, so a
// whitelist built before the SQLite switch survives. Non-destructive: the JSON
// file is left in place. Owner flags in it are ignored (re-derived from config).
func (s *Store) importLegacy(path string) (bool, error) {
	if path == "" {
		return false, nil
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var list []Member
	if err := json.Unmarshal(data, &list); err != nil {
		return false, fmt.Errorf("members: legacy members.json: %w", err)
	}
	for i := range list {
		m := list[i]
		m.Owner = false
		if s.byPK[m.Pubkey] == nil {
			if err := s.putLocked(&m); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

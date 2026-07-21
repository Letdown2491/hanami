// Package eventvault is hanami's durable, local system-of-record for the Nostr
// events that define a user's encrypted drive: the drive key (kind 30078,
// d="hanami/drive-key") and every drive node (kind 30630). Those events normally
// live only on the user's relays, which are not durable storage, so if the relays
// prune or lose them the drive index and per-file keys are gone and private files
// become unrecoverable. hanami already keeps blobs durable (multiple servers, peer
// backup, repair); the vault gives the index that made those blobs usable the same
// treatment: hanami keeps its own copy, heals reads from it, and re-seeds relays.
//
// One row per (owner, kind, d-tag), newest-wins on created_at, mirroring the
// addressable-replaceable semantics relays use. Events are self-authenticating
// (the owner's signature), so a peer can safely hold other owners' rows keyed by
// pubkey and hand them back on restore. Backed by the same pure-Go modernc SQLite
// driver as the blob index and share store.
package eventvault

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nbd-wtf/go-nostr"

	_ "modernc.org/sqlite" // registers the pure-Go "sqlite" driver
)

const schema = `
CREATE TABLE IF NOT EXISTS events (
  owner      TEXT    NOT NULL,
  kind       INTEGER NOT NULL,
  dtag       TEXT    NOT NULL DEFAULT '',
  id         TEXT    NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL DEFAULT 0,
  raw        TEXT    NOT NULL,
  PRIMARY KEY (owner, kind, dtag)
);
CREATE INDEX IF NOT EXISTS idx_events_owner ON events(owner);
`

// Store is the durable event vault.
type Store struct{ db *sql.DB }

// Open opens (creating if needed) the vault at path (":memory:" for tests).
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{"PRAGMA journal_mode=WAL", "PRAGMA busy_timeout=5000", "PRAGMA synchronous=NORMAL"} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("eventvault: %s: %w", pragma, err)
		}
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("eventvault: schema: %w", err)
	}
	return &Store{db: db}, nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// Put upserts a signed event, newest-wins per (owner, kind, d-tag): an older
// created_at is ignored, so a stale copy (e.g. re-fetched from a lagging relay)
// never overwrites a fresher one, and a tombstone (a newer replacement) wins.
func (s *Store) Put(ev *nostr.Event) error {
	if ev == nil || ev.PubKey == "" || ev.ID == "" {
		return errors.New("eventvault: put needs a signed event")
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("eventvault: marshal: %w", err)
	}
	_, err = s.db.Exec(`
INSERT INTO events (owner, kind, dtag, id, created_at, raw)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (owner, kind, dtag) DO UPDATE SET
  id = excluded.id, created_at = excluded.created_at, raw = excluded.raw
WHERE excluded.created_at >= events.created_at`,
		ev.PubKey, ev.Kind, ev.Tags.GetD(), ev.ID, int64(ev.CreatedAt), string(raw))
	if err != nil {
		return fmt.Errorf("eventvault: put: %w", err)
	}
	return nil
}

// Get returns the stored event for (owner, kind, d-tag), or nil if absent.
func (s *Store) Get(owner string, kind int, dtag string) (*nostr.Event, error) {
	var raw string
	err := s.db.QueryRow(`SELECT raw FROM events WHERE owner = ? AND kind = ? AND dtag = ?`,
		owner, kind, dtag).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("eventvault: get: %w", err)
	}
	return decode(raw)
}

// AllFor returns every stored event for one owner, optionally filtered to the
// given kinds (no kinds = all). Used to push a user's drive to a peer and to serve
// a restore.
func (s *Store) AllFor(owner string, kinds ...int) ([]*nostr.Event, error) {
	rows, err := s.db.Query(`SELECT raw FROM events WHERE owner = ?`, owner)
	if err != nil {
		return nil, fmt.Errorf("eventvault: allfor: %w", err)
	}
	defer rows.Close()
	keep := map[int]bool{}
	for _, k := range kinds {
		keep[k] = true
	}
	var out []*nostr.Event
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("eventvault: scan: %w", err)
		}
		ev, err := decode(raw)
		if err != nil {
			continue // a corrupt row shouldn't sink the whole restore
		}
		if len(keep) == 0 || keep[ev.Kind] {
			out = append(out, ev)
		}
	}
	return out, rows.Err()
}

// Owners returns every distinct owner pubkey with rows in the vault (used to decide
// whose drive events to back up to peers).
func (s *Store) Owners() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT owner FROM events`)
	if err != nil {
		return nil, fmt.Errorf("eventvault: owners: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var o string
		if err := rows.Scan(&o); err != nil {
			return nil, fmt.Errorf("eventvault: scan owner: %w", err)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func decode(raw string) (*nostr.Event, error) {
	var ev nostr.Event
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		return nil, fmt.Errorf("eventvault: decode: %w", err)
	}
	return &ev, nil
}

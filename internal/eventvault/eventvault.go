// Package eventvault is hanami's durable, local system-of-record for the Nostr
// events that define a user's encrypted drive: the drive key (kind 30078,
// d="hanami/drive-key"), the rest of the NIP-78 app-data, and every drive node
// (kind 30630). Those events normally live only on the user's relays, which are not
// durable storage, so if the relays prune or lose them the drive index and per-file
// keys are gone and private files become unrecoverable. hanami already keeps blobs
// durable (multiple servers, peer backup, repair); the vault gives the index that
// made those blobs usable the same treatment: hanami keeps its own copy, heals reads
// from it, and re-seeds relays.
//
// Rows are keyed by (owner, kind, d-tag, source), newest-wins on created_at. The
// source column separates this instance's OWN events (source "") from backups a
// peer pushed here for safekeeping (source = that peer's node key): the local drive
// view only reads its own rows, a peer only gets back what it pushed, and a peer's
// storage can be quota'd. Events are self-authenticating (the owner's signature).
// Backed by the same pure-Go modernc SQLite driver as the blob index and shares.
//
// Trust model / restore integrity. A peer is an operator-configured, trusted backup
// target (its node key is authorized). Newest-wins means a peer can never overwrite a
// present fresher row with a replay, and signature verification means it can never
// forge an owner's event, so in steady state a hostile peer cannot corrupt the vault.
// The one residual is a rollback on a FRESH DISK (empty vault) whose relays have ALSO
// lost the events: a restore then takes whatever peers serve, so a sole compromised
// peer could serve a stale-but-valid older node version (e.g. resurrecting a deleted
// file). It is bounded: the drive key never rotates (there is no old key to roll back
// to), restore pulls from every peer newest-wins (one honest peer defeats it), relays
// reconcile any that come back, and a rolled-back node is visible and re-editable. A
// persistent "highest seen" watermark would not help, since it lives on the same lost
// disk. Accepted under the trusted-peer model.
package eventvault

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/nbd-wtf/go-nostr"

	_ "modernc.org/sqlite" // registers the pure-Go "sqlite" driver
)

// Local is the source value for this instance's own events (as opposed to a backup a
// peer pushed here, whose source is the peer's node key).
const Local = ""

const createTable = `
CREATE TABLE IF NOT EXISTS events (
  owner      TEXT    NOT NULL,
  kind       INTEGER NOT NULL,
  dtag       TEXT    NOT NULL DEFAULT '',
  source     TEXT    NOT NULL DEFAULT '',
  id         TEXT    NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL DEFAULT 0,
  raw        TEXT    NOT NULL,
  PRIMARY KEY (owner, kind, dtag, source)
);`

const createIndexes = `
CREATE INDEX IF NOT EXISTS idx_events_owner_source ON events(owner, source);
CREATE INDEX IF NOT EXISTS idx_events_source ON events(source);`

// Store is the durable event vault.
type Store struct{ db *sql.DB }

// Open opens (creating if needed) the vault at path (":memory:" for tests).
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// synchronous=FULL, not NORMAL: this vault is the durable system-of-record for the
	// drive index + key, so a committed write must survive power loss, not just a process
	// crash (NORMAL can roll a WAL commit back on power loss until the next checkpoint).
	// The vault is tiny and low-write (a render persists only the delta), so the extra
	// fsync per commit is negligible.
	for _, pragma := range []string{"PRAGMA journal_mode=WAL", "PRAGMA busy_timeout=5000", "PRAGMA synchronous=FULL"} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("eventvault: %s: %w", pragma, err)
		}
	}
	// Create the table for a fresh vault (a no-op for an existing one, which may be on
	// an older schema, brought current by migrate next), then build indexes only after
	// the schema is guaranteed to have every indexed column.
	if _, err := db.Exec(createTable); err != nil {
		db.Close()
		return nil, fmt.Errorf("eventvault: schema: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("eventvault: migrate: %w", err)
	}
	if _, err := db.Exec(createIndexes); err != nil {
		db.Close()
		return nil, fmt.Errorf("eventvault: indexes: %w", err)
	}
	return &Store{db: db}, nil
}

// OpenResilient opens the vault at path, and if it cannot be opened (a corrupt file, an
// unrecoverable WAL) it sidelines the unreadable file set (renamed aside, kept for
// forensics, never deleted) and rebuilds a fresh vault at the same path, which relays and
// backup peers then reseed. rebuilt is true when a sideline+rebuild happened, so the
// caller can log/flag it. Without this, a corrupt on-disk vault would make every restart
// fall back to an in-memory vault and silently self-perpetuate the durability loss.
// path must be a real filesystem path (not ":memory:").
func OpenResilient(path string) (s *Store, rebuilt bool, err error) {
	if s, err = Open(path); err == nil {
		return s, false, nil
	}
	sideline(path)
	s, err = Open(path)
	return s, true, err
}

// sideline renames the vault file and its WAL sidecars aside with a timestamped
// ".corrupt" suffix (best-effort), so a fresh Open starts clean and an operator can still
// recover the old file if needed.
func sideline(path string) {
	ts := time.Now().Unix()
	for _, suffix := range []string{"", "-wal", "-shm"} {
		src := path + suffix
		if _, err := os.Stat(src); err == nil {
			_ = os.Rename(src, fmt.Sprintf("%s.corrupt.%d%s", path, ts, suffix))
		}
	}
}

// migrate brings an existing vault up to the current schema. The one migration so far:
// peer replication added the `source` column and moved the primary key to include it. A
// vault written before that has no `source` column, and SQLite cannot ALTER a primary
// key, so the table is rebuilt and its rows are copied in as this instance's own events
// (source ""), which is exactly what they were. Without this, opening a pre-source vault
// fails on the source index and the daemon silently falls back to an in-memory vault,
// dropping durability on upgrade. Idempotent: a vault already on the new schema is left
// untouched.
func migrate(db *sql.DB) error {
	hasSource, err := columnExists(db, "events", "source")
	if err != nil {
		return err
	}
	if hasSource {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	for _, stmt := range []string{
		`ALTER TABLE events RENAME TO events_presource`,
		createTable,
		`INSERT INTO events (owner, kind, dtag, source, id, created_at, raw)
		   SELECT owner, kind, dtag, '', id, created_at, raw FROM events_presource`,
		`DROP TABLE events_presource`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// columnExists reports whether a table has the named column, via PRAGMA table_info.
func columnExists(db *sql.DB, table, column string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// Put upserts a signed event under source, newest-wins per (owner, kind, d-tag,
// source): an older created_at is ignored, so a stale copy never overwrites a fresher
// one, and a tombstone (a strictly-newer replacement; the drive keeps node timestamps
// monotonic) wins. source "" (eventvault.Local) is this instance's own copy; a peer's
// node key marks a backup that peer pushed here.
func (s *Store) Put(ev *nostr.Event, source string) error {
	if ev == nil || ev.PubKey == "" || ev.ID == "" {
		return errors.New("eventvault: put needs a signed event")
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("eventvault: marshal: %w", err)
	}
	_, err = s.db.Exec(`
INSERT INTO events (owner, kind, dtag, source, id, created_at, raw)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (owner, kind, dtag, source) DO UPDATE SET
  id = excluded.id, created_at = excluded.created_at, raw = excluded.raw
WHERE excluded.created_at >= events.created_at`,
		ev.PubKey, ev.Kind, ev.Tags.GetD(), source, ev.ID, int64(ev.CreatedAt), string(raw))
	if err != nil {
		return fmt.Errorf("eventvault: put: %w", err)
	}
	return nil
}

// PutMany upserts a batch of this instance's own events in one transaction, which
// amortizes the WAL commit and the single-connection lock over the whole batch rather
// than paying them per event (the read-path healer only writes the delta, so batches
// are small, but a first-load capture can be large).
func (s *Store) PutMany(evs []*nostr.Event) error {
	if len(evs) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("eventvault: begin: %w", err)
	}
	stmt, err := tx.Prepare(`
INSERT INTO events (owner, kind, dtag, source, id, created_at, raw)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (owner, kind, dtag, source) DO UPDATE SET
  id = excluded.id, created_at = excluded.created_at, raw = excluded.raw
WHERE excluded.created_at >= events.created_at`)
	if err != nil {
		tx.Rollback()
		return fmt.Errorf("eventvault: prepare: %w", err)
	}
	defer stmt.Close()
	for _, ev := range evs {
		if ev == nil || ev.PubKey == "" || ev.ID == "" {
			continue
		}
		raw, err := json.Marshal(ev)
		if err != nil {
			tx.Rollback()
			return fmt.Errorf("eventvault: marshal: %w", err)
		}
		if _, err := stmt.Exec(ev.PubKey, ev.Kind, ev.Tags.GetD(), Local, ev.ID, int64(ev.CreatedAt), string(raw)); err != nil {
			tx.Rollback()
			return fmt.Errorf("eventvault: put: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("eventvault: commit: %w", err)
	}
	return nil
}

// Get returns this instance's own (source Local) event for (owner, kind, d-tag), or
// nil if absent.
func (s *Store) Get(owner string, kind int, dtag string) (*nostr.Event, error) {
	var raw string
	err := s.db.QueryRow(`SELECT raw FROM events WHERE owner = ? AND kind = ? AND dtag = ? AND source = ?`,
		owner, kind, dtag, Local).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("eventvault: get: %w", err)
	}
	return decode(raw)
}

// AllFor returns the events for one owner under source, optionally filtered to the
// given kinds (no kinds = all), with the kind filter pushed into SQL. Used for the
// read-path heal (source Local), a peer's restore/diff (source = its node key), and
// the push (source Local).
func (s *Store) AllFor(owner, source string, kinds ...int) ([]*nostr.Event, error) {
	q := `SELECT raw FROM events WHERE owner = ? AND source = ?`
	args := []any{owner, source}
	if len(kinds) > 0 {
		ph := make([]string, len(kinds))
		for i, k := range kinds {
			ph[i] = "?"
			args = append(args, k)
		}
		q += ` AND kind IN (` + strings.Join(ph, ",") + `)`
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("eventvault: allfor: %w", err)
	}
	defer rows.Close()
	var out []*nostr.Event
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("eventvault: scan: %w", err)
		}
		ev, err := decode(raw)
		if err != nil {
			continue // a corrupt row shouldn't sink the whole read
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// Owners returns every distinct owner with its OWN (source Local) rows, so the peer
// push knows whose drive to back up.
func (s *Store) Owners() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT owner FROM events WHERE source = ?`, Local)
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

// Count returns how many rows a source has stored, so a peer's backups can be quota'd
// (mirrors the blob peer quota).
func (s *Store) Count(source string) (int, error) {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM events WHERE source = ?`, source).Scan(&n); err != nil {
		return 0, fmt.Errorf("eventvault: count: %w", err)
	}
	return n, nil
}

func decode(raw string) (*nostr.Event, error) {
	var ev nostr.Event
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		return nil, fmt.Errorf("eventvault: decode: %w", err)
	}
	return &ev, nil
}

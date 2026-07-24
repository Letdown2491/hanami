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
//
// Backed by SQLite (the same pure-Go modernc driver as the blob index), since
// shares are user-generated and unbounded, looked up by id on the public /s hot
// path, listed per owner, and pruned on expiry — indexed-store work, not the
// small bounded config that lives in the *.json state files.
package shares

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"time"

	_ "modernc.org/sqlite" // registers the pure-Go "sqlite" driver
)

const schema = `
CREATE TABLE IF NOT EXISTS shares (
  id        TEXT PRIMARY KEY,
  owner     TEXT    NOT NULL,
  sha       TEXT    NOT NULL,
  enc_key   TEXT    NOT NULL,
  iv        TEXT    NOT NULL,
  name      TEXT    NOT NULL DEFAULT '',
  mime      TEXT    NOT NULL DEFAULT '',
  servers   TEXT    NOT NULL DEFAULT '[]',
  recipient TEXT    NOT NULL DEFAULT '',
  expiry    INTEGER NOT NULL DEFAULT 0,
  created   INTEGER NOT NULL DEFAULT 0,
  revoked   INTEGER NOT NULL DEFAULT 0,
  files     TEXT    NOT NULL DEFAULT '[]'
);
CREATE INDEX IF NOT EXISTS idx_shares_owner ON shares(owner);
`

// ShareFile is one file in a folder share's captured bundle. Public files carry
// no Key/IV (served as-is); private files carry the decryption key + iv captured
// at creation, so /s/<id>/f/<sha> can decrypt-and-serve without the owner online.
type ShareFile struct {
	SHA     string   `json:"sha"`
	Name    string   `json:"name"`
	Mime    string   `json:"mime"`
	Servers []string `json:"servers,omitempty"`
	Key     string   `json:"key,omitempty"` // base64; empty for a public file
	IV      string   `json:"iv,omitempty"`  // base64
	Public  bool     `json:"public"`
}

// Share is one share link's record. A share with a non-empty Files bundle is a
// folder share (a browsable snapshot); otherwise it's a single private file
// addressed by the top-level SHA/Key/IV.
type Share struct {
	ID      string   // unguessable; the bearer capability
	Owner   string   // pubkey (hex) whose private file this is
	SHA     string   // ciphertext hash (Blossom address); empty for a folder share
	Key     string   // base64 AES-256 key, captured at creation
	IV      string   // base64 GCM nonce
	Name    string   // plaintext filename (or folder name), for the recipient
	Mime    string   // plaintext MIME type
	Servers []string // placement hints for the ciphertext
	// Recipient, when set (hex pubkey), gates the share: only that npub, after
	// signing a challenge, may view it. Empty = a bearer link (anyone with it).
	Recipient string
	Expiry    int64 // unix seconds; 0 = never expires
	Created   int64
	Revoked   bool
	Files     []ShareFile // non-empty => a folder share (snapshot bundle)
}

// IsFolder reports whether this share is a folder bundle rather than one file.
func (s Share) IsFolder() bool { return len(s.Files) > 0 }

// Expired reports whether the share is past its expiry as of now.
func (s Share) Expired(now time.Time) bool {
	return s.Expiry > 0 && now.Unix() >= s.Expiry
}

// Active reports whether the share can currently be accessed (not revoked, not
// expired). Recipient gating is checked separately by the caller.
func (s Share) Active(now time.Time) bool { return !s.Revoked && !s.Expired(now) }

// Store is the SQLite-backed share store.
type Store struct {
	db *sql.DB
}

// Open readies the share store at path (":memory:" for an ephemeral one). WAL +
// a single connection, mirroring the blob index.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// synchronous=FULL, not NORMAL: this store holds each share's AES decryption key, so a
	// share created just before power loss must not roll back (which would leave a dead
	// link). Shares are written rarely (create/revoke), so the extra fsync is negligible.
	for _, pragma := range []string{"PRAGMA journal_mode=WAL", "PRAGMA busy_timeout=5000", "PRAGMA synchronous=FULL"} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("shares: %s: %w", pragma, err)
		}
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("shares: schema: %w", err)
	}
	// Migrate a pre-folder-share table: add the bundle column if missing. A fresh
	// table already has it (from schema), so a "duplicate column" error here is the
	// expected no-op; any real query against `files` would fail loudly later.
	_, _ = db.Exec(`ALTER TABLE shares ADD COLUMN files TEXT NOT NULL DEFAULT '[]'`)
	// This DB holds shared private files' AES keys in cleartext (the deliberate cost of
	// on-demand serving, see the package doc), so it is key-equivalent: restrict it to
	// the owner (defense in depth beyond the 0700 data dir), and do not back the data dir
	// up to untrusted storage.
	if path != ":memory:" {
		_ = os.Chmod(path, 0o600)
	}
	return &Store{db: db}, nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// newID returns an unguessable 128-bit hex id.
func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Create assigns an id, inserts the share, and returns it.
func (s *Store) Create(sh Share) (*Share, error) {
	id, err := newID()
	if err != nil {
		return nil, err
	}
	sh.ID = id
	servers, _ := json.Marshal(sh.Servers)
	files, _ := json.Marshal(sh.Files)
	_, err = s.db.Exec(
		`INSERT INTO shares(id,owner,sha,enc_key,iv,name,mime,servers,recipient,expiry,created,revoked,files)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,0,?)`,
		sh.ID, sh.Owner, sh.SHA, sh.Key, sh.IV, sh.Name, sh.Mime, string(servers), sh.Recipient, sh.Expiry, sh.Created, string(files))
	if err != nil {
		return nil, err
	}
	return &sh, nil
}

const selectCols = `id,owner,sha,enc_key,iv,name,mime,servers,recipient,expiry,created,revoked,files`

func scanShare(sc interface{ Scan(...any) error }) (Share, error) {
	var sh Share
	var servers, files string
	var revoked int
	if err := sc.Scan(&sh.ID, &sh.Owner, &sh.SHA, &sh.Key, &sh.IV, &sh.Name, &sh.Mime, &servers, &sh.Recipient, &sh.Expiry, &sh.Created, &revoked, &files); err != nil {
		return sh, err
	}
	_ = json.Unmarshal([]byte(servers), &sh.Servers)
	_ = json.Unmarshal([]byte(files), &sh.Files)
	sh.Revoked = revoked != 0
	return sh, nil
}

// Get returns the share with id, if present.
func (s *Store) Get(id string) (Share, bool) {
	sh, err := scanShare(s.db.QueryRow(`SELECT `+selectCols+` FROM shares WHERE id=?`, id))
	if err != nil {
		return Share{}, false
	}
	return sh, true
}

// List returns the owner's shares, newest first.
func (s *Store) List(owner string) []Share {
	rows, err := s.db.Query(`SELECT `+selectCols+` FROM shares WHERE owner=? ORDER BY created DESC`, owner)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Share
	for rows.Next() {
		if sh, err := scanShare(rows); err == nil {
			out = append(out, sh)
		}
	}
	return out
}

// Revoke marks the owner's share revoked. Returns false if it isn't theirs or
// doesn't exist (so a member can't revoke another's share).
func (s *Store) Revoke(id, owner string) bool {
	res, err := s.db.Exec(`UPDATE shares SET revoked=1 WHERE id=? AND owner=?`, id, owner)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

// Prune deletes revoked and expired shares (housekeeping). Returns the count.
func (s *Store) Prune(now time.Time) int64 {
	res, err := s.db.Exec(`DELETE FROM shares WHERE revoked=1 OR (expiry>0 AND expiry<=?)`, now.Unix())
	if err != nil {
		return 0
	}
	n, _ := res.RowsAffected()
	return n
}

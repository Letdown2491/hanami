package blobstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/fiatjaf/khatru/blossom"
	"github.com/nbd-wtf/go-nostr"

	_ "modernc.org/sqlite" // registers the pure-Go "sqlite" driver
)

const schema = `
CREATE TABLE IF NOT EXISTS blobs (
  sha      TEXT PRIMARY KEY,
  size     INTEGER NOT NULL DEFAULT 0,
  type     TEXT    NOT NULL DEFAULT '',
  uploaded INTEGER NOT NULL DEFAULT 0,
  url      TEXT    NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS blob_owners (
  sha    TEXT NOT NULL,
  pubkey TEXT NOT NULL,
  PRIMARY KEY (sha, pubkey)
);
CREATE INDEX IF NOT EXISTS idx_blob_owners_pubkey ON blob_owners(pubkey);
`

// openDB opens the SQLite index in WAL mode. A single open connection serializes
// all index access: the per-operation work is microseconds even at tens of
// thousands of blobs, so this trades read parallelism (unneeded here) for zero
// lock contention. WAL still makes committed writes durable.
func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA synchronous=NORMAL",
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("blobstore: %s: %w", pragma, err)
		}
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("blobstore: schema: %w", err)
	}
	return db, nil
}

// migrateFromJSON imports a legacy <dir>/index.json into the (empty) database on
// first open, then renames it to index.json.migrated as a backup (never deleted).
// A no-op once the DB holds any blob, so it runs at most once per upgrade.
func (s *Store) migrateFromJSON() error {
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM blobs`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	jsonPath := filepath.Join(s.dir, "index.json")
	data, err := os.ReadFile(jsonPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var legacy map[string]struct {
		Descriptor blossom.BlobDescriptor `json:"descriptor"`
		Owners     map[string]bool        `json:"owners"`
	}
	if err := json.Unmarshal(data, &legacy); err != nil {
		return fmt.Errorf("blobstore: parsing legacy index.json: %w", err)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for sha, r := range legacy {
		d := r.Descriptor
		if _, err := tx.Exec(`INSERT OR REPLACE INTO blobs(sha,size,type,uploaded,url) VALUES(?,?,?,?,?)`,
			sha, int64(d.Size), d.Type, int64(d.Uploaded), d.URL); err != nil {
			return err
		}
		for pk := range r.Owners {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO blob_owners(sha,pubkey) VALUES(?,?)`, sha, pk); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_ = os.Rename(jsonPath, jsonPath+".migrated")
	log.Printf("blobstore: migrated %d blobs from index.json to index.db", len(legacy))
	return nil
}

// rowScanner is satisfied by both *sql.Row and *sql.Rows.
type rowScanner interface{ Scan(...any) error }

// scanDescriptor reads a (sha,size,type,uploaded,url) row into a BlobDescriptor.
func scanDescriptor(sc rowScanner) (blossom.BlobDescriptor, error) {
	var d blossom.BlobDescriptor
	var size, uploaded int64
	if err := sc.Scan(&d.SHA256, &size, &d.Type, &uploaded, &d.URL); err != nil {
		return d, err
	}
	d.Size = int(size)
	d.Uploaded = nostr.Timestamp(uploaded)
	return d, nil
}

// --- blossom.BlobIndex (metadata / ownership) ---

// Keep records that pubkey owns the described blob.
func (s *Store) Keep(ctx context.Context, blob blossom.BlobDescriptor, pubkey string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// UPSERT, but never downgrade a known content-type to empty (a repair that
	// lacked the type would otherwise blank a good one, turning the file "Other").
	if _, err := tx.Exec(`
		INSERT INTO blobs(sha,size,type,uploaded,url) VALUES(?,?,?,?,?)
		ON CONFLICT(sha) DO UPDATE SET
			size=excluded.size,
			uploaded=excluded.uploaded,
			url=excluded.url,
			type=CASE WHEN excluded.type='' THEN blobs.type ELSE excluded.type END`,
		blob.SHA256, int64(blob.Size), blob.Type, int64(blob.Uploaded), blob.URL); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO blob_owners(sha,pubkey) VALUES(?,?)`, blob.SHA256, pubkey); err != nil {
		return err
	}
	return tx.Commit()
}

// Get returns the descriptor for a sha256, or (nil, nil) if unknown.
func (s *Store) Get(ctx context.Context, sha256 string) (*blossom.BlobDescriptor, error) {
	d, err := scanDescriptor(s.db.QueryRowContext(ctx,
		`SELECT sha,size,type,uploaded,url FROM blobs WHERE sha=?`, sha256))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// List streams the descriptors owned by pubkey. Rows are collected first (freeing
// the connection) then streamed, so a slow consumer never holds the DB.
func (s *Store) List(ctx context.Context, pubkey string) (chan blossom.BlobDescriptor, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT b.sha,b.size,b.type,b.uploaded,b.url
		FROM blobs b JOIN blob_owners o ON o.sha=b.sha
		WHERE o.pubkey=?`, pubkey)
	if err != nil {
		return nil, err
	}
	var out []blossom.BlobDescriptor
	for rows.Next() {
		d, err := scanDescriptor(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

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

// All returns every stored blob, newest first, the dashboard's in-process read of
// the local store (the torii "dashboard reads the store directly" pattern).
func (s *Store) All() []StoredBlob {
	rows, err := s.db.Query(`SELECT sha,size,type,uploaded,url FROM blobs ORDER BY uploaded DESC`)
	if err != nil {
		return nil
	}
	var out []StoredBlob
	at := map[string]int{}
	for rows.Next() {
		var b StoredBlob
		if err := rows.Scan(&b.SHA256, &b.Size, &b.Type, &b.Uploaded, &b.URL); err != nil {
			rows.Close()
			return nil
		}
		at[b.SHA256] = len(out)
		out = append(out, b)
	}
	rows.Close()

	orows, err := s.db.Query(`SELECT sha,pubkey FROM blob_owners`)
	if err != nil {
		return out
	}
	defer orows.Close()
	for orows.Next() {
		var sha, pk string
		if err := orows.Scan(&sha, &pk); err != nil {
			break
		}
		if i, ok := at[sha]; ok {
			out[i].Owners = append(out[i].Owners, pk)
		}
	}
	return out
}

// Stats returns the blob count and total stored bytes.
func (s *Store) Stats() (count int, totalBytes int64) {
	_ = s.db.QueryRow(`SELECT count(*), coalesce(sum(size),0) FROM blobs`).Scan(&count, &totalBytes)
	return count, totalBytes
}

// UsageByOwner returns the total bytes each pubkey owns. Usage is logical: a blob
// shared by several members counts toward each. Backs per-member quotas + the
// admin view. Indexed group-by rather than a full scan.
func (s *Store) UsageByOwner() map[string]int64 {
	out := map[string]int64{}
	rows, err := s.db.Query(`
		SELECT o.pubkey, coalesce(sum(b.size),0)
		FROM blob_owners o JOIN blobs b ON b.sha=o.sha
		GROUP BY o.pubkey`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var pk string
		var sum int64
		if err := rows.Scan(&pk, &sum); err != nil {
			return out
		}
		out[pk] = sum
	}
	return out
}

// OverQuota reports whether storing addBytes for pubkey would push them past quota
// (quota <= 0 means unlimited). A blob pubkey already owns (matched by sha) is a
// re-store of bytes already counted, so it never trips the limit.
func (s *Store) OverQuota(pubkey, sha string, addBytes, quota int64) bool {
	if quota <= 0 {
		return false
	}
	var owned int
	if err := s.db.QueryRow(`SELECT 1 FROM blob_owners WHERE sha=? AND pubkey=?`, sha, pubkey).Scan(&owned); err == nil {
		return false // already an owner
	}
	var used int64
	_ = s.db.QueryRow(`
		SELECT coalesce(sum(b.size),0)
		FROM blob_owners o JOIN blobs b ON b.sha=o.sha
		WHERE o.pubkey=?`, pubkey).Scan(&used)
	return used+addBytes > quota
}

// Delete drops pubkey's ownership; when the last owner is gone the index row is
// removed. (The byte deletion is handled separately via DeleteBlob.)
func (s *Store) Delete(ctx context.Context, sha256 string, pubkey string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM blob_owners WHERE sha=? AND pubkey=?`, sha256, pubkey); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`DELETE FROM blobs WHERE sha=? AND NOT EXISTS(SELECT 1 FROM blob_owners WHERE sha=?)`,
		sha256, sha256); err != nil {
		return err
	}
	return tx.Commit()
}

// Release drops pubkey's ownership of sha and removes the bytes only when no other
// owner remains (refcounted deletion). Absence is not an error. The dashboard's own
// delete paths use this instead of DeleteBlob so one member's delete can't remove a
// blob another member also owns. Byte removal happens after the index update.
func (s *Store) Release(ctx context.Context, sha256, pubkey string) error {
	if !validSHA(sha256) {
		return fmt.Errorf("blobstore: invalid sha %q", sha256)
	}
	orphaned, err := s.releaseOne(sha256, pubkey)
	if err != nil {
		return err
	}
	if orphaned {
		return s.DeleteBlob(ctx, sha256, "")
	}
	return nil
}

// releaseOne removes one (sha,pubkey) ownership and reports whether the blob is now
// ownerless (its row is then removed too). An unknown blob reports orphaned=true so
// Release still clears any stray bytes, matching the old map behaviour.
func (s *Store) releaseOne(sha, pubkey string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM blob_owners WHERE sha=? AND pubkey=?`, sha, pubkey); err != nil {
		return false, err
	}
	var remaining int
	if err := tx.QueryRow(`SELECT count(*) FROM blob_owners WHERE sha=?`, sha).Scan(&remaining); err != nil {
		return false, err
	}
	if remaining == 0 {
		if _, err := tx.Exec(`DELETE FROM blobs WHERE sha=?`, sha); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return remaining == 0, nil
}

// ReleaseAllFor drops pubkey's ownership of every blob it owns, removing the bytes
// of any blob left with no owner (refcounted, so a blob another member also owns is
// kept). Returns how many blobs' bytes were freed. Used to purge a removed member.
func (s *Store) ReleaseAllFor(ctx context.Context, pubkey string) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	// The blobs that will go ownerless: pubkey owns them and no one else does.
	rows, err := tx.Query(`
		SELECT sha FROM blob_owners WHERE pubkey=?
		AND sha NOT IN (SELECT sha FROM blob_owners WHERE pubkey<>?)`, pubkey, pubkey)
	if err != nil {
		return 0, err
	}
	var orphaned []string
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			rows.Close()
			return 0, err
		}
		orphaned = append(orphaned, sha)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	if _, err := tx.Exec(`DELETE FROM blob_owners WHERE pubkey=?`, pubkey); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(
		`DELETE FROM blobs WHERE NOT EXISTS(SELECT 1 FROM blob_owners WHERE blob_owners.sha=blobs.sha)`); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}

	for _, sha := range orphaned {
		_ = s.DeleteBlob(ctx, sha, "")
	}
	return len(orphaned), nil
}

// BackfillTypes fills a content-type for any stored blob that lacks one (or has
// the generic application/octet-stream) by sniffing its first bytes. Returns the
// number updated. A one-time repair for blobs an earlier durability repair stored
// without a MIME; encrypted private ciphertext sniffs as octet-stream, so it's
// left untouched. Files are read without holding a transaction open.
func (s *Store) BackfillTypes() (int, error) {
	rows, err := s.db.Query(`SELECT sha FROM blobs WHERE type='' OR type='application/octet-stream'`)
	if err != nil {
		return 0, err
	}
	var candidates []string
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			rows.Close()
			return 0, err
		}
		candidates = append(candidates, sha)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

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

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n := 0
	for sha, t := range detected {
		res, err := tx.Exec(`UPDATE blobs SET type=? WHERE sha=? AND type<>?`, t, sha, t)
		if err != nil {
			return 0, err
		}
		if aff, _ := res.RowsAffected(); aff > 0 {
			n++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

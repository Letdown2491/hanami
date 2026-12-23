package blobstore

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"strings"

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
-- All()/AllOwnedOutside order by uploaded; without this the whole table is sorted in memory.
CREATE INDEX IF NOT EXISTS idx_blobs_uploaded ON blobs(uploaded);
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

// hasRow reports whether the index still has a row for sha (any owner).
func (s *Store) hasRow(sha string) bool {
	var one int
	return s.db.QueryRow(`SELECT 1 FROM blobs WHERE sha=?`, sha).Scan(&one) == nil
}

// Put stores bytes and records ownership as one race-safe upload: it writes the
// bytes first (unlocked), then under gcMu writes the ownership row and re-checks
// the bytes, re-writing them if a concurrent orphan-delete removed them in the gap.
// This closes the delete/re-upload "index row but no bytes" race. EVERY hanami
// path now funnels here, the Blossom wire /upload included; khatru's own
// Keep-then-StoreBlob order is only reachable on a bare relay (integration tests).
func (s *Store) Put(ctx context.Context, blob blossom.BlobDescriptor, pubkey, ext string, body []byte) error {
	if err := s.StoreBlob(ctx, blob.SHA256, ext, body); err != nil {
		return err
	}
	s.gcMu.Lock()
	defer s.gcMu.Unlock()
	if err := s.keepRow(ctx, blob, pubkey); err != nil {
		return err
	}
	if !s.Has(blob.SHA256) { // a concurrent delete removed the bytes in the gap
		return s.StoreBlob(ctx, blob.SHA256, ext, body)
	}
	return nil
}

// Keep records that pubkey owns the described blob.
func (s *Store) Keep(ctx context.Context, blob blossom.BlobDescriptor, pubkey string) error {
	s.gcMu.Lock() // ordered before the DB conn; pairs with Release's orphan GC
	defer s.gcMu.Unlock()
	return s.keepRow(ctx, blob, pubkey)
}

// Claim adds pubkey as an owner of a blob already stored here, without touching its
// bytes. It reports false, claiming nothing, when the row or the bytes are missing;
// checking under gcMu means a concurrent delete can't leave a claim on nothing.
func (s *Store) Claim(ctx context.Context, sha, pubkey string) (bool, error) {
	s.gcMu.Lock()
	defer s.gcMu.Unlock()
	blob, err := s.Get(ctx, sha)
	if err != nil || blob == nil || !s.Has(sha) {
		return false, err
	}
	return true, s.keepRow(ctx, *blob, pubkey)
}

// keepRow is Keep's body without the lock (callers already hold gcMu).
func (s *Store) keepRow(ctx context.Context, blob blossom.BlobDescriptor, pubkey string) error {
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
	if err := tx.Commit(); err != nil {
		return err
	}
	s.usedDirty(pubkey)
	return nil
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
// the local store (the torii "dashboard reads the store directly" pattern). It
// does NOT populate Owners: the only caller (library assembly) never reads it, so
// the extra full blob_owners scan would be dead work on every hydrate.
func (s *Store) All() []StoredBlob {
	rows, err := s.db.Query(`SELECT sha,size,type,uploaded,url FROM blobs ORDER BY uploaded DESC`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []StoredBlob
	for rows.Next() {
		var b StoredBlob
		if err := rows.Scan(&b.SHA256, &b.Size, &b.Type, &b.Uploaded, &b.URL); err != nil {
			return nil
		}
		out = append(out, b)
	}
	return out
}

// AllOwnedOutside returns every stored blob that has at least one owner NOT in
// the excluded pubkey set, newest first. Peer replication passes the authorized
// peers' node keys so it backs up only blobs a member/owner holds, never blobs
// whose sole owners are backup-peer node keys (re-replicating those would fan
// another peer's data outward under this instance's key, amplifying it and
// misattributing it). An empty exclusion set is identical to All().
func (s *Store) AllOwnedOutside(excluded []string) []StoredBlob {
	if len(excluded) == 0 {
		return s.All()
	}
	ph := make([]string, len(excluded))
	args := make([]any, len(excluded))
	for i, pk := range excluded {
		ph[i] = "?"
		args[i] = pk
	}
	q := `SELECT b.sha,b.size,b.type,b.uploaded,b.url FROM blobs b
		WHERE EXISTS (SELECT 1 FROM blob_owners o WHERE o.sha=b.sha AND o.pubkey NOT IN (` +
		strings.Join(ph, ",") + `)) ORDER BY b.uploaded DESC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []StoredBlob
	for rows.Next() {
		var b StoredBlob
		if err := rows.Scan(&b.SHA256, &b.Size, &b.Type, &b.Uploaded, &b.URL); err != nil {
			return nil
		}
		out = append(out, b)
	}
	return out
}

// PeerBackupUsage returns the total bytes of blobs owned SOLELY by the given peer
// node keys (no member/owner owner) — the disk footprint that exists only because
// of peer backups. It is the byte-sum complement of AllOwnedOutside(peerKeys):
// a blob a member also owns costs nothing extra to a peer, so it is excluded.
func (s *Store) PeerBackupUsage(peerKeys []string) int64 {
	if len(peerKeys) == 0 {
		return 0
	}
	ph := make([]string, len(peerKeys))
	args := make([]any, len(peerKeys))
	for i, pk := range peerKeys {
		ph[i] = "?"
		args[i] = pk
	}
	q := `SELECT coalesce(sum(b.size),0) FROM blobs b
		WHERE NOT EXISTS (SELECT 1 FROM blob_owners o WHERE o.sha=b.sha AND o.pubkey NOT IN (` +
		strings.Join(ph, ",") + `))`
	var total int64
	_ = s.db.QueryRow(q, args...).Scan(&total)
	return total
}

// OverPeerBackupTotal reports whether adding addSize bytes of peer-only backup
// would push the aggregate peer footprint past limit. limit <= 0 = no aggregate
// cap. Enforced across ALL authorized peers, so N peers can't each fill a per-peer
// quota and collectively blow past the operator's intended total.
func (s *Store) OverPeerBackupTotal(peerKeys []string, limit, addSize int64) bool {
	if limit <= 0 {
		return false
	}
	return s.PeerBackupUsage(peerKeys)+addSize > limit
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
	if s.IsOwner(sha, pubkey) {
		return false // already an owner: re-storing adds nothing
	}
	used, err := s.UsedBytes(pubkey)
	if err != nil {
		return true // fail closed: if we can't confirm usage, don't grant more
	}
	return used+addBytes > quota
}

// IsOwner reports whether pubkey already owns sha, so re-storing that blob adds no bytes
// to their quota. Used by the reservation-based quota gate to avoid charging a re-upload.
func (s *Store) IsOwner(sha, pubkey string) bool {
	var one int
	return s.db.QueryRow(`SELECT 1 FROM blob_owners WHERE sha=? AND pubkey=?`, sha, pubkey).Scan(&one) == nil
}

// UsedBytes is the committed total size of the blobs pubkey owns. The caller adds any
// in-flight reserved bytes to close the check-then-write race a bare read leaves open.
//
// Memoized per pubkey (see Store.used). The query is O(blobs owned) and the quota
// gate runs it on every upload, so a member with a large library paid a growing
// scan per upload on the one SQLite connection, delaying unrelated blob reads too.
func (s *Store) UsedBytes(pubkey string) (int64, error) {
	s.usedMu.Lock()
	if e, ok := s.used[pubkey]; ok && e.gen == s.usedGen[pubkey] {
		s.usedMu.Unlock()
		return e.bytes, nil
	}
	gen := s.usedGen[pubkey]
	s.usedMu.Unlock()

	var used int64
	err := s.db.QueryRow(`
		SELECT coalesce(sum(b.size),0)
		FROM blob_owners o JOIN blobs b ON b.sha=o.sha
		WHERE o.pubkey=?`, pubkey).Scan(&used)
	if err != nil {
		return used, err
	}
	// Only cache when no write committed while we were reading. Otherwise this sum
	// is already stale and storing it would pin the stale value indefinitely.
	s.usedMu.Lock()
	if s.usedGen[pubkey] == gen {
		s.used[pubkey] = usedEntry{gen: gen, bytes: used}
	}
	s.usedMu.Unlock()
	return used, nil
}

// usedDirty invalidates pubkey's memoized UsedBytes. Call it AFTER the write
// commits, never before: invalidating first would let a concurrent read repopulate
// the cache from the pre-commit state. See the invariant on Store.
func (s *Store) usedDirty(pubkey string) {
	s.usedMu.Lock()
	s.usedGen[pubkey]++
	delete(s.used, pubkey)
	s.usedMu.Unlock()
}

// Delete drops pubkey's ownership; when the last owner is gone the index row is
// removed. (The byte deletion is handled separately via DeleteBlob.)
func (s *Store) Delete(ctx context.Context, sha256 string, pubkey string) error {
	s.gcMu.Lock() // serialize with Keep/Put so a re-upload can't race the row removal
	defer s.gcMu.Unlock()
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
	if err := tx.Commit(); err != nil {
		return err
	}
	s.usedDirty(pubkey)
	return nil
}

// Release drops pubkey's ownership of sha and removes the bytes only when no other
// owner remains (refcounted deletion). Absence is not an error. The dashboard's own
// delete paths use this instead of DeleteBlob so one member's delete can't remove a
// blob another member also owns. Byte removal happens after the index update.
func (s *Store) Release(ctx context.Context, sha256, pubkey string) error {
	if !validSHA(sha256) {
		return fmt.Errorf("blobstore: invalid sha %q", sha256)
	}
	// Hold gcMu across BOTH the index-delete and the byte-delete so a concurrent
	// Keep (which also takes gcMu) can't re-create the row + write bytes in the
	// gap, which would leave the freshly-deleted bytes gone under a live row.
	s.gcMu.Lock()
	defer s.gcMu.Unlock()
	orphaned, err := s.releaseOne(sha256, pubkey)
	if err != nil {
		return err
	}
	if orphaned {
		return s.removeBytes(sha256)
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
	s.usedDirty(pubkey)
	return remaining == 0, nil
}

// releaseChunk bounds how many orphaned blobs ReleaseAllFor removes per gcMu hold, so
// purging a member holding many blobs doesn't freeze every other member's uploads/
// deletes (all of which take gcMu) for the whole batch. Each chunk still deletes its
// rows and bytes atomically under gcMu, preserving the Release orphan-GC invariant.
const releaseChunk = 256

// ReleaseAllFor drops pubkey's ownership of every blob it owns, removing the bytes of
// any blob left with no owner (refcounted, so a blob another member also owns is kept).
// Returns how many blobs' bytes were freed. Used to purge a removed member. Sole-owned
// blobs are removed in bounded chunks (row + bytes under gcMu, so a concurrent Keep
// can't re-create a row over freshly-deleted bytes); the release-and-reacquire between
// chunks keeps the lock hold short. A blob another member releases mid-purge simply
// becomes sole-owned and is caught by a later chunk's scan.
func (s *Store) ReleaseAllFor(ctx context.Context, pubkey string) (int, error) {
	freed := 0
	for {
		n, done, err := s.releaseOrphanChunk(pubkey)
		if err != nil {
			return freed, err
		}
		freed += n
		if done {
			return freed, nil
		}
	}
}

// releaseOrphanChunk removes up to releaseChunk of pubkey's SOLE-owned blobs (rows +
// bytes) under one gcMu hold. When no sole-owned blobs remain it drops pubkey's
// remaining (shared) ownership rows in one write and reports done=true. Returns the
// count of blobs whose bytes were freed this chunk.
func (s *Store) releaseOrphanChunk(pubkey string) (int, bool, error) {
	s.gcMu.Lock()
	defer s.gcMu.Unlock()

	// A chunk of blobs pubkey owns and no one else does. gcMu is held continuously
	// from this scan through the byte removal, so the set can't change underneath us.
	rows, err := s.db.Query(`
		SELECT o.sha FROM blob_owners o WHERE o.pubkey=?
		AND NOT EXISTS (SELECT 1 FROM blob_owners x WHERE x.sha=o.sha AND x.pubkey<>?)
		LIMIT ?`, pubkey, pubkey, releaseChunk)
	if err != nil {
		return 0, false, err
	}
	var orphaned []string
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			rows.Close()
			return 0, false, err
		}
		orphaned = append(orphaned, sha)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, false, err
	}

	if len(orphaned) == 0 {
		// Nothing sole-owned left; pubkey's remaining rows are all shared blobs (other
		// owners keep the bytes), so drop them in one write and finish.
		_, err := s.db.Exec(`DELETE FROM blob_owners WHERE pubkey=?`, pubkey)
		if err == nil {
			s.usedDirty(pubkey)
		}
		return 0, true, err
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(orphaned)), ",")
	args := make([]any, 0, len(orphaned)+1)
	args = append(args, pubkey)
	for _, sha := range orphaned {
		args = append(args, sha)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM blob_owners WHERE pubkey=? AND sha IN (`+placeholders+`)`, args...); err != nil {
		return 0, false, err
	}
	if _, err := tx.Exec(`DELETE FROM blobs WHERE sha IN (`+placeholders+`)`, args[1:]...); err != nil {
		return 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	s.usedDirty(pubkey)
	for _, sha := range orphaned {
		_ = s.removeBytes(sha)
	}
	// A full chunk may mean more remain; a short chunk means this was the last of the
	// sole-owned blobs, but loop once more so the shared-rows cleanup branch runs.
	return len(orphaned), false, nil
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
		if !validSHA(sha) { // defense in depth: never derive a path from a bad sha
			continue
		}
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

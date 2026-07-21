package dashboard

import (
	"context"
	"net/http"
	"strings"
	"time"

	"hanami/internal/appdata"
	"hanami/internal/blossom"
	"hanami/internal/drive"
	"hanami/internal/privatelist"
	"hanami/internal/session"
)

// migrateStatus is the live state of a Bloom-to-drive migration: publishing each
// legacy Bloom-format entry (folders, public and private files) as an encrypted
// kind:30630 drive node. Non-destructive (the original Bloom events are never
// touched) and verify-first (a file whose blob isn't retrievable is skipped, not
// imported into a dangling reference).
type migrateStatus struct {
	Running     bool
	Checked     int
	Total       int // legacy entries not already on the new format
	Migrated    int
	Unreachable int // ciphertext not fetchable anywhere → skipped
	Failed      int
	LastRun     time.Time
	Done        bool   // completed at least once this session
	Err         string // a fatal reason it couldn't run (e.g. locked list)
	Op          string // "" / "import" for a migration, "reset" for a drive wipe (labels the progress)
}

// Pct is migration progress 0-100.
func (s migrateStatus) Pct() int {
	if s.Total <= 0 || s.Checked >= s.Total {
		return 100
	}
	return s.Checked * 100 / s.Total
}

// StartMigrate launches the background migration (single flight). Returns false
// if the drive is disabled, one is already running, or the session can't sign.
func (d *Dashboard) StartMigrate(sess *session.Session) bool {
	if sess == nil || sess.Signer == nil || !d.cfg.DriveEnabled {
		return false
	}
	d.migrateMu.Lock()
	if d.migrateBy[sess.Pubkey].Running {
		d.migrateMu.Unlock()
		return false
	}
	d.migrateBy[sess.Pubkey] = migrateStatus{Running: true, LastRun: d.migrateBy[sess.Pubkey].LastRun}
	d.migrateMu.Unlock()
	go d.runMigrate(context.Background(), sess)
	return true
}

// bumpMigrate updates live progress (done of total) while a migration runs, so the
// modal's progress bar advances as each node is published. Preserves Running.
func (d *Dashboard) bumpMigrate(pubkey string, done, total int) {
	d.migrateMu.Lock()
	st := d.migrateBy[pubkey]
	st.Migrated, st.Checked, st.Total = done, done, total
	d.migrateBy[pubkey] = st
	d.migrateMu.Unlock()
}

// migrateSnapshot returns pubkey's migration state (zero value if they never ran
// one), so a member never sees another member's migration progress.
func (d *Dashboard) migrateSnapshot(pubkey string) migrateStatus {
	d.migrateMu.Lock()
	defer d.migrateMu.Unlock()
	return d.migrateBy[pubkey]
}

// importBusy reports whether a legacy->drive migration is running for the session.
// The migration publishes drive nodes from a snapshot of the legacy library taken at
// its start, so a concurrent user mutation is unsafe: a create/rename/move would be
// lost (overwritten from the snapshot) and, worse, a delete whose blob the handler
// already removed would be resurrected as a node pointing at a gone blob. Mutations
// are refused for the (brief, one-time) duration instead.
func (d *Dashboard) importBusy(sess *session.Session) bool {
	return sess != nil && d.migrateSnapshot(sess.Pubkey).Running
}

// refuseWhenImporting writes a 409 and returns true when a migration is running, so a
// mutation handler can bail before any side effect (blob write/delete, list rewrite).
// The migration's own writes go straight through putNode/createNode, not these
// handlers, so it is never blocked by this.
func (d *Dashboard) refuseWhenImporting(w http.ResponseWriter, sess *session.Session) bool {
	if d.importBusy(sess) {
		http.Error(w, "an import is finishing up; try again in a moment", http.StatusConflict)
		return true
	}
	return false
}

func (d *Dashboard) runMigrate(ctx context.Context, sess *session.Session) {
	pk := sess.Pubkey
	defer func() {
		d.migrateMu.Lock()
		st := d.migrateBy[pk]
		st.Running, st.LastRun, st.Done = false, time.Now(), true
		d.migrateBy[pk] = st
		d.migrateMu.Unlock()
		d.invalidateCacheFor(pk) // new-format events now exist; re-fetch the view
	}()

	// Import the legacy library into the encrypted drive (Model 2). migrateToDrive
	// is idempotent + resumable and does not delete legacy, so re-running is safe.
	n, err := d.migrateToDrive(ctx, sess)
	d.migrateMu.Lock()
	st := d.migrateBy[pk]
	st.Migrated, st.Total, st.Checked = n, n, n
	if err != nil {
		st.Err = err.Error()
	}
	d.migrateBy[pk] = st
	d.migrateMu.Unlock()
}

// StartReset launches a background drive wipe (single flight): it tombstones every
// drive node so a re-migration starts from a clean slate, keeping the drive key (so no
// re-unlock) and never touching the legacy Bloom events or the blobs. Returns false if
// the drive is off, something is already running, or the session can't sign.
func (d *Dashboard) StartReset(sess *session.Session) bool {
	if sess == nil || sess.Signer == nil || !d.cfg.DriveEnabled {
		return false
	}
	d.migrateMu.Lock()
	if d.migrateBy[sess.Pubkey].Running {
		d.migrateMu.Unlock()
		return false
	}
	d.migrateBy[sess.Pubkey] = migrateStatus{Running: true, Op: "reset", LastRun: d.migrateBy[sess.Pubkey].LastRun}
	d.migrateMu.Unlock()
	go d.runReset(context.Background(), sess)
	return true
}

// bumpReset updates the wipe's live progress (nodes tombstoned of total).
func (d *Dashboard) bumpReset(pubkey string, done, total int) {
	d.migrateMu.Lock()
	st := d.migrateBy[pubkey]
	st.Op, st.Running, st.Migrated, st.Checked, st.Total = "reset", true, done, done, total
	d.migrateBy[pubkey] = st
	d.migrateMu.Unlock()
}

func (d *Dashboard) runReset(ctx context.Context, sess *session.Session) {
	pk := sess.Pubkey
	defer func() {
		d.migrateMu.Lock()
		st := d.migrateBy[pk]
		st.Running, st.LastRun, st.Done = false, time.Now(), true
		d.migrateBy[pk] = st
		d.migrateMu.Unlock()
		d.invalidateCacheFor(pk) // the drive is now empty; re-fetch the view
	}()
	tree, ok := d.loadDriveTree(ctx, sess)
	if !ok {
		return
	}
	var ids []string
	for id := range tree.Nodes() {
		ids = append(ids, id)
	}
	d.bumpReset(pk, 0, len(ids))
	done := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		// Tombstone (a Deleted node replaces it, newest-wins) rather than NIP-09, so the
		// wipe is reliable even where NIP-09 isn't honored and doesn't spawn a delete
		// goroutine per node.
		if err := d.putNode(ctx, sess, id, drive.Node{Deleted: true}); err != nil {
			d.migrateMu.Lock()
			st := d.migrateBy[pk]
			st.Err = err.Error()
			d.migrateBy[pk] = st
			d.migrateMu.Unlock()
		}
		done++
		d.bumpReset(pk, done, len(ids))
	}
	// Clear the migration-complete marker so the empty drive reads as fresh.
	if enc, _ := d.appdataCrypto(ctx, sess); enc != nil {
		if ev, err := appdata.Event(appdata.NSMigrated, enc, migratedDoc{}); err == nil {
			_ = d.publish(ctx, sess, ev)
			d.migratedCache.setLocal(pk, migratedDoc{})
		}
	}
}

// DriveReset wipes the drive (background) and re-renders the modal, which polls the
// progress. Used to recover from a bad migration and to iterate while testing.
func (d *Dashboard) DriveReset(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "reset the drive")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	d.StartReset(sess)
	d.renderMigrate(w, r, sess)
}

func (d *Dashboard) recordMigrate(pubkey, kind string) {
	d.migrateMu.Lock()
	defer d.migrateMu.Unlock()
	st := d.migrateBy[pubkey]
	st.Checked++
	switch kind {
	case "migrated":
		st.Migrated++
	case "unreachable":
		st.Unreachable++
	case "failed":
		st.Failed++
	}
	d.migrateBy[pubkey] = st
}

// legacyToMigrate returns the private files that don't yet have a kind:30064
// event. It reuses the already-decrypted merged list from cachedView (the same
// one the library renders, so no fresh/flaky bunker decrypt) and subtracts the
// shas that already have a new-format event, leaving exactly the legacy-only
// files to republish. errMsg is set when the list can't be read (locked).
func (d *Dashboard) legacyToMigrate(ctx context.Context, sess *session.Session) ([]privatelist.PrivateEntry, string) {
	_, priv, _ := d.cachedView(ctx, sess)
	if priv.Locked {
		return nil, "Unlock your private list first, then migrate."
	}
	migrated := map[string]bool{}
	for _, fe := range privatelist.FetchFileEvents(ctx, d.pool, sess.Relays, sess.Pubkey) {
		for _, t := range fe.Tags {
			if len(t) >= 2 && t[0] == "d" {
				migrated[strings.ToLower(t[1])] = true
			}
		}
	}
	var out []privatelist.PrivateEntry
	for _, e := range priv.Entries {
		if !migrated[e.SHA256] {
			out = append(out, e)
		}
	}
	return out, ""
}

// ciphertextReachable reports whether a blob can be fetched, from the built-in
// store or any reachable server (the entry's + the session's). Used to skip
// legacy files whose encrypted bytes are gone before minting a dead reference.
func (d *Dashboard) ciphertextReachable(ctx context.Context, sess *session.Session, sha string, servers []string) bool {
	if d.store.Has(sha) {
		return true
	}
	for _, srv := range dedupeServers(servers, sess.Servers) {
		if present, _, err := blossom.HasBlob(ctx, srv, sha); err == nil && present {
			return true
		}
	}
	return false
}

type migrateData struct {
	Status        migrateStatus
	Pending       int    // legacy entries still migratable (computed when not running)
	CanRun        bool   // has a signer
	Locked        bool   // the legacy private list is passphrase-locked: show an unlock field so private files aren't left behind
	UnlockFail    bool   // the last passphrase attempt didn't match
	Marked        bool   // the hanami/migrated marker is set (migration recorded complete)
	MarkedWhen    string // the marker's date, formatted for display
	CanMark       bool   // offer the "Mark as migrated" button: verified complete, not yet marked, sync on
	HasDriveNodes bool   // the drive already holds nodes (offer "Reset drive" to wipe + re-migrate clean)
}

// MigratePrivate renders the migration panel (polls itself while running).
func (d *Dashboard) MigratePrivate(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	d.renderMigrate(w, r, sess)
}

// MigratePrivateRun starts the background migration and re-renders the panel.
func (d *Dashboard) MigratePrivateRun(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "migrate private files")
	if !ok {
		return
	}
	d.StartMigrate(sess)
	d.renderMigrate(w, r, sess)
}

// MigrateUnlock unlocks the passphrase-locked legacy private list from within the
// migration modal, then re-renders it. The drive view no longer shows the library's
// unlock bar (there is no private-list view once migrated), so this is the only place
// left to enter the passphrase, without it, a re-run would leave private files behind.
func (d *Dashboard) MigrateUnlock(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	fail := false
	if passphrase := r.PostFormValue("passphrase"); passphrase != "" && d.pool != nil && len(sess.Relays) > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		content := privatelist.FetchRaw(ctx, d.pool, sess.Relays, sess.Pubkey)
		if key, err := privatelist.Unlock(content, passphrase); err == nil {
			d.sessions.SetPassKey(sess.Token, key)
			sess.PassKey = key // sess is a per-request copy; reflect it so this re-render unlocks now
		} else {
			fail = true
		}
	}
	d.renderMigrateWith(w, r, sess, fail)
}

// migrationComplete reports whether the legacy->drive migration may be marked done:
// nothing left to import (pending == 0) AND the read wasn't blocked. drivePending
// returns pending == 0 both for "nothing to import" and for "a private list is locked"
// (blocked != ""), so a locked list must not count as complete.
func migrationComplete(pending int, blocked string) bool {
	return pending == 0 && blocked == ""
}

// MigrateMark records the migration as complete (the hanami/migrated marker), so this
// and every other instance you sign into knows not to offer a wholesale re-import. An
// explicit user action, offered only once the drive verifies nothing is left to import.
func (d *Dashboard) MigrateMark(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "mark migration complete")
	if !ok {
		return
	}
	ctx := r.Context()
	// Only mark when genuinely complete AND readable: drivePending returns pending==0
	// both for "nothing to import" and for "private list locked" (blocked != ""), so a
	// locked list must NOT mark the migration done. Marker is app-data (sync on only).
	if d.appdataSyncOn(r) {
		if pending, blocked := d.drivePending(ctx, sess); migrationComplete(pending, blocked) {
			count := 0
			if tree, ok := d.loadDriveTree(ctx, sess); ok {
				count = len(tree.Nodes())
			}
			d.migratedCache.writeSynced(w, r, func(migratedDoc) migratedDoc {
				return migratedDoc{CompletedAt: time.Now().Unix(), ItemCount: count}
			})
		}
	}
	d.renderMigrate(w, r, sess)
}

func (d *Dashboard) renderMigrate(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	d.renderMigrateWith(w, r, sess, false)
}

func (d *Dashboard) renderMigrateWith(w http.ResponseWriter, r *http.Request, sess *session.Session, unlockFail bool) {
	st := d.migrateSnapshot(sess.Pubkey)
	pending, locked := 0, false
	if !st.Running {
		var blocked string
		pending, blocked = d.drivePending(r.Context(), sess)
		if blocked != "" && st.Err == "" && !st.Done {
			locked = true // the only blocked reason is a passphrase-locked private list
		}
	}
	marked, markedWhen := false, ""
	if doc, ok := d.migratedMarker(r); ok {
		marked = true
		markedWhen = time.Unix(doc.CompletedAt, 0).Format("Jan 2, 2006")
	}
	// Offer "Mark as migrated" only once the drive verifies nothing is left, it isn't
	// already marked, and sync is on (the marker is app-data).
	canMark := !st.Running && !locked && !marked && pending == 0 && sess.CanUpload() && d.appdataSyncOn(r)
	hasNodes := false
	if !st.Running {
		if tree, ok := d.loadDriveTree(r.Context(), sess); ok && len(tree.Nodes()) > 0 {
			hasNodes = true
		}
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.migrateModal.Execute(w, migrateData{Status: st, Pending: pending, CanRun: sess.CanUpload(), Locked: locked, UnlockFail: unlockFail, Marked: marked, MarkedWhen: markedWhen, CanMark: canMark, HasDriveNodes: hasNodes})
}

package dashboard

import (
	"context"
	"net/http"
	"strings"
	"time"

	"hanami/internal/blossom"
	"hanami/internal/privatelist"
	"hanami/internal/session"
)

// migrateStatus is the live state of a private-library migration: republishing
// each legacy kind:30000 entry as a per-file kind:30064 event. Non-destructive
// (the legacy list is never touched) and verify-first (a file whose ciphertext
// isn't retrievable is skipped, not migrated into a dangling reference).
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
}

// Pct is migration progress 0–100.
func (s migrateStatus) Pct() int {
	if s.Total <= 0 || s.Checked >= s.Total {
		return 100
	}
	return s.Checked * 100 / s.Total
}

// StartMigrate launches the background migration (single flight). Returns false
// if one is already running or the session can't sign.
func (d *Dashboard) StartMigrate(sess *session.Session) bool {
	if sess == nil || sess.Signer == nil {
		return false
	}
	d.migrateMu.Lock()
	if d.migrateSt.Running {
		d.migrateMu.Unlock()
		return false
	}
	d.migrateSt = migrateStatus{Running: true, LastRun: d.migrateSt.LastRun}
	d.migrateMu.Unlock()
	go d.runMigrate(context.Background(), sess)
	return true
}

func (d *Dashboard) migrateSnapshot() migrateStatus {
	d.migrateMu.Lock()
	defer d.migrateMu.Unlock()
	return d.migrateSt
}

func (d *Dashboard) runMigrate(ctx context.Context, sess *session.Session) {
	defer func() {
		d.migrateMu.Lock()
		d.migrateSt.Running = false
		d.migrateSt.LastRun = time.Now()
		d.migrateSt.Done = true
		d.migrateMu.Unlock()
		d.invalidateCache() // new-format events now exist; re-fetch the view
	}()

	work, errMsg := d.legacyToMigrate(ctx, sess)
	if errMsg != "" {
		d.migrateMu.Lock()
		d.migrateSt.Err = errMsg
		d.migrateMu.Unlock()
		return
	}
	d.migrateMu.Lock()
	d.migrateSt.Total = len(work)
	d.migrateMu.Unlock()

	for _, e := range work {
		if ctx.Err() != nil {
			return
		}
		if !d.ciphertextReachable(ctx, sess, e.SHA256, e.Servers) {
			d.recordMigrate("unreachable")
			continue
		}
		if err := d.publishFileEvent(ctx, sess, e); err == nil {
			d.recordMigrate("migrated")
		} else {
			d.recordMigrate("failed")
		}
	}
}

func (d *Dashboard) recordMigrate(kind string) {
	d.migrateMu.Lock()
	defer d.migrateMu.Unlock()
	d.migrateSt.Checked++
	switch kind {
	case "migrated":
		d.migrateSt.Migrated++
	case "unreachable":
		d.migrateSt.Unreachable++
	case "failed":
		d.migrateSt.Failed++
	}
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
	Status  migrateStatus
	Pending int  // legacy entries still migratable (computed when not running)
	CanRun  bool // has a signer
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

func (d *Dashboard) renderMigrate(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	st := d.migrateSnapshot()
	pending := 0
	if !st.Running {
		work, msg := d.legacyToMigrate(r.Context(), sess)
		pending = len(work)
		if msg != "" && st.Err == "" && !st.Done {
			st.Err = msg // surface "unlock first" instead of silently showing nothing
		}
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.migrateModal.Execute(w, migrateData{Status: st, Pending: pending, CanRun: sess.CanUpload()})
}

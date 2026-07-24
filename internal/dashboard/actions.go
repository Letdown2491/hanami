package dashboard

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"hanami/internal/blossom"
	"hanami/internal/drive"
	"hanami/internal/folders"
	"hanami/internal/imgstrip"
)

const maxUpload = 200_000_000 // 200 MB (decimal, matches the UI)

// localTarget is the checkbox value standing for the built-in "This server" store.
const localTarget = "__local__"

// uploadPrefCookie remembers the user's last upload-target selection so it
// pre-checks the same way next time (a lightweight "default" without server state).
const uploadPrefCookie = "hanami_upload_targets"

// setUploadPref stores the chosen target set in a cookie (values url-escaped,
// space-separated).
func setUploadPref(w http.ResponseWriter, targets []string) {
	parts := make([]string, 0, len(targets))
	for _, t := range targets {
		parts = append(parts, url.QueryEscape(t))
	}
	http.SetCookie(w, &http.Cookie{
		Name: uploadPrefCookie, Value: strings.Join(parts, " "), Path: "/",
		MaxAge: 365 * 24 * 60 * 60, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

// uploadPref reads the remembered target set. present=false means no cookie yet
// (so callers default to "everything checked").
func uploadPref(r *http.Request) (set map[string]bool, present bool) {
	c, err := r.Cookie(uploadPrefCookie)
	if err != nil {
		return nil, false
	}
	set = map[string]bool{}
	for _, v := range strings.Fields(c.Value) {
		if u, err := url.QueryUnescape(v); err == nil {
			set[u] = true
		}
	}
	return set, true
}

// Upload stores a file to the built-in server (when the signed-in user is a
// member) and replicates it to the user's declared Blossom servers via their
// signer. Plain multipart form target, works without JS.
func (d *Dashboard) Upload(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	// Cap concurrent ingestions (this covers the private path too, which runs
	// inside this handler): each buffers the whole blob in memory.
	if !d.ingest.acquire(r.Context()) {
		return
	}
	// Release exactly once. The private streaming path releases early (right after the
	// local spool, the only memory-bounded part) so it never holds a scarce ingest slot
	// across the network-bound remote-upload phase, which could otherwise let a few slow
	// uploads starve ingestion instance-wide (Phase-1 audit F-B1/#6). This defer covers
	// every other path (public/buffered, image, and all error exits).
	var ingestOnce sync.Once
	releaseIngest := func() { ingestOnce.Do(d.ingest.release) }
	defer releaseIngest()
	// Bound the whole request body so a large multipart upload can't spill
	// unboundedly to temp files / memory. maxUpload is the per-file ceiling; the
	// slack covers the multipart envelope + other form fields.
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+(8<<20))
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		// Constant body: helm swaps a >=400 response into the [h-error] toast as
		// innerHTML, so error bodies must never carry attacker-influenceable text.
		http.Error(w, "That upload couldn't be read.", http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		opError(w, "Choose a file to upload.")
		return
	}
	defer file.Close()
	ctype := header.Header.Get("Content-Type")
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	// Optional name override (blank keeps the file's own name). The stored blob's
	// extension still comes from the real filename, so only the label changes.
	filename := header.Filename
	if n := strings.TrimSpace(r.PostFormValue("name")); n != "" {
		filename = n
	}
	ctx := r.Context()

	// Optional destination folder to file the blob into after storing.
	var destFolder *folders.Folder
	if fid := r.PostFormValue("folder"); fid != "" {
		folderList, _, _ := d.cachedView(ctx, sess)
		destFolder = folderByID(folderList, fid)
	}

	// Which destinations the user chose. The upload form sends a checkbox per
	// target plus a "tsel" marker; an absent marker (API/legacy) keeps the old
	// behaviour, replicate everywhere.
	chosen := r.PostForm["target"]
	explicit := r.PostFormValue("tsel") == "1"
	if explicit && len(chosen) == 0 {
		http.Error(w, "Pick at least one place to upload to.", http.StatusBadRequest)
		return
	}
	sel := map[string]bool{}
	for _, t := range chosen {
		sel[t] = true
	}
	wants := func(v string) bool { return !explicit || sel[v] }

	private := r.PostFormValue("private") == "1"
	if private && sess.Signer == nil {
		http.Error(w, "sign in with a bunker to store private files", http.StatusForbidden)
		return
	}

	// A private, non-image upload needs no plaintext processing (resize/strip are
	// image-only), so stream it straight into the segmented encryptor without ever
	// buffering the whole file: large videos/archives upload without OOM.
	if private && !strings.HasPrefix(strings.ToLower(ctype), "image/") {
		if header.Size == 0 {
			opError(w, "That file is empty or couldn't be read.")
			return
		}
		d.uploadPrivate(w, r, sess, io.LimitReader(file, maxUpload), filename, ctype, "", wants, destFolder, releaseIngest)
		return
	}

	// Buffered path: read the whole file and apply the user's resize + EXIF-strip
	// prefs. Used by public uploads and by private images (which are small). For a
	// private image the metadata is encrypted anyway, so strip is a courtesy; resize
	// still bounds stored size.
	body, err := io.ReadAll(io.LimitReader(file, maxUpload))
	if err != nil || len(body) == 0 {
		opError(w, "That file is empty or couldn't be read.")
		return
	}
	prefs := d.effectivePrefs(r)
	resized := false
	if small, ok := resizeForUpload(body, prefs.ResizeMax); ok {
		body, resized = small, true
	}
	stripped := false
	if prefs.StripMeta && imgstrip.IsJPEG(body) {
		if clean := imgstrip.StripJPEG(body); len(clean) > 0 && len(clean) < len(body) {
			body = clean
			stripped = true
		}
	}

	if private {
		d.uploadPrivate(w, r, sess, bytes.NewReader(body), filename, ctype, imageDim(body), wants, destFolder, releaseIngest)
		return
	}

	sha := blossom.SHA256Hex(body)

	var rows []transferRow
	var stored []string // servers that now hold the blob (for the drive node's servers field)

	// Store on the built-in server, in-process, when the user is a member (this
	// respects the same allowlist the wire path enforces).
	if d.cfg.IsMember(sess.Pubkey) && wants(localTarget) {
		// Over quota, this instance is skipped; the user's own remote servers below
		// still get the blob (this instance's quota doesn't govern them).
		err := d.keepLocal(ctx, sess.Pubkey, sha, ext(header.Filename), ctype, body)
		if err == nil {
			stored = append(stored, d.cfg.ServiceURL)
		}
		rows = append(rows, transferRow{Label: "This server", OK: err == nil, Note: okNote(err, "stored")})
	}
	// Replicate to the chosen declared servers via the user's signer.
	if sess.Signer != nil {
		names := d.serverNamesOf(r)
		for _, srv := range sess.Servers {
			if !wants(srv) {
				continue
			}
			_, err := blossom.Upload(ctx, srv, body, ctype, sess.Signer)
			// A 200 doesn't prove the blob landed (some servers accept without
			// storing). HEAD-verify before advertising the location, and record the
			// truth into the placement overlay, matching the copy/mirror path.
			if err == nil {
				if present, _, herr := blossom.HasBlob(ctx, srv, sha); herr == nil {
					d.verified.record(sess.Pubkey, sha, srv, present)
					if !present {
						err = errNotStored
					}
				}
			}
			if err == nil {
				stored = append(stored, srv)
			}
			rows = append(rows, transferRow{Label: serverLabel(names, srv), OK: err == nil, Note: okNote(err, "uploaded")})
		}
	} else if len(sess.Servers) > 0 && wants(sess.Servers[0]) {
		rows = append(rows, transferRow{Label: "your servers", OK: false, Note: "read-only, sign in with a bunker to replicate"})
	}

	if sess.Signer != nil && len(stored) > 0 {
		size := int64(len(body))
		// Record the public file as a drive node (named + filed in one event).
		parent := drive.Root
		if destFolder != nil {
			parent = destFolder.Identifier // the folder's drive node id
		}
		node := drive.Node{
			Type: drive.TypeFile, Name: filename, Parent: parent, Public: true,
			BlobHash: sha, Size: size, MIME: ctype, Servers: stored, Dim: imageDim(body),
		}
		if _, err := d.createNode(ctx, sess, node); err != nil {
			rows = append(rows, transferRow{Label: "Drive", OK: false, Note: err.Error()})
		}
	}

	// Remember this choice as the default for next time.
	if explicit {
		setUploadPref(w, chosen)
	}

	// Uploading changed the local store; drop any cached view so the new blob shows.
	d.mu.Lock()
	d.cache = map[string]hydrateEntry{}
	d.mu.Unlock()

	if stripped {
		rows = append([]transferRow{{Label: "EXIF metadata", OK: true, Note: "stripped"}}, rows...)
	}
	if resized {
		rows = append([]transferRow{{Label: "Large image", OK: true, Note: "resized to fit " + strconv.Itoa(prefs.ResizeMax) + " px"}}, rows...)
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.transferModal.Execute(w, transferData{
		Title: "Uploaded “" + filename + "”", Sha: sha, Rows: rows, Picker: false,
		RefreshHref: uploadRefreshHref(r), Uploaded: true,
	})
}

// Delete removes a blob from the built-in store and the user's declared servers.
func (d *Dashboard) Delete(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	sha := strings.ToLower(r.PostFormValue("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	if d.cfg.IsMember(sess.Pubkey) {
		_ = d.store.Release(ctx, sha, sess.Pubkey)
	}
	if sess.Signer != nil {
		for _, srv := range sess.Servers {
			_ = blossom.Delete(ctx, srv, sha, sess.Signer)
		}
		if d.hasDrive(ctx, sess) {
			if id, ok := d.driveFileNodeID(ctx, sess, sha); ok {
				_ = d.deleteNode(ctx, sess, id) // drop the drive node
			}
		}
	}
	d.verified.forget(sess.Pubkey, sha) // drop stale HEAD truth so placement re-derives fresh
	d.invalidateCacheFor(sess.Pubkey)   // counts/listings refresh on the next view

	// helm request: return empty so the item's outer-swap removes it from the
	// grid in place. Plain form (no JS): fall back to a full reload.
	if r.Header.Get("H-Request") == "true" {
		// The row is removed by the main swap (h-target=#i-sha); refresh the
		// sidebar/seal-line counts out of band so they don't read stale.
		d.chromeOOB(w, r, sess)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// invalidateCache drops the cached view so the next render re-fetches.
func (d *Dashboard) invalidateCache() {
	d.mu.Lock()
	d.cache = map[string]hydrateEntry{}
	d.driveNodes = map[string]driveNodesEntry{}
	d.mu.Unlock()
}

// invalidateCacheFor marks one member's cached view STALE rather than deleting it, so the
// next render serves the last-good view instantly and refreshes behind it (stale-while-
// revalidate) instead of blanking to an empty paint while a (possibly slow-bunker)
// re-hydrate runs. The drive-node cache is kept: the pending overlay already reflects a
// just-written node (create/edit/tombstone) and the durable vault backs the tree, so the
// background hydrate rebuilds correctly from them, no forced re-fetch needed. Wholesale
// changes (migration reset/import) use invalidateCacheHard, where a stale-serve would be
// wrong. A mutation only touches the acting member, so this stays per-pubkey.
func (d *Dashboard) invalidateCacheFor(pubkey string) {
	d.mu.Lock()
	if c, ok := d.cache[pubkey]; ok {
		c.at = time.Time{} // zero time → not fresh → cachedView serves stale + kicks a background refresh
		d.cache[pubkey] = c
	}
	d.mu.Unlock()
}

// invalidateCacheHard drops a member's cached view AND drive nodes outright, forcing a
// full re-fetch. Used where the cached tree can't be trusted at all (migration reshapes
// or empties the drive), so serving the stale tree would show wrong contents.
func (d *Dashboard) invalidateCacheHard(pubkey string) {
	d.mu.Lock()
	delete(d.cache, pubkey)
	delete(d.driveNodes, pubkey)
	d.mu.Unlock()
}

func ext(name string) string {
	return strings.TrimPrefix(path.Ext(name), ".")
}

func isSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

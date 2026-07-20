package dashboard

import (
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/blossom"
	"hanami/internal/drive"
	"hanami/internal/folders"
	"hanami/internal/imgstrip"
	"hanami/internal/privatelist"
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
	defer d.ingest.release()
	// Bound the whole request body so a large multipart upload can't spill
	// unboundedly to temp files / memory. maxUpload is the per-file ceiling; the
	// slack covers the multipart envelope + other form fields.
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+(8<<20))
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		http.Error(w, "bad upload: "+err.Error(), http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		opError(w, "Choose a file to upload.")
		return
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, maxUpload))
	if err != nil || len(body) == 0 {
		opError(w, "That file is empty or couldn't be read.")
		return
	}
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
	// Privacy: strip EXIF/XMP/comments from JPEGs before they leave the device
	// (opt-out in Settings → Uploads). Lossless, pixels are untouched, but it
	// changes the bytes, so the content hash is computed on the cleaned image.
	prefs := d.effectivePrefs(r)
	// Resize: downscale images past the user's cap (Settings → Uploads) and
	// re-encode, before hashing and before the public/private split, so private
	// files are resized in plaintext then encrypted. JPEG/PNG only; others pass through.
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
	sha := blossom.SHA256Hex(body)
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

	// Private upload: encrypt the (already EXIF-stripped) bytes, store ciphertext,
	// and record the key in the private list. Needs a signer to publish the list.
	if r.PostFormValue("private") == "1" {
		if sess.Signer == nil {
			http.Error(w, "sign in with a bunker to store private files", http.StatusForbidden)
			return
		}
		d.uploadPrivate(w, r, sess, body, filename, ctype, wants, destFolder)
		return
	}

	var rows []transferRow
	var stored []string // servers that now hold the blob (for the kind:30065 hints)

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
		names := d.serverNamesOf(ctx, sess)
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
		if d.hasDrive(ctx, sess) {
			// Drive-active: record the public file as a drive node (named + filed in
			// one event) instead of the legacy kind:30065 + folder membership.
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
		} else {
			// Legacy: a kind:30065 name event, plus folder membership if filed.
			if err := d.publishPublicMeta(ctx, sess, privatelist.FileMeta{
				SHA256: sha, Name: filename, Type: ctype, Size: &size,
				Dim: imageDim(body), Servers: stored,
			}); err != nil {
				rows = append(rows, transferRow{Label: "Name index", OK: false, Note: err.Error()})
			}
			if destFolder != nil {
				if ev, ok := destFolder.EditEvent(func(tags *nostr.Tags) { folders.AddMember(tags, sha, filename) }); ok {
					if err := d.publish(ctx, sess, ev); err != nil {
						rows = append(rows, transferRow{Label: "Folder", OK: false, Note: err.Error()})
					}
				}
			}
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
		RefreshHref: uploadRefreshHref(r),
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
		// Retire the public name event too, so it doesn't dangle past the blob.
		_ = d.deletePublicMeta(ctx, sess, sha)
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

// invalidateCacheFor drops just one member's cached view. A mutation only changes
// the acting member's library/folders/private-list, so evicting everyone (as
// invalidateCache does) would force every other member into a needless networked
// re-hydrate. The cache is keyed by pubkey, so this is both correct and cheap.
func (d *Dashboard) invalidateCacheFor(pubkey string) {
	d.mu.Lock()
	delete(d.cache, pubkey)
	delete(d.driveNodes, pubkey) // a publish changed a node; the next load must re-fetch, not serve the stale tree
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

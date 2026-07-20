package dashboard

import (
	"archive/zip"
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/blossom"
	"hanami/internal/drive"
	"hanami/internal/folders"
	"hanami/internal/privatelist"
	"hanami/internal/session"
)

type bulkTarget struct{ Value, Label string }

type bulkCopyData struct {
	Count   int
	Shas    []string
	Servers []bulkTarget
}

type bulkMoveData struct {
	Count                                      int
	Shas                                       []string
	From                                       string
	FromLabel                                  string
	Back                                       string // view URL, for the inline new-folder redirect
	Path, Server, Kind, Query, View, Sort, Dir string
	Targets                                    []moveTarget
}

type bulkDownloadData struct {
	Count          int
	ZipHref        string
	SkippedPrivate int
}

// bulkShas parses + validates the checked shas from a bulk request body.
// dropPrivateShas removes encrypted-file shas from a selection. Copy/Move act on
// public blobs (and public folder events); private files use their own paths, so
// a private sha slipping into a mixed selection must not be replicated or filed
// into a public folder.
func dropPrivateShas(shas []string, priv privatelist.PrivateList) []string {
	if len(priv.Entries) == 0 {
		return shas
	}
	private := make(map[string]bool, len(priv.Entries))
	for _, e := range priv.Entries {
		private[e.SHA256] = true
	}
	out := make([]string, 0, len(shas))
	for _, s := range shas {
		if !private[s] {
			out = append(out, s)
		}
	}
	return out
}

func (d *Dashboard) bulkShas(r *http.Request) []string {
	_ = r.ParseMultipartForm(bulkMaxForm)
	return cleanShaList(r.PostForm["sha"])
}

// BulkCopy renders the server picker for copying the selected files.
func (d *Dashboard) BulkCopy(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "copy")
	if !ok {
		return
	}
	shas := d.bulkShas(r)
	if len(shas) == 0 {
		d.blankModal(w)
		return
	}
	names := d.serverNamesOf(r.Context(), sess)
	servers := make([]bulkTarget, 0, len(sess.Servers)+1)
	if d.cfg.IsMember(sess.Pubkey) {
		servers = append(servers, bulkTarget{Value: localTarget, Label: "This server"})
	}
	for _, srv := range sess.Servers {
		servers = append(servers, bulkTarget{Value: srv, Label: serverLabel(names, srv)})
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.bulkCopy.Execute(w, bulkCopyData{Count: len(shas), Shas: shas, Servers: servers})
}

// BulkCopyRun copies every selected file to every chosen destination, reusing
// the HEAD-verified replicateTo, and renders a per-destination summary.
func (d *Dashboard) BulkCopyRun(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "copy")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	// One slot for the whole bulk run; it copies blobs one at a time, so a single
	// slot bounds its in-memory footprint to one blob.
	if !d.ingest.acquire(r.Context()) {
		return
	}
	defer d.ingest.release()
	_ = r.ParseMultipartForm(bulkMaxForm)
	shas := cleanShaList(r.PostForm["sha"])
	targets := r.PostForm["target"]
	if len(shas) == 0 || len(targets) == 0 {
		d.blankModal(w)
		return
	}
	ctx := r.Context()
	_, priv, lib := d.cachedView(ctx, sess)
	shas = dropPrivateShas(shas, priv) // copy applies to public blobs only
	if len(shas) == 0 {
		d.blankModal(w)
		return
	}
	typeOf := map[string]string{}
	for _, it := range lib.Items {
		typeOf[it.SHA256] = it.Type
	}

	var rows []transferRow
	for _, t := range targets {
		okN, failN := 0, 0
		for _, sha := range shas {
			sources, local := d.placementOf(sess.Pubkey, lib, sha)
			if t == localTarget {
				if err := d.copyToLocal(ctx, sess, sha, typeOf[sha], sources, local); err == nil {
					okN++
				} else {
					failN++
				}
				continue
			}
			if err := d.replicateTo(ctx, sess, t, sha, typeOf[sha], sources); err == nil {
				okN++
			} else {
				failN++
			}
		}
		label := hostOf(t)
		if t == localTarget {
			label = "This server"
		}
		note := "copied"
		if failN > 0 {
			note = itoa(okN) + " of " + itoa(okN+failN) + " copied"
		}
		rows = append(rows, transferRow{Label: label, OK: failN == 0, Note: note})
	}
	d.invalidateCacheFor(sess.Pubkey)
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.transferModal.Execute(w, transferData{Title: "Copied " + itoa(len(shas)) + " file" + plural(len(shas)), Rows: rows, Picker: false, RefreshHref: viewPartialHref(r)})
}

// copyToLocal stores a blob into the built-in store (for a bulk copy to "This
// server"), fetching it from wherever it lives if it isn't already local.
func (d *Dashboard) copyToLocal(ctx context.Context, sess *session.Session, sha, typ string, sources []string, local bool) error {
	if local || !d.cfg.IsMember(sess.Pubkey) {
		return nil
	}
	data, err := blossom.FetchBlob(ctx, d.store, sources, sha, sess.Signer)
	if err != nil {
		return err
	}
	return d.keepLocal(ctx, sess.Pubkey, sha, "", typ, data)
}

// BulkMove renders the folder picker for filing the selected files.
func (d *Dashboard) BulkMove(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "move files")
	if !ok {
		return
	}
	shas := d.bulkShas(r)
	if len(shas) == 0 {
		d.blankModal(w)
		return
	}
	folderList, _, _ := d.cachedView(r.Context(), sess)
	from := strings.Trim(r.PostFormValue("path"), "/")
	back := viewHref(orDefault(r.PostFormValue("view"), "icons"), from, r.PostFormValue("server"), r.PostFormValue("q"), r.PostFormValue("kind"))
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.bulkMove.Execute(w, bulkMoveData{
		Count: len(shas), Shas: shas,
		From:      from,
		FromLabel: sourceLabel(folderList, from),
		Back:      back,
		Path:      r.PostFormValue("path"), Server: r.PostFormValue("server"), Kind: r.PostFormValue("kind"),
		Query: r.PostFormValue("q"), View: r.PostFormValue("view"), Sort: r.PostFormValue("sort"), Dir: r.PostFormValue("dir"),
		Targets: moveTargets(folderList, ""), // batch: no single "here"
	})
}

// BulkMoveRun adds every selected file to the target folder (one folder-event
// rewrite), removes them from the source folder, then reloads the view.
func (d *Dashboard) BulkMoveRun(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "move files")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	_ = r.ParseMultipartForm(bulkMaxForm)
	shas := cleanShaList(r.PostForm["sha"])
	to := r.PostFormValue("to") // "" = move out to All Files (remove from source)
	from := strings.Trim(r.PostFormValue("path"), "/")
	if len(shas) == 0 || (to == "" && from == "") {
		d.blankModal(w)
		return
	}
	ctx := r.Context()

	// Drive-active: reparent each selected file node to the target folder (or Root).
	// Drive files (public and private) are all foldered, so both move.
	if d.hasDrive(ctx, sess) {
		if tree, ok := d.loadDriveTree(ctx, sess); ok {
			type fileNode struct {
				id   string
				node drive.Node
			}
			byHash := map[string]fileNode{}
			for id, n := range tree.Nodes() {
				if n.Type == drive.TypeFile && n.BlobHash != "" {
					byHash[n.BlobHash] = fileNode{id, n}
				}
			}
			parent := drive.Root
			if to != "" {
				parent = to // the target folder's drive node id
			}
			for _, sha := range shas {
				if e, ok := byHash[sha]; ok {
					e.node.Parent = parent
					if err := d.putNode(ctx, sess, e.id, e.node); err != nil {
						opError(w, "Move failed: "+err.Error())
						return
					}
				}
			}
		}
		d.invalidateCacheFor(sess.Pubkey)
		redirectHelm(w, viewHref(orDefault(r.PostFormValue("view"), "icons"), from, r.PostFormValue("server"), r.PostFormValue("q"), r.PostFormValue("kind")))
		return
	}

	folderList, priv, _ := d.cachedView(ctx, sess)
	shas = dropPrivateShas(shas, priv) // move applies to public blobs only
	if len(shas) == 0 {
		d.blankModal(w)
		return
	}
	names := folders.BuildNameMap(folderList)

	if to != "" {
		target := folderByID(folderList, to)
		if target == nil {
			opError(w, "That folder no longer exists.")
			return
		}
		ev, edited := target.EditEvent(func(tags *nostr.Tags) {
			for _, sha := range shas {
				if !target.HasFile(sha) {
					folders.AddMember(tags, sha, names[sha])
				}
			}
		})
		if edited {
			if err := d.publish(ctx, sess, ev); err != nil {
				opError(w, "Move failed: "+err.Error())
				return
			}
		}
	}
	if from != "" {
		if src := folderByPath(folderList, from); src != nil && src.Identifier != to {
			ev2, ok := src.EditEvent(func(tags *nostr.Tags) {
				for _, sha := range shas {
					folders.RemoveMember(tags, sha)
				}
			})
			if ok {
				_ = d.publish(ctx, sess, ev2)
			}
		}
	}
	d.invalidateCacheFor(sess.Pubkey)
	redirectHelm(w, viewHref(orDefault(r.PostFormValue("view"), "icons"), from, r.PostFormValue("server"), r.PostFormValue("q"), r.PostFormValue("kind")))
}

// BulkDownload offers a single zip of the selected files. Private files are
// encrypted and can't be zipped, so they're excluded (and counted).
func (d *Dashboard) BulkDownload(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	shas := d.bulkShas(r)
	_, priv, _ := d.cachedView(r.Context(), sess)
	private := make(map[string]bool, len(priv.Entries))
	for _, e := range priv.Entries {
		private[e.SHA256] = true
	}
	q := url.Values{}
	skipped := 0
	for _, sha := range shas {
		if private[sha] {
			skipped++
			continue
		}
		q.Add("sha", sha)
	}
	href := ""
	if len(q["sha"]) > 0 {
		href = "/app/bulk-zip?" + q.Encode()
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.bulkDownload.Execute(w, bulkDownloadData{Count: len(q["sha"]), ZipHref: href, SkippedPrivate: skipped})
}

// BulkZip streams the selected public blobs as a zip. Each blob is fetched
// locally-first, then healed across the user's servers (the browser never talks
// to a remote host), so this is a proxied, content-addressed archive.
func (d *Dashboard) BulkZip(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	shas := cleanShaList(r.URL.Query()["sha"])
	if len(shas) == 0 {
		http.Error(w, "nothing selected", http.StatusBadRequest)
		return
	}
	folderList, _, _ := d.cachedView(r.Context(), sess)
	d.streamZip(w, r.Context(), sess, shas, "hanami-files.zip", folders.BuildNameMap(folderList))
}

// FolderZip streams a folder's public files as a zip. Folder membership is
// inherently public shas (private files' membership lives in the encrypted
// private list, never in the public folder event), so nothing private can leak.
// Only the folder's own direct members are included, not nested subfolders.
func (d *Dashboard) FolderZip(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	path := strings.Trim(r.URL.Query().Get("path"), "/")
	if path == "" {
		http.Error(w, "no folder", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	folderList, _, _ := d.cachedView(ctx, sess)
	src := folderByPath(folderList, path)
	if src == nil {
		http.Error(w, "no such folder", http.StatusNotFound)
		return
	}
	seen := map[string]bool{}
	var shas []string
	add := func(s string) {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" && !seen[s] {
			seen[s] = true
			shas = append(shas, s)
		}
	}
	for _, f := range src.Files {
		add(f.SHA)
	}
	for _, s := range src.SHAs {
		add(s)
	}
	if len(shas) == 0 {
		http.Error(w, "this folder has no downloadable files", http.StatusBadRequest)
		return
	}
	d.streamZip(w, ctx, sess, shas, zipFilename(src.Name)+".zip", folders.BuildNameMap(folderList))
}

// streamZip writes a content-addressed zip of shas to w. Each blob is fetched
// locally-first then healed across the user's servers, so the archive is proxied
// (the browser never talks to a remote host). Unreachable blobs are skipped
// rather than aborting the whole archive. Shared by BulkZip and FolderZip.
func (d *Dashboard) streamZip(w http.ResponseWriter, ctx context.Context, sess *session.Session, shas []string, filename string, names map[string]string) {
	w.Header().Set("content-type", "application/zip")
	w.Header().Set("content-disposition", `attachment; filename="`+filename+`"`)
	zw := zip.NewWriter(w)
	defer zw.Close()

	used := map[string]int{}
	for _, sha := range shas {
		data, err := blossom.FetchBlob(ctx, d.store, sess.Servers, sha, sess.Signer)
		if err != nil {
			continue // skip unreachable blobs rather than abort the whole archive
		}
		name := zipName(names[sha], sha, used)
		f, err := zw.Create(name)
		if err != nil {
			return
		}
		if _, err := f.Write(data); err != nil {
			return
		}
	}
}

// folderZipHref is the download link for a folder's zip, or "" when the folder
// has no public files (so the menu item is hidden).
func folderZipHref(f folders.Folder) string {
	if len(f.SHAs) == 0 && len(f.Files) == 0 {
		return ""
	}
	return "/app/folder-zip?path=" + url.QueryEscape(f.Path)
}

// zipFilename sanitizes a folder name for use in a Content-Disposition filename
// and a zip base name: no path separators, quotes, or control characters.
func zipFilename(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == '"' || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, strings.TrimSpace(name))
	if name == "" {
		return "folder"
	}
	if len([]rune(name)) > 80 {
		name = string([]rune(name)[:80])
	}
	return name
}

// zipName picks a unique, safe entry name for a blob in the archive.
func zipName(name, sha string, used map[string]int) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "\\", "_")
	if name == "" {
		name = sha[:12]
	}
	used[name]++
	if n := used[name]; n > 1 {
		return itoa(n) + "-" + name
	}
	return name
}

func (d *Dashboard) blankModal(w http.ResponseWriter) {
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(""))
}

func itoa(n int) string { return strconv.Itoa(n) }

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// bulkMaxForm bounds the multipart body a bulk request may carry (many sha
// values + the view context). Shas are 64 bytes each, so this is generous.
const bulkMaxForm = 4 << 20

// cleanShaList normalizes and de-dupes the checked sha values from a bulk form.
func cleanShaList(raw []string) []string {
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		s = strings.ToLower(strings.TrimSpace(s))
		if isSHA256(s) && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// refreshGrid re-renders the current view's first page of cells (the "page"
// partial) so a bulk action's result shows in place. The view context rides in
// the bulk form (the .batchctx hidden inputs); this replays it as a GET so the
// existing serveLibrary path does all the work.
func (d *Dashboard) refreshGrid(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	d.reRenderView(w, r, sess, "partial")
}

// chromeOOB re-renders only the sidebar + seal-line counts out of band, so a
// surgical single-item delete refreshes the tallies while the item's own row is
// removed by the main swap (scroll preserved). The view context arrives via the
// delete button's h-include=".batchctx".
func (d *Dashboard) chromeOOB(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	d.reRenderView(w, r, sess, "chrome")
}

// reRenderView calls serveLibrary with the current view context (from the form)
// plus a mode flag (partial | chrome), for in-place refreshes.
func (d *Dashboard) reRenderView(w http.ResponseWriter, r *http.Request, sess *session.Session, mode string) {
	q := url.Values{}
	for _, k := range []string{"path", "server", "kind", "q", "view", "sort", "dir"} {
		if v := r.FormValue(k); v != "" {
			q.Set(k, v)
		}
	}
	q.Set(mode, "1")
	r2 := r.Clone(r.Context())
	r2.Method = http.MethodGet
	r2.URL.RawQuery = q.Encode()
	d.serveLibrary(w, r2, sess)
}

// BulkDelete deletes every selected file, public blobs everywhere, and private
// files via a single re-encrypted private-list rewrite, then re-renders the
// grid so the removed tiles disappear in place.
func (d *Dashboard) BulkDelete(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "delete files")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	if err := r.ParseMultipartForm(bulkMaxForm); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	shas := cleanShaList(r.PostForm["sha"])
	if len(shas) == 0 {
		d.refreshGrid(w, r, sess)
		return
	}
	ctx := r.Context()

	_, priv, _ := d.cachedView(ctx, sess)
	private := make(map[string]bool, len(priv.Entries))
	for _, e := range priv.Entries {
		private[e.SHA256] = true
	}

	// Public files: delete from the built-in store and every declared server.
	for _, sha := range shas {
		if private[sha] {
			continue
		}
		if d.cfg.IsMember(sess.Pubkey) {
			_ = d.store.Release(ctx, sha, sess.Pubkey)
		}
		for _, srv := range sess.Servers {
			_ = blossom.Delete(ctx, srv, sha, sess.Signer)
		}
		_ = d.deletePublicMeta(ctx, sess, sha) // retire the public name event too
	}
	// Private files: one list rewrite for the whole selection.
	d.bulkDeletePrivate(ctx, sess, shas, private)
	// Drive nodes (public + private) for the whole selection, in one tree load.
	d.deleteDriveNodesForShas(ctx, sess, shas)

	for _, sha := range shas {
		d.verified.forget(sess.Pubkey, sha)
	}
	d.invalidateCacheFor(sess.Pubkey)
	d.refreshGrid(w, r, sess)
}

// bulkDeletePrivate drops all selected private entries from the encrypted list in
// a single re-encrypt + republish, then deletes their ciphertext blobs. A no-op
// when the selection has no private files or the list is locked.
func (d *Dashboard) bulkDeletePrivate(ctx context.Context, sess *session.Session, shas []string, private map[string]bool) {
	var targets []string
	for _, s := range shas {
		if private[s] {
			targets = append(targets, s)
		}
	}
	if len(targets) == 0 {
		return
	}
	// Placement (from the merged view) for the ciphertext-blob deletes.
	_, priv, _ := d.cachedView(ctx, sess)
	placement := make(map[string][]string, len(priv.Entries))
	for i := range priv.Entries {
		placement[priv.Entries[i].SHA256] = priv.Entries[i].Servers
	}

	// New format: NIP-09 delete each file reference (no-op if legacy-only).
	for _, sha := range targets {
		_ = d.deleteFileEvent(ctx, sess, sha)
	}

	// Legacy format: one list rewrite removing every target that's in it.
	if ev := privatelist.FetchEvent(ctx, d.pool, sess.Relays, sess.Pubkey); ev != nil {
		decrypt := func(peer, ct string) (string, error) { return sess.Signer.NIP44Decrypt(ctx, peer, ct) }
		list := privatelist.Decode(ev.Content, sess.Pubkey, decrypt, sess.PassKey)
		if !list.Locked {
			changed := false
			for _, sha := range targets {
				if reduced, gone := privatelist.RemoveEntry(list, sha); gone != nil {
					list, changed = reduced, true
				}
			}
			if changed {
				if content, err := d.encryptPrivateList(ctx, sess, list, ev.Content); err == nil {
					_ = d.publish(ctx, sess, nostr.Event{Kind: privatelist.PrivateListKind, Content: content, Tags: cloneTags(ev.Tags)})
				}
			}
		}
	}

	// Delete the ciphertext blobs.
	for _, sha := range targets {
		for _, srv := range dedupeServers(placement[sha], sess.Servers) {
			_ = blossom.Delete(ctx, srv, sha, sess.Signer)
		}
		if d.cfg.IsMember(sess.Pubkey) {
			_ = d.store.Release(ctx, sha, sess.Pubkey)
		}
	}
}

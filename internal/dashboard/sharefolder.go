package dashboard

import (
	"bytes"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/blossom"
	"hanami/internal/folders"
	"hanami/internal/library"
	"hanami/internal/privatelist"
	"hanami/internal/privblob"
	"hanami/internal/shares"
)

// Folder shares (docs/memory "Model P", folder variant): a snapshot of every file
// under a folder's subtree, captured while the owner is signed in, under one
// expiry/revoke/npub policy. Each file (public or private) is served on demand at
// /s/<id>/f/<sha>; the landing page is a read-only browser. Snapshot, not live:
// private keys can only be read while the owner is signed in, so files added to
// the folder later aren't in an existing link (re-share to include them).

// folderBundle captures every file in the folder subtree at path as ShareFiles:
// public files served as-is, private files carrying their decryption key + iv.
func (d *Dashboard) folderBundle(folderList []folders.Folder, priv privatelist.PrivateList, lib library.Library, folderPath string) []shares.ShareFile {
	if folderPath == "" {
		return nil
	}
	var bundle []shares.ShareFile
	seen := map[string]bool{}
	names := folders.BuildNameMap(folderList)
	byItem := make(map[string]library.Item, len(lib.Items))
	for _, it := range lib.Items {
		byItem[it.SHA256] = it
	}
	privShas := map[string]bool{}
	for _, e := range priv.Entries {
		privShas[e.SHA256] = true
	}
	// Public files across the whole subtree.
	for _, f := range folders.Subtree(folderList, folderPath) {
		for _, sha := range f.SHAs {
			if seen[sha] || privShas[sha] { // skip a private ciphertext masquerading as a member
				continue
			}
			it, ok := byItem[sha]
			if !ok {
				continue // not in the reachable library
			}
			seen[sha] = true
			bundle = append(bundle, shares.ShareFile{
				SHA: sha, Name: orShort(names[sha], sha), Mime: it.Type, Servers: it.Servers, Public: true,
			})
		}
	}
	// Private files whose folder membership is inside the subtree.
	for _, e := range priv.Entries {
		if e.Encryption == nil || seen[e.SHA256] {
			continue
		}
		if e.FolderPath != folderPath && !strings.HasPrefix(e.FolderPath, folderPath+"/") {
			continue
		}
		seen[e.SHA256] = true
		bundle = append(bundle, shares.ShareFile{
			SHA: e.SHA256, Name: e.Name, Mime: e.Type, Servers: e.Servers,
			Key: e.Encryption.Key, IV: e.Encryption.IV, Public: false,
		})
	}
	return bundle
}

// pathShareBlocked reports whether sharing is blocked for a file whose folder is
// folderPath: true if that folder or any ancestor has share-policy "none". The
// policy is inherited down the whole subtree, so blocking a folder blocks its
// descendants too. Root files (folderPath "") are never blocked.
func pathShareBlocked(folderList []folders.Folder, folderPath string) bool {
	for p := folderPath; p != ""; p = parentPath(p) {
		if f := folders.FolderAt(folderList, p); f != nil && !f.Shareable() {
			return true
		}
	}
	return false
}

// blockedShaSet is the set of public blob hashes that live in a share-blocked
// folder (or its subtree), precomputed once per render for the item builder.
func blockedShaSet(folderList []folders.Folder) map[string]bool {
	blocked := map[string]bool{}
	for _, f := range folderList {
		if f.Path == "" || !pathShareBlocked(folderList, f.Path) {
			continue
		}
		for _, sha := range f.SHAs {
			blocked[sha] = true
		}
	}
	return blocked
}

// folderShareHref is the folder's "Share…" link, or "" when sharing is off, the
// viewer can't write, or the folder's own policy blocks sharing.
func (d *Dashboard) folderShareHref(f folders.Folder, canWrite bool) string {
	if !canWrite || !d.sharingOn() || f.Path == "" || !f.Shareable() {
		return ""
	}
	return "/folder/share?path=" + url.QueryEscape(f.Path)
}

// SetFolderSharePolicy flips a folder's per-folder share policy ("all" | "none")
// by republishing its list event with an updated share-policy tag. The tag is a
// Bloom-native convention preserved through rename/move, so the choice sticks.
func (d *Dashboard) SetFolderSharePolicy(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "change folder sharing")
	if !ok {
		return
	}
	id := r.PostFormValue("id")
	policy := r.PostFormValue("policy")
	if policy != "all" && policy != "none" {
		http.Error(w, "bad policy", http.StatusBadRequest)
		return
	}
	if !strings.HasPrefix(id, folders.FolderPrefix) {
		http.Error(w, "bad folder id", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	folderList, _, _ := d.cachedView(ctx, sess)
	src := folderByID(folderList, id)
	if src == nil {
		redirectHelm(w, backOf(r)) // already gone
		return
	}
	ev, ok := src.EditEvent(func(tags *nostr.Tags) { folders.SetSharePolicy(tags, policy) })
	if !ok {
		redirectHelm(w, backOf(r))
		return
	}
	if err := d.publish(ctx, sess, ev); err != nil {
		opError(w, "Couldn't update the folder: "+err.Error())
		return
	}
	d.invalidateCacheFor(sess.Pubkey)
	redirectHelm(w, backOf(r))
}

// folderDisplayName is the folder's label (its last path segment as a fallback).
func folderDisplayName(folderList []folders.Folder, folderPath string) string {
	if f := folders.FolderAt(folderList, folderPath); f != nil && f.Name != "" {
		return f.Name
	}
	if base := path.Base(folderPath); base != "." && base != "/" {
		return base
	}
	return folderPath
}

// ShareFolder renders the create-a-share dialog for a folder (reuses the file
// dialog with a folder action + target).
func (d *Dashboard) ShareFolder(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "share folders")
	if !ok {
		return
	}
	if !d.sharingOn() {
		opError(w, "Sharing is turned off for this instance.")
		return
	}
	folderPath := strings.Trim(r.URL.Query().Get("path"), "/")
	if folderPath == "" {
		http.Error(w, "no folder", http.StatusBadRequest)
		return
	}
	folderList, priv, lib := d.cachedView(r.Context(), sess)
	if f := folders.FolderAt(folderList, folderPath); f != nil && !f.Shareable() {
		opError(w, "This folder is set to not be shared.")
		return
	}
	bundle := d.folderBundle(folderList, priv, lib, folderPath)
	if len(bundle) == 0 {
		opError(w, "This folder has no files to share yet.")
		return
	}
	prefs := readPrefs(r)
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.shareDialog.Execute(w, shareDialogData{
		Action:      "/app/folder-share",
		TargetName:  "path",
		TargetValue: folderPath,
		Title:       folderDisplayName(folderList, folderPath),
		Note:        pluralFiles(len(bundle)) + " will be shared as one browsable page.",
		Options:     shareExpiryOptionList(),
		DefaultMode: prefs.ShareMode,
		DefaultExp:  prefs.ShareExp,
		Back:        backOf(r),
	})
}

// CreateFolderShare snapshots the folder subtree and mints a folder share link.
func (d *Dashboard) CreateFolderShare(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "share folders")
	if !ok {
		return
	}
	if !d.sharingOn() {
		opError(w, "Sharing is turned off for this instance.")
		return
	}
	folderPath := strings.Trim(r.PostFormValue("path"), "/")
	if folderPath == "" {
		opError(w, "No folder to share.")
		return
	}
	dur, ok := shareExpiryDur(r.PostFormValue("expiry"))
	if !ok {
		opError(w, "Pick an expiry for the link.")
		return
	}
	recipient, to, errMsg := d.shareRecipientFromForm(r)
	if errMsg != "" {
		opError(w, errMsg)
		return
	}
	folderList, priv, lib := d.cachedView(r.Context(), sess)
	if f := folders.FolderAt(folderList, folderPath); f != nil && !f.Shareable() {
		opError(w, "This folder is set to not be shared.")
		return
	}
	bundle := d.folderBundle(folderList, priv, lib, folderPath)
	if len(bundle) == 0 {
		opError(w, "This folder has no files to share yet.")
		return
	}
	name := folderDisplayName(folderList, folderPath)
	now := time.Now()
	var expiry int64
	if dur > 0 {
		expiry = now.Add(dur).Unix()
	}
	sh, err := d.shares.Create(shares.Share{
		Owner:     sess.Pubkey,
		Name:      name,
		Recipient: recipient,
		Expiry:    expiry,
		Created:   now.Unix(),
		Files:     bundle,
	})
	if err != nil {
		opError(w, "Couldn't create the share: "+err.Error())
		return
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.shareCreated.Execute(w, shareCreatedData{
		Link:    d.shareLink(sh.ID),
		Name:    name,
		Expires: shareExpiryText(sh.Expiry),
		To:      to,
		ID:      sh.ID,
		Back:    backOf(r),
	})
}

type folderShareRow struct {
	Name string
	Kind string
	Ext  string
	Raw  string // /s/<id>/f/<sha>/raw
}

type folderShareViewData struct {
	Name    string
	Count   string
	Rows    []folderShareRow
	Expires string
	Theme   string
}

// shareFolderLanding renders a folder share's read-only file browser.
func (d *Dashboard) shareFolderLanding(w http.ResponseWriter, r *http.Request, id string, sh shares.Share) {
	rows := make([]folderShareRow, 0, len(sh.Files))
	for _, f := range sh.Files {
		kind, ext := kindAndExt(f.Mime, f.Name)
		rows = append(rows, folderShareRow{Name: f.Name, Kind: kind, Ext: ext, Raw: "/s/" + id + "/f/" + f.SHA + "/raw"})
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.shareFolderView.Execute(w, folderShareViewData{
		Name:    sh.Name,
		Count:   pluralFiles(len(sh.Files)),
		Rows:    rows,
		Expires: shareExpiryText(sh.Expiry),
		Theme:   themeAttr(r),
	})
}

// shareFile serves one file from a folder share: decrypt-and-serve for private
// files, proxy-and-serve for public ones. Same policy gate as the whole share.
func (d *Dashboard) shareFile(w http.ResponseWriter, r *http.Request, id, sha string) {
	sh, ok := d.shares.Get(id)
	if !ok || !sh.Active(time.Now()) || !d.sharingOn() {
		http.Error(w, "link expired or not found", http.StatusGone)
		return
	}
	if !d.shareViewerOK(r, sh.Recipient) {
		http.Error(w, "sign in to view this share", http.StatusForbidden)
		return
	}
	var f *shares.ShareFile
	for i := range sh.Files {
		if sh.Files[i].SHA == sha {
			f = &sh.Files[i]
			break
		}
	}
	if f == nil {
		http.Error(w, "not part of this share", http.StatusNotFound)
		return
	}
	data, err := blossom.FetchBlob(r.Context(), d.store, f.Servers, f.SHA)
	if err != nil {
		http.Error(w, "file unavailable", http.StatusNotFound)
		return
	}
	if !f.Public {
		data, err = privblob.DecryptB64(f.Key, f.IV, data)
		if err != nil {
			http.Error(w, "could not decrypt the file", http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("cache-control", "private, no-store")
	serveBlobSafely(w, r, f.Name, bytes.NewReader(data))
}

func pluralFiles(n int) string {
	if n == 1 {
		return "1 file"
	}
	return strconv.Itoa(n) + " files"
}

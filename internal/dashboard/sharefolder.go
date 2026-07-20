package dashboard

import (
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/drive"
	"hanami/internal/folders"
	"hanami/internal/library"
	"hanami/internal/privatelist"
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
	fp := newFolderPolicy(folderList)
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
	// Public files across the whole subtree, skipping any descendant folder whose
	// own (or an ancestor's) policy forbids sharing: the "don't allow sharing"
	// flag is inherited down, so a parent share must not smuggle out a blocked
	// child's files.
	for _, f := range folders.Subtree(folderList, folderPath) {
		if fp.blockedPath(f.Path) {
			continue
		}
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
	// Private files whose folder membership is inside the subtree (and not blocked).
	for _, e := range priv.Entries {
		if e.Encryption == nil || seen[e.SHA256] {
			continue
		}
		if e.FolderPath != folderPath && !strings.HasPrefix(e.FolderPath, folderPath+"/") {
			continue
		}
		if fp.blockedPath(e.FolderPath) {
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

// folderPolicy answers share-policy questions with an O(1) path index and
// memoized ancestor inheritance, so the render path (and bundle capture) never
// rescan the folder list. Build one per render/operation and reuse it.
type folderPolicy struct {
	byPath  map[string]folders.Folder
	blocked map[string]bool // memoized folderPath -> blocked
}

func newFolderPolicy(folderList []folders.Folder) *folderPolicy {
	byPath := make(map[string]folders.Folder, len(folderList))
	for _, f := range folderList {
		byPath[f.Path] = f
	}
	return &folderPolicy{byPath: byPath, blocked: map[string]bool{}}
}

// blockedPath reports whether folderPath, or any ancestor, has share-policy
// "none" (inheritance down the subtree). Root files (folderPath "") are never
// blocked. Memoized, so repeated calls across a render are O(1) amortized.
func (fp *folderPolicy) blockedPath(folderPath string) bool {
	if v, ok := fp.blocked[folderPath]; ok {
		return v
	}
	b := false
	for p := folderPath; p != ""; p = parentPath(p) {
		if f, ok := fp.byPath[p]; ok && !f.Shareable() {
			b = true
			break
		}
	}
	fp.blocked[folderPath] = b
	return b
}

// blockedShas is the set of public blob hashes living in a blocked folder
// subtree, for the item builder's copy-link / share affordances.
func (fp *folderPolicy) blockedShas() map[string]bool {
	out := map[string]bool{}
	for _, f := range fp.byPath {
		if f.Path == "" || !fp.blockedPath(f.Path) {
			continue
		}
		for _, sha := range f.SHAs {
			out[sha] = true
		}
	}
	return out
}

// pathShareBlocked / blockedShaSet are one-shot wrappers for the rare per-click
// share paths that don't already hold a folderPolicy.
func pathShareBlocked(folderList []folders.Folder, folderPath string) bool {
	return newFolderPolicy(folderList).blockedPath(folderPath)
}

func blockedShaSet(folderList []folders.Folder) map[string]bool {
	return newFolderPolicy(folderList).blockedShas()
}

// folderShareHref is the folder's "Share…" link, or "" when sharing is off, the
// viewer can't write, or the folder's policy (its own or an ancestor's) blocks
// sharing. Takes the render's shared policy so it stays O(1) per folder.
func (d *Dashboard) folderShareHref(fp *folderPolicy, f folders.Folder, canWrite bool) string {
	if !canWrite || !d.sharingOn() || f.Path == "" || fp.blockedPath(f.Path) {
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
	if d.refuseWhenImporting(w, sess) {
		return
	}
	id := r.PostFormValue("id")
	policy := r.PostFormValue("policy")
	if policy != "all" && policy != "none" {
		http.Error(w, "bad policy", http.StatusBadRequest)
		return
	}
	ctx := r.Context()

	// Drive-active: set the folder node's share policy.
	if d.hasDrive(ctx, sess) {
		if tree, ok := d.loadDriveTree(ctx, sess); ok {
			if node, exists := tree.Get(id); exists && node.Type == drive.TypeFolder {
				node.SharePolicy = policy
				if err := d.putNode(ctx, sess, id, node); err != nil {
					opError(w, "Couldn't update the folder: "+err.Error())
					return
				}
			}
		}
		d.invalidateCacheFor(sess.Pubkey)
		redirectHelm(w, backOf(r))
		return
	}

	if !strings.HasPrefix(id, folders.FolderPrefix) {
		http.Error(w, "bad folder id", http.StatusBadRequest)
		return
	}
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
	if pathShareBlocked(folderList, folderPath) {
		opError(w, "This folder is set to not be shared.")
		return
	}
	bundle := d.folderBundle(folderList, priv, lib, folderPath)
	if len(bundle) == 0 {
		opError(w, "This folder has no files to share yet.")
		return
	}
	prefs := d.effectivePrefs(r)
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
	if pathShareBlocked(folderList, folderPath) {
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
	sh, err := d.shares.Create(shares.Share{
		Owner:     sess.Pubkey,
		Name:      name,
		Recipient: recipient,
		Expiry:    expiryUnix(now, dur),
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
		kind, _ := kindAndExt(f.Mime, f.Name)
		rows = append(rows, folderShareRow{Name: f.Name, Kind: kind, Raw: "/s/" + id + "/f/" + f.SHA + "/raw"})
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
	sh, ok := d.liveShare(id)
	if !ok {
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
	d.serveShareBytes(w, r, f.Servers, f.SHA, f.Key, f.IV, f.Name)
}

func pluralFiles(n int) string {
	if n == 1 {
		return "1 file"
	}
	return strconv.Itoa(n) + " files"
}

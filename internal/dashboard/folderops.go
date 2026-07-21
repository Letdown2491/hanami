package dashboard

import (
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/drive"
	"hanami/internal/folders"
)

// opError renders a small modal error card (HTTP 200 so helm swaps it into
// #modal, keeping the dialog open with the message rather than failing silently).
func opError(w http.ResponseWriter, msg string) {
	w.Header().Set("content-type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>`+
		`<div class="modal-card modal-sm" role="dialog" aria-modal="true">`+
		`<a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>`+
		`<h2 class="modal-title">Couldn't complete that</h2>`+
		`<div class="modal-note">%s</div>`+
		`<div class="modal-actions"><a class="btn-go" href="/blank" h-get h-target="#modal" h-swap="inner">Close</a></div></div>`,
		template.HTMLEscapeString(msg))
}

// containingFolders returns the folders that currently hold sha.
func containingFolders(fs []folders.Folder, sha string) []folders.Folder {
	sha = strings.ToLower(sha)
	var out []folders.Folder
	for _, f := range fs {
		if f.HasFile(sha) {
			out = append(out, f)
		}
	}
	return out
}

// folderByID finds a folder by its raw d-tag identifier.
func folderByID(fs []folders.Folder, id string) *folders.Folder {
	for i := range fs {
		if fs[i].Identifier == id {
			return &fs[i]
		}
	}
	return nil
}

type renameData struct {
	Sha     string
	Name    string
	Current string
	Back    string
	Private bool
}

// Rename renders the rename modal: an editable name for any file. The name lives
// on the file's own reference event (kind:30065 public / kind:30064 private, per
// docs/private-files.md), so renaming works whether or not the file is in a
// folder, and is always a Nostr metadata edit, never a re-upload.
func (d *Dashboard) Rename(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "rename")
	if !ok {
		return
	}
	sha := strings.ToLower(r.URL.Query().Get("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	folderList, priv, _ := d.cachedView(ctx, sess)
	cur := d.nameMap(ctx, sess, folderList)[sha]
	private := false
	for _, e := range priv.Entries {
		if e.SHA256 == sha {
			private = true
			if cur == "" {
				cur = e.Name
			}
			break
		}
	}

	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.renameModal.Execute(w, renameData{
		Sha:     sha,
		Name:    orShort(cur, sha),
		Current: cur,
		Back:    backOf(r),
		Private: private,
	})
}

// RenameApply writes the new name onto the file's own reference event. For a
// private file it re-encrypts the name into its kind:30064 event; for a public
// file it replaces the kind:30065 event (the canonical name) and keeps any
// folder-hint names in sync as the legacy fallback. Works for loose files.
func (d *Dashboard) RenameApply(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "rename")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	sha := strings.ToLower(r.PostFormValue("sha"))
	name := strings.TrimSpace(r.PostFormValue("name"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	if name == "" {
		opError(w, "Give the file a name.")
		return
	}
	ctx := r.Context()

	// Drive-active: rename the file node (one event covers public + private).
	if d.hasDrive(ctx, sess) {
		remaining := 1 // default (already a node / not from Unindexed): no All-Files bounce
		if tree, ok := d.loadDriveTree(ctx, sess); ok {
			if id, node, found := driveNodeBySha(tree, sha); found {
				node.Name = name
				if err := d.putNode(ctx, sess, id, node); err != nil {
					opError(w, "Rename failed: "+err.Error())
					return
				}
			} else {
				// Unindexed blob: adopt it with the given name (adopt-then-act),
				// refusing private ciphertext.
				rem, msg := d.adoptUnindexedInto(ctx, sess, sha, name, drive.Root)
				if msg != "" {
					opError(w, msg)
					return
				}
				remaining = rem
			}
		}
		d.invalidateCacheFor(sess.Pubkey)
		redirectHelm(w, landAfterUnindexed(r, remaining))
		return
	}

	folderList, priv, lib := d.cachedView(ctx, sess)

	// Private file: re-encrypt the new name into its kind:30064 event.
	for _, e := range priv.Entries {
		if e.SHA256 == sha {
			e.Name, e.Alt = name, name
			if err := d.publishFileEvent(ctx, sess, e); err != nil {
				opError(w, "Rename failed: "+err.Error())
				return
			}
			d.invalidateCacheFor(sess.Pubkey)
			redirectHelm(w, backOf(r))
			return
		}
	}

	// Public file: the kind:30065 event is the canonical name. Carry over its
	// existing metadata (or synthesize from the library placement) and rename.
	meta := d.publicMeta(ctx, sess)[sha]
	meta.SHA256, meta.Name, meta.Alt = sha, name, name
	if meta.Type == "" || meta.Size == nil || len(meta.Servers) == 0 {
		for i := range lib.Items {
			if lib.Items[i].SHA256 != sha {
				continue
			}
			it := lib.Items[i]
			if meta.Type == "" {
				meta.Type = it.Type
			}
			if meta.Size == nil {
				sz := it.Size
				meta.Size = &sz
			}
			if len(meta.Servers) == 0 {
				meta.Servers = append([]string{}, it.Servers...)
				if it.Local {
					meta.Servers = append([]string{d.cfg.ServiceURL}, meta.Servers...)
				}
			}
			break
		}
	}
	if err := d.publishPublicMeta(ctx, sess, meta); err != nil {
		opError(w, "Rename failed: "+err.Error())
		return
	}
	// Keep folder-hint names in sync (the fallback other clients still read).
	for _, f := range containingFolders(folderList, sha) {
		if ev, ok := f.EditEvent(func(tags *nostr.Tags) { folders.SetName(tags, sha, name) }); ok {
			_ = d.publish(ctx, sess, ev)
		}
	}
	d.invalidateCacheFor(sess.Pubkey)
	redirectHelm(w, backOf(r))
}

type moveData struct {
	Sha           string
	Name          string
	Back          string
	From          string // current folder path ("" = All Files / none)
	FromLabel     string // leaf name of the source folder, for the scope line
	NewFolderHref string // create-a-folder-and-file-into-it, in one step
	Targets       []moveTarget
}

type moveTarget struct {
	ID    string
	Label string // leaf folder name (nesting is shown by indent, not path)
	Count int    // members currently in the folder
	PadPx int    // left indent = depth of the folder in the tree
	Here  bool   // the file is already in this folder
}

// folderRow is one folder in depth-first tree order with its nesting depth.
type folderRow struct {
	Folder folders.Folder
	Depth  int
}

// folderTreeRows flattens the folder list into proper tree order: depth-first, each
// parent immediately before its descendants, siblings sorted by name the way the
// sidebar sorts them. Nesting is derived from the real parent-child structure, NOT from
// the input order, so however the folders are emitted (drive node-id order, legacy, a
// future source) the tree is always correct and the pickers can't drift from the
// sidebar. Root (path "") is excluded; it's the dedicated "All Files" row in each
// picker. Children are bucketed by parent once (O(n log n)) rather than re-scanning the
// whole slice per node.
func folderTreeRows(fs []folders.Folder) []folderRow {
	byParent := map[string][]folders.Folder{}
	for _, f := range fs {
		if f.Path == "" {
			continue // root is the dedicated "All Files" row, never a tree node
		}
		p := parentPath(f.Path)
		byParent[p] = append(byParent[p], f)
	}
	for p := range byParent {
		kids := byParent[p]
		sort.Slice(kids, func(i, j int) bool { return kids[i].Name < kids[j].Name })
	}
	var out []folderRow
	var walk func(path string, depth int)
	walk = func(path string, depth int) {
		for _, c := range byParent[path] {
			out = append(out, folderRow{Folder: c, Depth: depth})
			walk(c.Path, depth+1)
		}
	}
	walk("", 0)
	return out
}

// moveTargets builds the folder-tree rows shared by the single-file and batch
// move modals: every folder (root excluded, it's the "All Files" row), with its
// member count and indent depth. here marks the folder(s) already holding sha
// (single-file only; pass "" to skip).
func moveTargets(fs []folders.Folder, sha string) []moveTarget {
	var out []moveTarget
	for _, row := range folderTreeRows(fs) {
		f := row.Folder
		out = append(out, moveTarget{
			ID:    f.Identifier,
			Label: f.Name,
			Count: len(f.SHAs),
			PadPx: 9 + row.Depth*18,
			Here:  sha != "" && f.HasFile(sha),
		})
	}
	return out
}

// sourceLabel is the scope-line label for the folder a move started in (its leaf
// name); "" when the file isn't in a folder.
func sourceLabel(fs []folders.Folder, from string) string {
	from = strings.Trim(from, "/")
	if from == "" {
		return ""
	}
	if src := folderByPath(fs, from); src != nil {
		return src.Name
	}
	if i := strings.LastIndex(from, "/"); i >= 0 {
		return from[i+1:]
	}
	return from
}

// Move renders the move modal: a list of the user's folders to file the blob
// into. Moving is add-to-target (+ remove-from-source), all as folder-list edits.
func (d *Dashboard) Move(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "move files")
	if !ok {
		return
	}
	sha := strings.ToLower(r.URL.Query().Get("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	from := strings.Trim(r.URL.Query().Get("path"), "/")
	back := backOf(r)
	folderList, _, _ := d.cachedView(r.Context(), sess)

	// New-folder-then-file, in one publish. Parent is top level; `from` rides
	// along so the file also leaves its current folder.
	nf := url.Values{"sha": {sha}, "from": {from}, "back": {back}}

	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.moveModal.Execute(w, moveData{
		Sha:           sha,
		Name:          orShort(folders.BuildNameMap(folderList)[sha], sha),
		Back:          back,
		From:          from,
		FromLabel:     sourceLabel(folderList, from),
		NewFolderHref: "/folder/new?" + nf.Encode(),
		Targets:       moveTargets(folderList, sha),
	})
}

// MoveApply adds the blob to the target folder, removes it from the source
// folder (when the move originated inside one), republishes both, and refreshes.
func (d *Dashboard) MoveApply(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "move files")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	sha := strings.ToLower(r.PostFormValue("sha"))
	to := r.PostFormValue("to") // target folder identifier ("" = remove only)
	from := strings.Trim(r.PostFormValue("path"), "/")
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	ctx := r.Context()

	// Drive-active: set the file node's parent to the target folder node id (or
	// Root when "to" is empty). One event; the derived path follows.
	if d.hasDrive(ctx, sess) {
		remaining := 1 // default (already a node / not from Unindexed): no All-Files bounce
		if tree, ok := d.loadDriveTree(ctx, sess); ok {
			if id, node, found := driveNodeBySha(tree, sha); found {
				node.Parent = drive.Root
				if to != "" {
					node.Parent = to // the target folder's drive node id
				}
				if err := d.putNode(ctx, sess, id, node); err != nil {
					opError(w, "Move failed: "+err.Error())
					return
				}
			} else {
				// No node yet: this is an unindexed blob. Adopt it straight into the
				// target folder (adopt-then-act), refusing private ciphertext.
				rem, msg := d.adoptUnindexedInto(ctx, sess, sha, "", to)
				if msg != "" {
					opError(w, msg)
					return
				}
				remaining = rem
			}
		}
		d.invalidateCacheFor(sess.Pubkey)
		redirectHelm(w, landAfterUnindexed(r, remaining))
		return
	}

	folderList, _, _ := d.cachedView(ctx, sess)

	// Carry the file's existing display name to the destination.
	name := folders.BuildNameMap(folderList)[sha]

	// Add to the target folder (unless "to" is empty: a plain remove-from-source).
	if to != "" {
		target := folderByID(folderList, to)
		if target == nil {
			opError(w, "That folder no longer exists.")
			return
		}
		if !target.HasFile(sha) {
			ev, ok := target.EditEvent(func(tags *nostr.Tags) { folders.AddMember(tags, sha, name) })
			if !ok {
				opError(w, "Couldn't edit that folder, its source event is missing. Try reloading.")
				return
			}
			if err := d.publish(ctx, sess, ev); err != nil {
				opError(w, "Move failed: "+err.Error())
				return
			}
		}
	}

	// Remove from the source folder when the move started inside one that isn't
	// the target.
	if from != "" {
		if src := folderByPath(folderList, from); src != nil && src.Identifier != to && src.HasFile(sha) {
			ev, ok := src.EditEvent(func(tags *nostr.Tags) { folders.RemoveMember(tags, sha) })
			if !ok {
				opError(w, "Moved into the folder, but its old folder's source event is missing.")
				return
			}
			if err := d.publish(ctx, sess, ev); err != nil {
				opError(w, "Moved into the folder, but couldn't remove it from the old one: "+err.Error())
				return
			}
		}
	}

	redirectHelm(w, backOf(r))
}

func folderByPath(fs []folders.Folder, path string) *folders.Folder {
	return folders.FolderAt(fs, path)
}

func folderLabel(f folders.Folder) string {
	if f.Path == "" {
		return f.Name + " (Home)"
	}
	return f.Path
}

func orShort(name, sha string) string {
	if strings.TrimSpace(name) != "" {
		return name
	}
	return short(sha)
}

// backOf resolves the return URL from a request (query on GET, form on POST),
// defaulting to the dashboard root.
func backOf(r *http.Request) string {
	b := r.URL.Query().Get("back")
	if b == "" {
		b = r.PostFormValue("back")
	}
	// Must be a same-origin absolute path. Reject anything not starting with "/", and
	// any "//x" or "/\x": browsers normalize the backslash to a slash, so both are
	// protocol-relative URLs that would redirect off-site.
	if b == "" || b[0] != '/' || (len(b) > 1 && (b[1] == '/' || b[1] == '\\')) {
		return "/"
	}
	return b
}

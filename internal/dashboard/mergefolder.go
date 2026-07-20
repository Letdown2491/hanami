package dashboard

import (
	"context"
	"net/http"
	"strings"

	"hanami/internal/drive"
	"hanami/internal/folders"
	"hanami/internal/session"

	"github.com/nbd-wtf/go-nostr"
)

// folderMergeTargets lists every folder src may merge INTO: all folders except
// src's own subtree. Unlike move, the current parent IS a valid target (merging
// dissolves src's files into it), and there is no root ("All Files") row —
// merging into the top level isn't offered.
func folderMergeTargets(fs []folders.Folder, srcPath string) []folderMoveTarget {
	srcPath = strings.Trim(srcPath, "/")
	var out []folderMoveTarget
	for _, f := range fs {
		if f.Path == "" {
			continue // no merging into the root
		}
		if f.Path == srcPath || strings.HasPrefix(f.Path, srcPath+"/") {
			continue // into itself or a descendant
		}
		out = append(out, folderMoveTarget{
			Path:  f.Path,
			Label: f.Name,
			PadPx: 9 + folderDepth(f.Path)*18,
		})
	}
	return out
}

// MergeFolder renders the merge-folder modal: a destination picker of the user's
// other folders. Merging dissolves the source folder into the chosen one — its
// files and subfolders move over (same-named subfolders union) and the source is
// removed.
func (d *Dashboard) MergeFolder(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "merge folders")
	if !ok {
		return
	}
	path := strings.Trim(r.URL.Query().Get("path"), "/")
	if path == "" {
		http.Error(w, "the root folder can't be merged", http.StatusBadRequest)
		return
	}
	folderList, _, _ := d.cachedView(r.Context(), sess)
	src := folderByPath(folderList, path)
	if src == nil {
		http.Error(w, "no such folder", http.StatusNotFound)
		return
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.mergeFolderModal.Execute(w, moveFolderData{
		ID:      src.Identifier,
		Name:    src.Name,
		Path:    path,
		Back:    backOf(r),
		Targets: folderMergeTargets(folderList, path),
	})
}

// MergeFolderApply dissolves a folder (and its whole subtree) into an existing
// destination folder: the source's files land in the destination, each subfolder
// maps to the same-named subfolder under the destination (unioning members where
// one already exists), and the source's events are deleted (NIP-09). Updated and
// new lists publish before the old ones are removed, so nothing briefly vanishes.
// Blobs and private lists are untouched — it's all hash references.
// driveMerge dissolves the srcID folder's contents into dstID: files reparent to
// dst; a subfolder whose name matches a dst child recurses (union), then its
// emptied source is deleted; a subfolder with no name match reparents whole. It
// reads from the loaded tree snapshot (consistent for the pass) and writes as it
// goes. The caller deletes the top-level source folder afterward.
func (d *Dashboard) driveMerge(ctx context.Context, sess *session.Session, tree *drive.Tree, srcID, dstID string, seen map[string]bool) error {
	if seen[srcID] { // guard against a corrupt folder cycle
		return nil
	}
	seen[srcID] = true
	// Skip a file already present in dst by hash, so a merge doesn't create two
	// nodes for one blob (legacy merge dedupes by hash too).
	dstHashes := map[string]bool{}
	for _, c := range tree.ChildFiles(dstID) {
		if c.Node.BlobHash != "" {
			dstHashes[c.Node.BlobHash] = true
		}
	}
	for _, c := range tree.ChildFiles(srcID) {
		if dstHashes[c.Node.BlobHash] {
			_ = d.deleteNode(ctx, sess, c.ID) // dst already has this blob; drop the dup
			continue
		}
		node := c.Node
		node.Parent = dstID
		if err := d.putNode(ctx, sess, c.ID, node); err != nil {
			return err
		}
	}
	dstByName := map[string]string{}
	for _, c := range tree.ChildFolders(dstID) {
		dstByName[c.Node.Name] = c.ID
	}
	for _, c := range tree.ChildFolders(srcID) {
		if existing, ok := dstByName[c.Node.Name]; ok {
			if err := d.driveMerge(ctx, sess, tree, c.ID, existing, seen); err != nil {
				return err
			}
			if err := d.deleteNode(ctx, sess, c.ID); err != nil {
				return err
			}
		} else {
			node := c.Node
			node.Parent = dstID
			if err := d.putNode(ctx, sess, c.ID, node); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Dashboard) MergeFolderApply(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "merge folders")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	id := r.PostFormValue("id")
	to := strings.Trim(r.PostFormValue("to"), "/")
	if to == "" {
		opError(w, "Choose a folder to merge into.")
		return
	}
	ctx := r.Context()

	// Drive-active: dissolve the source folder into the target, unioning same-named
	// subfolders, then delete the emptied source folder node.
	if d.hasDrive(ctx, sess) {
		tree, ok := d.loadDriveTree(ctx, sess)
		if !ok {
			redirectHelm(w, backOf(r))
			return
		}
		src, exists := tree.Get(id)
		if !exists || src.Type != drive.TypeFolder {
			redirectHelm(w, backOf(r))
			return
		}
		dstID := driveFolderIDByPath(tree, to)
		if dstID == drive.Root {
			opError(w, "That destination folder no longer exists.")
			return
		}
		for _, sub := range driveFolderSubtree(tree, id) {
			if sub == dstID {
				opError(w, "You can't merge a folder into itself.")
				return
			}
		}
		if err := d.driveMerge(ctx, sess, tree, id, dstID, map[string]bool{}); err != nil {
			opError(w, "Merge failed: "+err.Error())
			return
		}
		if err := d.deleteNode(ctx, sess, id); err != nil { // remove the emptied source
			opError(w, "Merge failed: "+err.Error())
			return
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
	if src.Path == "" {
		opError(w, "The root folder can't be merged.")
		return
	}
	if folders.FolderAt(folderList, to) == nil {
		opError(w, "That destination folder no longer exists.")
		return
	}
	if to == src.Path || strings.HasPrefix(to+"/", src.Path+"/") {
		opError(w, "You can't merge a folder into itself.")
		return
	}
	if msg := d.mergeSubtree(ctx, sess, folderList, src, to); msg != "" {
		opError(w, msg)
		return
	}
	redirectHelm(w, backOf(r))
}

// mergeSubtree maps src and its whole subtree onto dstPath: each source folder's
// members are unioned into the folder already at the mapped path, or the folder
// is repathed there if none exists; then the source's original events are
// deleted. New/updated lists publish first so nothing briefly vanishes.
func (d *Dashboard) mergeSubtree(ctx context.Context, sess *session.Session, folderList []folders.Folder, src *folders.Folder, dstPath string) string {
	subtree := folders.Subtree(folderList, src.Path)
	type old struct{ id, addr string }
	var olds []old
	for _, f := range subtree {
		tp := folders.MovedPath(src.Path, dstPath, f.Path)
		var ev nostr.Event
		if existing := folders.FolderAt(folderList, tp); existing != nil {
			// Union f's members into the folder already at the target path.
			e, ok := existing.EditEvent(func(tags *nostr.Tags) { addMembers(tags, f) })
			if ok {
				ev = e
			} else {
				// Target is a synthesised (path-only) folder: rebuild it at tp with
				// both its own and f's members.
				ev = folders.NewFolderEvent(tp)
				addMembers(&ev.Tags, *existing)
				addMembers(&ev.Tags, f)
			}
		} else if repathed, ok := folders.RepathEvent(f, tp); ok {
			ev = repathed // no folder there yet: just re-address f
		} else {
			ev = folders.NewFolderEvent(tp) // synthesised source: rebuild at tp
			addMembers(&ev.Tags, f)
		}
		if err := d.publish(ctx, sess, ev); err != nil {
			return "Couldn't apply the merge: " + err.Error()
		}
		if f.Raw != nil {
			olds = append(olds, old{id: f.Identifier, addr: f.Address(sess.Pubkey)})
		}
	}
	for _, o := range olds {
		if err := d.publish(ctx, sess, folders.DeleteEvent(sess.Pubkey, o.id)); err != nil {
			return "Merged, but couldn't clear the old location: " + err.Error()
		}
		d.markFolderDeleted(o.addr)
	}
	d.invalidateCacheFor(sess.Pubkey)
	return ""
}

// addMembers appends every file of f (named hints first, then bare shas) to tags.
// AddMember dedupes by hash, so re-adding an existing member is a no-op and names
// already set are preserved. Shared by merge and repath (synthesised rebuilds).
func addMembers(tags *nostr.Tags, f folders.Folder) {
	for _, file := range f.Files {
		folders.AddMember(tags, file.SHA, file.Name)
	}
	for _, sha := range f.SHAs {
		folders.AddMember(tags, sha, "")
	}
}

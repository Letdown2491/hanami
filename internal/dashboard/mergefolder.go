package dashboard

import (
	"context"
	"net/http"
	"strings"

	"hanami/internal/drive"
	"hanami/internal/folders"
	"hanami/internal/session"
)

// folderMergeTargets lists every folder src may merge INTO: all folders except
// src's own subtree. Unlike move, the current parent IS a valid target (merging
// dissolves src's files into it), and there is no root ("All Files") row, since
// merging into the top level isn't offered.
func folderMergeTargets(fs []folders.Folder, srcPath string) []folderMoveTarget {
	srcPath = strings.Trim(srcPath, "/")
	var out []folderMoveTarget
	for _, row := range folderTreeRows(fs) {
		f := row.Folder
		if f.Path == srcPath || strings.HasPrefix(f.Path, srcPath+"/") {
			continue // into itself or a descendant
		}
		out = append(out, folderMoveTarget{
			Path:  f.Path,
			Label: f.Name,
			PadPx: 9 + row.Depth*18,
		})
	}
	return out
}

// MergeFolder renders the merge-folder modal: a destination picker of the user's
// other folders. Merging dissolves the source folder into the chosen one: its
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
	// nodes for one blob.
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

// MergeFolderApply dissolves a folder (and its whole subtree) into an existing
// destination folder: files reparent to it, same-named subfolders union, and the
// emptied source folder node is deleted.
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

	// Dissolve the source folder into the target, unioning same-named subfolders,
	// then delete the emptied source folder node.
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
	d.redirectHelmFlash(w, r, backOf(r), "Folder merged")
}

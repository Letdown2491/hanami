package dashboard

import (
	"net/http"
	"strings"

	"hanami/internal/drive"
	"hanami/internal/folders"
)

type moveFolderData struct {
	ID      string // identifier of the folder being moved
	Name    string // its display name
	Path    string // its current path
	Back    string
	CanRoot bool // show the "move to All Files (root)" row (false when already top-level)
	Targets []folderMoveTarget
}

type folderMoveTarget struct {
	Path  string // destination parent path posted as "to"
	Label string // leaf folder name (nesting shown by indent)
	PadPx int    // left indent = depth in the tree
}

// parentPath returns a folder path's parent ("" for a top-level folder).
func parentPath(path string) string {
	path = strings.Trim(path, "/")
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[:i]
	}
	return ""
}

// leafSegment returns a folder path's last segment (the folder's own name in the
// path), which stays fixed as the folder moves between parents.
func leafSegment(path string) string {
	path = strings.Trim(path, "/")
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[i+1:]
	}
	return path
}

// folderMoveTargets lists every folder a folder at srcPath may move into: all
// folders except the moved subtree itself (can't move into itself or a
// descendant) and its current parent (that would be a no-op).
func folderMoveTargets(fs []folders.Folder, srcPath string) []folderMoveTarget {
	srcPath = strings.Trim(srcPath, "/")
	parent := parentPath(srcPath)
	var out []folderMoveTarget
	for _, row := range folderTreeRows(fs) {
		f := row.Folder
		if f.Path == srcPath || strings.HasPrefix(f.Path, srcPath+"/") {
			continue // into itself or a descendant
		}
		if f.Path == parent {
			continue // already there
		}
		out = append(out, folderMoveTarget{
			Path:  f.Path,
			Label: f.Name,
			PadPx: 9 + row.Depth*18,
		})
	}
	return out
}

// MoveFolder renders the move-folder modal: a destination picker of the user's
// folders (plus an "All Files" root row), excluding the folder's own subtree and
// its current parent. Moving a folder re-addresses it and every descendant.
func (d *Dashboard) MoveFolder(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "move folders")
	if !ok {
		return
	}
	path := strings.Trim(r.URL.Query().Get("path"), "/")
	if path == "" {
		http.Error(w, "the root folder can't be moved", http.StatusBadRequest)
		return
	}
	folderList, _, _ := d.cachedView(r.Context(), sess)
	src := folderByPath(folderList, path)
	if src == nil {
		http.Error(w, "no such folder", http.StatusNotFound)
		return
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.moveFolderModal.Execute(w, moveFolderData{
		ID:      src.Identifier,
		Name:    src.Name,
		Path:    path,
		Back:    backOf(r),
		CanRoot: parentPath(path) != "",
		Targets: folderMoveTargets(folderList, path),
	})
}

// MoveFolderApply relocates a folder (and its whole subtree) under a new parent.
// Folder identity is path-encoded in the d-tag, so each affected folder event is
// republished at its new address and the old address is deleted (NIP-09), exactly
// as a folder delete does. New addresses are published before the old ones are
// deleted, so the folder never briefly disappears. Blobs and private lists are
// untouched.
func (d *Dashboard) MoveFolderApply(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "move folders")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	id := r.PostFormValue("id")
	to := strings.Trim(r.PostFormValue("to"), "/") // destination parent ("" = root)
	ctx := r.Context()

	// Move is a single node edit (set the folder's parent), and the whole subtree
	// follows because children reference the id, not a path.
	if tree, ok := d.loadDriveTree(ctx, sess); ok {
		node, exists := tree.Get(id)
		if !exists || node.Type != drive.TypeFolder {
			redirectHelm(w, backOf(r))
			return
		}
		parentID, found := driveFolderByPath(tree, to)
		if to != "" && !found {
			opError(w, "That destination folder no longer exists.")
			return
		}
		for _, sub := range driveFolderSubtree(tree, id) {
			if sub == parentID {
				opError(w, "You can't move a folder into itself.")
				return
			}
		}
		node.Parent = parentID
		if err := d.putNode(ctx, sess, id, node); err != nil {
			opError(w, "Move failed: "+err.Error())
			return
		}
	}
	d.invalidateCacheFor(sess.Pubkey)
	d.redirectHelmFlash(w, r, backOf(r), "Folder moved")
}

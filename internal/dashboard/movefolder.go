package dashboard

import (
	"net/http"
	"strings"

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
	for _, f := range fs {
		if f.Path == "" {
			continue // root is the dedicated "All Files" row
		}
		if f.Path == srcPath || strings.HasPrefix(f.Path, srcPath+"/") {
			continue // into itself or a descendant
		}
		if f.Path == parent {
			continue // already there
		}
		out = append(out, folderMoveTarget{
			Path:  f.Path,
			Label: f.Name,
			PadPx: 9 + folderDepth(f.Path)*18,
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
	id := r.PostFormValue("id")
	to := strings.Trim(r.PostFormValue("to"), "/") // destination parent ("" = root)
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
	if src.Path == "" {
		opError(w, "The root folder can't be moved.")
		return
	}
	// Destination must be the root or an existing folder, and never inside the
	// subtree being moved (that would orphan it or loop the tree).
	if to != "" && folders.FolderAt(folderList, to) == nil {
		opError(w, "That destination folder no longer exists.")
		return
	}
	if to == src.Path || strings.HasPrefix(to+"/", src.Path+"/") {
		opError(w, "You can't move a folder into itself.")
		return
	}

	leaf := leafSegment(src.Path)
	newBase := leaf
	if to != "" {
		newBase = to + "/" + leaf
	}
	if newBase == src.Path {
		opError(w, "“"+src.Name+"” is already here.")
		return
	}
	if folders.FolderAt(folderList, newBase) != nil {
		opError(w, "A folder named “"+leaf+"” already exists there.")
		return
	}
	// A move re-addresses the whole subtree, so a DESCENDANT's new path could also
	// land on a pre-existing (possibly sparse/nested) folder outside the subtree;
	// re-addressing over it would silently overwrite that folder's members. Reject
	// the whole move if any descendant collides. (newBase itself is checked above.)
	subtree := folders.Subtree(folderList, src.Path)
	for _, f := range subtree {
		if f.Path == src.Path {
			continue
		}
		if np := folders.MovedPath(src.Path, newBase, f.Path); folders.FolderAt(folderList, np) != nil {
			opError(w, "That move would overwrite an existing “"+np+"” folder.")
			return
		}
	}

	// Publish every subtree folder at its new address first, collecting the old
	// addresses to delete only once the new ones are safely out.
	type old struct{ id, addr string }
	var olds []old
	for _, f := range subtree {
		np := folders.MovedPath(src.Path, newBase, f.Path)
		ev, ok := folders.RepathEvent(f, np)
		if !ok {
			// Synthesised folder (no source event): rebuild it at the new path with
			// its members. There is no old address to delete for these.
			ev = folders.NewFolderEvent(np)
			for _, file := range f.Files {
				folders.AddMember(&ev.Tags, file.SHA, file.Name)
			}
			for _, sha := range f.SHAs {
				folders.AddMember(&ev.Tags, sha, "")
			}
		} else {
			olds = append(olds, old{id: f.Identifier, addr: f.Address(sess.Pubkey)})
		}
		if err := d.publish(ctx, sess, ev); err != nil {
			opError(w, "Couldn't move the folder: "+err.Error())
			return
		}
	}
	for _, o := range olds {
		if err := d.publish(ctx, sess, folders.DeleteEvent(sess.Pubkey, o.id)); err != nil {
			opError(w, "Moved the folder, but couldn't clear its old location: "+err.Error())
			return
		}
		d.markFolderDeleted(o.addr)
	}
	d.invalidateCacheFor(sess.Pubkey)
	redirectHelm(w, backOf(r))
}

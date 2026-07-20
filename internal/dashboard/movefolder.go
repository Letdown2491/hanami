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
	if d.refuseWhenImporting(w, sess) {
		return
	}
	id := r.PostFormValue("id")
	to := strings.Trim(r.PostFormValue("to"), "/") // destination parent ("" = root)
	ctx := r.Context()

	// Drive-active: move is a single node edit (set the folder's parent), and the
	// whole subtree follows because children reference the id, not a path.
	if d.hasDrive(ctx, sess) {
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
	if msg := d.repathSubtree(ctx, sess, folderList, src, newBase, ""); msg != "" {
		opError(w, msg)
		return
	}
	redirectHelm(w, backOf(r))
}

// repathSubtree re-addresses src and its whole subtree to newBase: it publishes
// every affected folder event at its new path first, then deletes the old
// addresses (NIP-09), so the folder never briefly disappears. It's the shared
// core of move and rename. Callers must have already checked that newBase differs
// from src.Path and that newBase itself is free; this guards only DESCENDANT
// collisions (a descendant's new path could still land on a pre-existing folder
// outside the subtree, silently overwriting it). rootNewName, when non-empty,
// renames the subtree root's display name to it (a rename); "" leaves every name
// as-is (a move). Returns a user-facing message on failure, "" on success.
func (d *Dashboard) repathSubtree(ctx context.Context, sess *session.Session, folderList []folders.Folder, src *folders.Folder, newBase, rootNewName string) string {
	subtree := folders.Subtree(folderList, src.Path)
	for _, f := range subtree {
		if f.Path == src.Path {
			continue
		}
		if np := folders.MovedPath(src.Path, newBase, f.Path); folders.FolderAt(folderList, np) != nil {
			return "That change would overwrite an existing “" + np + "” folder."
		}
	}

	// Publish every subtree folder at its new address first, collecting the old
	// addresses to delete only once the new ones are safely out.
	type old struct{ id, addr string }
	var olds []old
	for _, f := range subtree {
		np := folders.MovedPath(src.Path, newBase, f.Path)
		var (
			ev nostr.Event
			ok bool
		)
		if rootNewName != "" && f.Path == src.Path {
			ev, ok = folders.RenameEvent(f, np, rootNewName)
		} else {
			ev, ok = folders.RepathEvent(f, np)
		}
		if !ok {
			// Synthesised folder (no source event): rebuild it at the new path with
			// its members. NewFolderEvent's name is deriveName(np), which for the
			// renamed root is exactly rootNewName. There is no old address to delete.
			ev = folders.NewFolderEvent(np)
			addMembers(&ev.Tags, f)
		} else {
			olds = append(olds, old{id: f.Identifier, addr: f.Address(sess.Pubkey)})
		}
		if err := d.publish(ctx, sess, ev); err != nil {
			return "Couldn't apply the change: " + err.Error()
		}
	}
	for _, o := range olds {
		if err := d.publish(ctx, sess, folders.DeleteEvent(sess.Pubkey, o.id)); err != nil {
			return "Applied the change, but couldn't clear the old location: " + err.Error()
		}
		d.markFolderDeleted(o.addr)
	}
	d.invalidateCacheFor(sess.Pubkey)
	return ""
}

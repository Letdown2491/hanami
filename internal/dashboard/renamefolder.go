package dashboard

import (
	"net/http"
	"strings"

	"hanami/internal/drive"
	"hanami/internal/folders"
)

type renameFolderData struct {
	ID   string // folder d-tag identifier
	Name string // current display name (prefilled)
	Path string // current path
	Back string
}

// RenameFolder renders the rename-folder modal: a text field prefilled with the
// folder's current name.
func (d *Dashboard) RenameFolder(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "rename folders")
	if !ok {
		return
	}
	path := strings.Trim(r.URL.Query().Get("path"), "/")
	if path == "" {
		http.Error(w, "the root folder can't be renamed", http.StatusBadRequest)
		return
	}
	folderList, _, _ := d.cachedView(r.Context(), sess)
	src := folderByPath(folderList, path)
	if src == nil {
		http.Error(w, "no such folder", http.StatusNotFound)
		return
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.renameFolderModal.Execute(w, renameFolderData{
		ID:   src.Identifier,
		Name: src.Name,
		Path: path,
		Back: backOf(r),
	})
}

// RenameFolderApply renames a folder by re-addressing it (and its whole subtree)
// under a new leaf, keeping path and display name in sync. Renaming "Music/Rock"
// to "Jazz" makes it "Music/Jazz" (same parent, new leaf); the subtree follows.
func (d *Dashboard) RenameFolderApply(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "rename folders")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	id := r.PostFormValue("id")
	newName := strings.TrimSpace(r.PostFormValue("name"))
	switch {
	case newName == "":
		opError(w, "Please enter a folder name.")
		return
	case strings.ContainsAny(newName, `/\`):
		opError(w, "A folder name can't contain slashes.")
		return
	case strings.ContainsFunc(newName, func(r rune) bool { return r < 0x20 }):
		opError(w, "That folder name isn't valid.")
		return
	case len([]rune(newName)) > 100:
		opError(w, "That folder name is too long.")
		return
	}
	ctx := r.Context()

	// Drive-active: rename is a single node edit (id-based, so no subtree repath).
	if d.hasDrive(ctx, sess) {
		if tree, ok := d.loadDriveTree(ctx, sess); ok {
			node, exists := tree.Get(id)
			if !exists || node.Type != drive.TypeFolder {
				redirectHelm(w, backOf(r))
				return
			}
			for _, c := range tree.ChildFolders(node.Parent) {
				if c.ID != id && c.Node.Name == newName {
					opError(w, "A folder named “"+newName+"” already exists here.")
					return
				}
			}
			node.Name = newName
			if err := d.putNode(ctx, sess, id, node); err != nil {
				opError(w, "Rename failed: "+err.Error())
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
		opError(w, "The root folder can't be renamed.")
		return
	}
	parent := parentPath(src.Path)
	newBase := newName
	if parent != "" {
		newBase = parent + "/" + newName
	}
	if newBase == src.Path {
		redirectHelm(w, backOf(r)) // name unchanged
		return
	}
	if folders.FolderAt(folderList, newBase) != nil {
		opError(w, "A folder named “"+newName+"” already exists here.")
		return
	}
	if msg := d.repathSubtree(ctx, sess, folderList, src, newBase, newName); msg != "" {
		opError(w, msg)
		return
	}
	redirectHelm(w, backOf(r))
}

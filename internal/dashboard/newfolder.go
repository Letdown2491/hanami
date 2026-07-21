package dashboard

import (
	"net/http"
	"strings"

	"hanami/internal/drive"
	"hanami/internal/folders"
)

type newFolderData struct {
	Parent      string // parent folder path ("" = Home / top level)
	ParentLabel string
	Back        string
	Shas        []string // set when creating a folder to move file(s) into (one step)
	From        string   // those files' current folder, so they also leave it
}

// NewFolder renders the create-folder modal. The folder is created under the
// current location (or a folder's "New subfolder…"). When sha(s) are present the
// modal creates the folder and files those blobs into it in one step, the move
// modals' inline "＋ New folder" (one sha from single-file move, many gathered by
// h-include from a batch selection).
func (d *Dashboard) NewFolder(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.requireSigner(w, r, "create folders"); !ok {
		return
	}
	parent := strings.Trim(r.URL.Query().Get("path"), "/")
	label := "Home"
	if parent != "" {
		label = parent
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.newFolder.Execute(w, newFolderData{
		Parent:      parent,
		ParentLabel: label,
		Back:        backOf(r),
		Shas:        cleanShaList(r.URL.Query()["sha"]),
		From:        strings.Trim(r.URL.Query().Get("from"), "/"),
	})
}

// NewFolderApply creates a drive folder node under parent/name and opens the new folder.
func (d *Dashboard) NewFolderApply(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "create folders")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	parent := strings.Trim(r.PostFormValue("path"), "/")
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" {
		opError(w, "Give the folder a name.")
		return
	}
	if strings.ContainsAny(name, "/\\") {
		opError(w, "Folder names can't contain slashes, create nested folders with “New subfolder…”.")
		return
	}
	child := name
	if parent != "" {
		child = parent + "/" + name
	}
	ctx := r.Context()
	folderList, _, _ := d.cachedView(ctx, sess)
	if folders.FolderAt(folderList, child) != nil {
		opError(w, "A folder named “"+name+"” already exists here.")
		return
	}
	shas := cleanShaList(r.PostForm["sha"])

	// Create a folder node under the resolved parent, and re-parent any riding-along
	// files (the move modals' inline "＋ New folder") to it.
	tree, _ := d.loadDriveTree(ctx, sess)
	parentID := drive.Root
	if tree != nil {
		pid, found := driveFolderByPath(tree, parent)
		if parent != "" && !found {
			opError(w, "That folder no longer exists, reload and try again.")
			return
		}
		parentID = pid
	}
	newID, err := d.createNode(ctx, sess, drive.Node{Type: drive.TypeFolder, Name: name, Parent: parentID})
	if err != nil {
		opError(w, "Couldn't create the folder: "+err.Error())
		return
	}
	if len(shas) > 0 && tree != nil {
		byHash := map[string]string{}
		for id, n := range tree.Nodes() {
			if n.Type == drive.TypeFile && n.BlobHash != "" {
				byHash[n.BlobHash] = id
			}
		}
		for _, sha := range shas {
			if fid, ok := byHash[sha]; ok {
				node, _ := tree.Get(fid)
				node.Parent = newID
				_ = d.putNode(ctx, sess, fid, node)
			}
		}
		d.invalidateCacheFor(sess.Pubkey)
		redirectHelm(w, backOf(r))
		return
	}
	redirectHelm(w, viewHref("icons", child, "", "", ""))
}

// DeleteFolder removes a folder and every descendant via NIP-09 (kind 5),
// suppressing them locally at once. Blobs are untouched, only the folder lists.
func (d *Dashboard) DeleteFolder(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "delete folders")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	id := r.PostFormValue("id")
	ctx := r.Context()
	// The id is a drive node id. Delete the folder node and its descendant folders;
	// child files become orphans (shown at root), so your files are not deleted.
	if tree, ok := d.loadDriveTree(ctx, sess); ok {
		if _, exists := tree.Get(id); exists {
			// Delete children before parents (reverse of driveFolderSubtree's root-first
			// order), so a mid-delete failure leaves a still root-connected, retryable
			// tree instead of stranding child folders under a deleted parent.
			subtree := driveFolderSubtree(tree, id)
			for i := len(subtree) - 1; i >= 0; i-- {
				if err := d.deleteNode(ctx, sess, subtree[i]); err != nil {
					opError(w, "Couldn't delete the folder: "+err.Error())
					return
				}
			}
		}
	}
	d.invalidateCacheFor(sess.Pubkey)
	redirectHelm(w, backOf(r))
}

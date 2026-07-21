package dashboard

import (
	"net/http"
	"strings"

	"github.com/nbd-wtf/go-nostr"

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

// NewFolderApply publishes a fresh bloom-folder event for parent/name and opens
// the new folder.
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

	// Drive-active: create a folder node under the resolved parent, and re-parent
	// any riding-along files (the move modals' inline "＋ New folder") to it.
	if d.hasDrive(ctx, sess) {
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
		return
	}

	// If file(s) are riding along (the move modals' inline "＋ New folder"), add
	// them as members of the new folder in the same event, no re-fetch, no race.
	ev := folders.NewFolderEvent(child)
	moveInto := len(shas) > 0
	if moveInto {
		names := folders.BuildNameMap(folderList)
		for _, sha := range shas {
			folders.AddMember(&ev.Tags, sha, names[sha])
		}
	}
	if err := d.publish(ctx, sess, ev); err != nil {
		opError(w, "Couldn't create the folder: "+err.Error())
		return
	}

	if moveInto {
		// Remove the files from their old folder, then return to the view they
		// came from.
		if from := strings.Trim(r.PostFormValue("from"), "/"); from != "" {
			if src := folderByPath(folderList, from); src != nil {
				if e2, ok := src.EditEvent(func(tags *nostr.Tags) {
					for _, sha := range shas {
						folders.RemoveMember(tags, sha)
					}
				}); ok {
					if err := d.publish(ctx, sess, e2); err != nil {
						opError(w, "Created the folder and filed your files in, but couldn't remove them from the old one: "+err.Error())
						return
					}
				}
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
	// Drive-active: the id is a drive node id. Delete the folder node and its
	// descendant folders; child files become orphans (shown at root), matching the
	// legacy "your files are not deleted".
	if d.hasDrive(ctx, sess) {
		if tree, ok := d.loadDriveTree(ctx, sess); ok {
			if _, exists := tree.Get(id); exists {
				// Delete children before parents (reverse of driveFolderSubtree's
				// root-first order), so a mid-delete failure leaves a still
				// root-connected, retryable tree instead of stranding child folders
				// under a deleted parent.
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
		return
	}
	if !strings.HasPrefix(id, folders.FolderPrefix) {
		http.Error(w, "bad folder id", http.StatusBadRequest)
		return
	}
	folderList, _, _ := d.cachedView(ctx, sess)
	target := folderByID(folderList, id)
	if target == nil {
		redirectHelm(w, backOf(r)) // already gone
		return
	}
	// Delete the folder and its whole subtree.
	victims := folders.Subtree(folderList, target.Path)
	if len(victims) == 0 {
		victims = []folders.Folder{*target}
	}
	for _, f := range victims {
		if err := d.publish(ctx, sess, folders.DeleteEvent(sess.Pubkey, f.Identifier)); err != nil {
			opError(w, "Couldn't delete the folder: "+err.Error())
			return
		}
		d.markFolderDeleted(f.Address(sess.Pubkey))
	}
	d.invalidateCacheFor(sess.Pubkey)
	redirectHelm(w, backOf(r))
}

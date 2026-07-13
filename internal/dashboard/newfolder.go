package dashboard

import (
	"net/http"
	"strings"

	"hanami/internal/folders"
)

type newFolderData struct {
	Parent      string // parent folder path ("" = Home / top level)
	ParentLabel string
	Back        string
}

// NewFolder renders the create-folder modal. The folder is created under the
// current location (or a folder's "New subfolder…").
func (d *Dashboard) NewFolder(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.requireSigner(w, "create folders"); !ok {
		return
	}
	parent := strings.Trim(r.URL.Query().Get("path"), "/")
	label := "Home"
	if parent != "" {
		label = parent
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.newFolder.Execute(w, newFolderData{Parent: parent, ParentLabel: label, Back: backOf(r)})
}

// NewFolderApply publishes a fresh bloom-folder event for parent/name and opens
// the new folder.
func (d *Dashboard) NewFolderApply(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, "create folders")
	if !ok {
		return
	}
	parent := strings.Trim(r.PostFormValue("path"), "/")
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" {
		opError(w, "Give the folder a name.")
		return
	}
	if strings.ContainsAny(name, "/\\") {
		opError(w, "Folder names can't contain slashes — create nested folders with “New subfolder…”.")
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
	if err := d.publish(ctx, sess, folders.NewFolderEvent(child)); err != nil {
		opError(w, "Couldn't create the folder: "+err.Error())
		return
	}
	redirectHelm(w, viewHref("icons", child, "", "", ""))
}

// DeleteFolder removes a folder and every descendant via NIP-09 (kind 5),
// suppressing them locally at once. Blobs are untouched — only the folder lists.
func (d *Dashboard) DeleteFolder(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, "delete folders")
	if !ok {
		return
	}
	id := r.PostFormValue("id")
	if !strings.HasPrefix(id, folders.FolderPrefix) {
		http.Error(w, "bad folder id", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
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
	d.invalidateCache()
	redirectHelm(w, backOf(r))
}

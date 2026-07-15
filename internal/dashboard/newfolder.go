package dashboard

import (
	"net/http"
	"strings"

	"github.com/nbd-wtf/go-nostr"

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

	// If file(s) are riding along (the move modals' inline "＋ New folder"), add
	// them as members of the new folder in the same event, no re-fetch, no race.
	ev := folders.NewFolderEvent(child)
	shas := cleanShaList(r.PostForm["sha"])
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
	d.invalidateCacheFor(sess.Pubkey)
	redirectHelm(w, backOf(r))
}

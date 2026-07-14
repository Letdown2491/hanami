package dashboard

import (
	"net/http"
	"strings"
)

// uploadFolderOpt is one entry in the "File into…" dropdown.
type uploadFolderOpt struct {
	ID       string
	Label    string
	Selected bool
}

type uploadModalData struct {
	Targets    []uploadOpt
	Folders    []uploadFolderOpt
	CanEncrypt bool // a signer is present, so private (encrypted) upload is possible
	Back       string
}

// UploadModal renders the upload dialog: pick a file, name it, choose public or
// private, select destination servers, and optionally file it into a folder. It
// replaces the old cramped dropdown. Pure hypermedia, it posts to /app/upload
// like before, just with more options.
func (d *Dashboard) UploadModal(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	// The folder to preselect: the one the current view is inside.
	curPath := strings.Trim(r.URL.Query().Get("path"), "/")
	folderList, _, _ := d.cachedView(r.Context(), sess)
	var fopts []uploadFolderOpt
	for _, f := range folderList {
		if f.Path == "" {
			continue // the root pseudo-folder isn't a filing target
		}
		fopts = append(fopts, uploadFolderOpt{ID: f.Identifier, Label: folderLabel(f), Selected: f.Path == curPath})
	}

	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.uploadModal.Execute(w, uploadModalData{
		Targets:    uploadOptsFor(d, sess, r),
		Folders:    fopts,
		CanEncrypt: sess.CanUpload(),
		Back:       backOf(r),
	})
}

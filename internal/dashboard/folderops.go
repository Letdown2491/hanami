package dashboard

import (
	"fmt"
	"html/template"
	"net/http"
	"strings"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/folders"
)

// opError renders a small modal error card (HTTP 200 so helm swaps it into
// #modal, keeping the dialog open with the message rather than failing silently).
func opError(w http.ResponseWriter, msg string) {
	w.Header().Set("content-type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>`+
		`<div class="modal-card modal-sm" role="dialog" aria-modal="true">`+
		`<a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>`+
		`<h2 class="modal-title">Couldn't complete that</h2>`+
		`<div class="modal-note">%s</div>`+
		`<div class="modal-actions"><a class="btn-go" href="/blank" h-get h-target="#modal" h-swap="inner">Close</a></div></div>`,
		template.HTMLEscapeString(msg))
}

// containingFolders returns the folders that currently hold sha.
func containingFolders(fs []folders.Folder, sha string) []folders.Folder {
	sha = strings.ToLower(sha)
	var out []folders.Folder
	for _, f := range fs {
		if f.HasFile(sha) {
			out = append(out, f)
		}
	}
	return out
}

// folderByID finds a folder by its raw d-tag identifier.
func folderByID(fs []folders.Folder, id string) *folders.Folder {
	for i := range fs {
		if fs[i].Identifier == id {
			return &fs[i]
		}
	}
	return nil
}

type renameData struct {
	Sha     string
	Name    string
	Current string
	Back    string
	Private bool
}

// Rename renders the rename modal: an editable name for any file. The name lives
// on the file's own reference event (kind:30065 public / kind:30064 private, per
// docs/private-files.md), so renaming works whether or not the file is in a
// folder, and is always a Nostr metadata edit — never a re-upload.
func (d *Dashboard) Rename(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, "rename")
	if !ok {
		return
	}
	sha := strings.ToLower(r.URL.Query().Get("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	folderList, priv, _ := d.cachedView(ctx, sess)
	cur := d.nameMap(ctx, sess, folderList)[sha]
	private := false
	for _, e := range priv.Entries {
		if e.SHA256 == sha {
			private = true
			if cur == "" {
				cur = e.Name
			}
			break
		}
	}

	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.renameModal.Execute(w, renameData{
		Sha:     sha,
		Name:    orShort(cur, sha),
		Current: cur,
		Back:    backOf(r),
		Private: private,
	})
}

// RenameApply writes the new name onto the file's own reference event. For a
// private file it re-encrypts the name into its kind:30064 event; for a public
// file it replaces the kind:30065 event (the canonical name) and keeps any
// folder-hint names in sync as the legacy fallback. Works for loose files.
func (d *Dashboard) RenameApply(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, "rename")
	if !ok {
		return
	}
	sha := strings.ToLower(r.PostFormValue("sha"))
	name := strings.TrimSpace(r.PostFormValue("name"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	if name == "" {
		opError(w, "Give the file a name.")
		return
	}
	ctx := r.Context()
	folderList, priv, lib := d.cachedView(ctx, sess)

	// Private file: re-encrypt the new name into its kind:30064 event.
	for _, e := range priv.Entries {
		if e.SHA256 == sha {
			e.Name, e.Alt = name, name
			if err := d.publishFileEvent(ctx, sess, e); err != nil {
				opError(w, "Rename failed: "+err.Error())
				return
			}
			d.invalidateCache()
			redirectHelm(w, backOf(r))
			return
		}
	}

	// Public file: the kind:30065 event is the canonical name. Carry over its
	// existing metadata (or synthesize from the library placement) and rename.
	meta := d.publicMeta(ctx, sess)[sha]
	meta.SHA256, meta.Name, meta.Alt = sha, name, name
	if meta.Type == "" || meta.Size == nil || len(meta.Servers) == 0 {
		for i := range lib.Items {
			if lib.Items[i].SHA256 != sha {
				continue
			}
			it := lib.Items[i]
			if meta.Type == "" {
				meta.Type = it.Type
			}
			if meta.Size == nil {
				sz := it.Size
				meta.Size = &sz
			}
			if len(meta.Servers) == 0 {
				meta.Servers = append([]string{}, it.Servers...)
				if it.Local {
					meta.Servers = append([]string{d.cfg.ServiceURL}, meta.Servers...)
				}
			}
			break
		}
	}
	if err := d.publishPublicMeta(ctx, sess, meta); err != nil {
		opError(w, "Rename failed: "+err.Error())
		return
	}
	// Keep folder-hint names in sync (the fallback other clients still read).
	for _, f := range containingFolders(folderList, sha) {
		if ev, ok := f.EditEvent(func(tags *nostr.Tags) { folders.SetName(tags, sha, name) }); ok {
			_ = d.publish(ctx, sess, ev)
		}
	}
	d.invalidateCache()
	redirectHelm(w, backOf(r))
}

type moveData struct {
	Sha     string
	Name    string
	Back    string
	From    string // current folder path ("" = All Files / none)
	Targets []moveTarget
}

type moveTarget struct {
	ID    string
	Label string
	Here  bool // the file is already in this folder
}

// Move renders the move modal: a list of the user's folders to file the blob
// into. Moving is add-to-target (+ remove-from-source), all as folder-list edits.
func (d *Dashboard) Move(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, "move files")
	if !ok {
		return
	}
	sha := strings.ToLower(r.URL.Query().Get("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	from := strings.Trim(r.URL.Query().Get("path"), "/")
	folderList, _, _ := d.cachedView(r.Context(), sess)

	var targets []moveTarget
	for _, f := range folderList {
		targets = append(targets, moveTarget{ID: f.Identifier, Label: folderLabel(f), Here: f.HasFile(sha)})
	}

	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.moveModal.Execute(w, moveData{
		Sha:     sha,
		Name:    orShort(folders.BuildNameMap(folderList)[sha], sha),
		Back:    backOf(r),
		From:    from,
		Targets: targets,
	})
}

// MoveApply adds the blob to the target folder, removes it from the source
// folder (when the move originated inside one), republishes both, and refreshes.
func (d *Dashboard) MoveApply(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, "move files")
	if !ok {
		return
	}
	sha := strings.ToLower(r.PostFormValue("sha"))
	to := r.PostFormValue("to") // target folder identifier ("" = remove only)
	from := strings.Trim(r.PostFormValue("path"), "/")
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	folderList, _, _ := d.cachedView(ctx, sess)

	// Carry the file's existing display name to the destination.
	name := folders.BuildNameMap(folderList)[sha]

	// Add to the target folder (unless "to" is empty: a plain remove-from-source).
	if to != "" {
		target := folderByID(folderList, to)
		if target == nil {
			opError(w, "That folder no longer exists.")
			return
		}
		if !target.HasFile(sha) {
			ev, ok := target.EditEvent(func(tags *nostr.Tags) { folders.AddMember(tags, sha, name) })
			if !ok {
				opError(w, "Couldn't edit that folder — its source event is missing. Try reloading.")
				return
			}
			if err := d.publish(ctx, sess, ev); err != nil {
				opError(w, "Move failed: "+err.Error())
				return
			}
		}
	}

	// Remove from the source folder when the move started inside one that isn't
	// the target.
	if from != "" {
		if src := folderByPath(folderList, from); src != nil && src.Identifier != to && src.HasFile(sha) {
			ev, ok := src.EditEvent(func(tags *nostr.Tags) { folders.RemoveMember(tags, sha) })
			if !ok {
				opError(w, "Moved into the folder, but its old folder's source event is missing.")
				return
			}
			if err := d.publish(ctx, sess, ev); err != nil {
				opError(w, "Moved into the folder, but couldn't remove it from the old one: "+err.Error())
				return
			}
		}
	}

	redirectHelm(w, backOf(r))
}

func folderByPath(fs []folders.Folder, path string) *folders.Folder {
	return folders.FolderAt(fs, path)
}

func folderLabel(f folders.Folder) string {
	if f.Path == "" {
		return f.Name + " (Home)"
	}
	return f.Path
}

func orShort(name, sha string) string {
	if strings.TrimSpace(name) != "" {
		return name
	}
	return short(sha)
}

// backOf resolves the return URL from a request (query on GET, form on POST),
// defaulting to the dashboard root.
func backOf(r *http.Request) string {
	b := r.URL.Query().Get("back")
	if b == "" {
		b = r.PostFormValue("back")
	}
	if b == "" || !strings.HasPrefix(b, "/") || strings.HasPrefix(b, "//") {
		return "/"
	}
	return b
}

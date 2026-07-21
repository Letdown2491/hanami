package dashboard

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"hanami/internal/drive"
	"hanami/internal/library"
	"hanami/internal/session"
)

// afterUnindexedAction resolves the return URL after an action that may have pulled
// the last blob out of the Unindexed view (adopt, or an adopt-then-act move/rename).
// When the caller came from Unindexed and nothing unindexed remains, it lands them in
// All Files rather than the now-empty view; otherwise it returns backOf(r) unchanged.
// Callers must invalidate the cache first, so the unindexed count is fresh.
func (d *Dashboard) afterUnindexedAction(ctx context.Context, sess *session.Session, r *http.Request) string {
	back := backOf(r)
	if u, err := url.Parse(back); err == nil && u.Query().Get("kind") == unindexedKind {
		if len(d.unindexedOf(ctx, sess)) == 0 {
			return "/" // the view they came from is now empty
		}
	}
	return back
}

// unindexedItem finds a blob in the user's Unindexed set (on your servers, no drive
// node) by sha, or nil.
func (d *Dashboard) unindexedItem(ctx context.Context, sess *session.Session, sha string) *library.Item {
	for _, it := range d.unindexedOf(ctx, sess) {
		if it.SHA256 == sha {
			cp := it
			return &cp
		}
	}
	return nil
}

// adoptBlob mints a public drive node for an unindexed blob (one on your servers with
// no drive node), pulling it into your library. It SKIPS application/octet-stream:
// that's the shape of private ciphertext, which must be imported with its key via the
// Bloom Migration, not silently made public. Returns ("", false) when skipped or the
// blob isn't (or is no longer) unindexed. name "" leaves it unnamed; parent "" = Root.
func (d *Dashboard) adoptBlob(ctx context.Context, sess *session.Session, sha, name, parent string) (string, bool) {
	if parent == "" {
		parent = drive.Root
	}
	it := d.unindexedItem(ctx, sess, sha)
	if it == nil || it.Type == "application/octet-stream" {
		return "", false
	}
	id, err := d.createNode(ctx, sess, drive.Node{
		Type: drive.TypeFile, Name: name, Parent: parent, Public: true,
		BlobHash: it.SHA256, Size: it.Size, MIME: it.Type, Servers: it.Servers, UploadedAt: it.Uploaded,
	})
	if err != nil {
		return "", false
	}
	return id, true
}

// AdoptUnindexed adds one or more unindexed blobs to the drive as public file nodes
// (the "Add to drive" action + its bulk form), then reloads the view.
func (d *Dashboard) AdoptUnindexed(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "add files to your drive")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	ctx := r.Context()
	if !d.hasDrive(ctx, sess) {
		http.Error(w, "the drive isn't enabled", http.StatusBadRequest)
		return
	}
	_ = r.ParseMultipartForm(bulkMaxForm)
	shas := cleanShaList(r.PostForm["sha"])
	if len(shas) == 0 {
		if s := strings.ToLower(r.PostFormValue("sha")); isSHA256(s) {
			shas = []string{s}
		}
	}
	for _, sha := range shas {
		d.adoptBlob(ctx, sess, sha, "", drive.Root)
	}
	d.invalidateCacheFor(sess.Pubkey)
	// Reload the current view: the adopted blobs leave Unindexed for the library. If
	// that emptied Unindexed, land the user in All Files rather than a bare view.
	back := d.afterUnindexedAction(ctx, sess, r)
	if r.Header.Get("H-Request") == "true" {
		redirectHelm(w, back)
		return
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

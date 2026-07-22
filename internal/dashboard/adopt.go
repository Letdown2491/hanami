package dashboard

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"hanami/internal/drive"
	"hanami/internal/library"
	"hanami/internal/session"
)

// landAfterUnindexed picks the return URL after an action on the Unindexed view. When
// the caller came from Unindexed and no unindexed blobs remain, it lands the user in
// All Files rather than the now-empty view; otherwise backOf(r). remaining is the
// caller's own count of unindexed blobs left, computed from data already in hand, so
// this adds no fresh hydrate on the request path.
func landAfterUnindexed(r *http.Request, remaining int) string {
	back := backOf(r)
	if remaining <= 0 {
		if u, err := url.Parse(back); err == nil && u.Query().Get("kind") == unindexedKind {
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

// adoptItem mints a public drive node for an already-resolved unindexed blob, pulling
// it into your library. It SKIPS application/octet-stream: that's the shape of private
// ciphertext, which must be imported with its key via the Bloom Migration, not silently
// made public. Returns ("", false) when skipped or on error. name "" leaves it unnamed;
// parent "" = Root. Bulk callers snapshot the unindexed set once and call this per item,
// so each mint doesn't re-resolve (and re-hydrate) the whole set.
func (d *Dashboard) adoptItem(ctx context.Context, sess *session.Session, it library.Item, name, parent string) (string, bool) {
	if parent == "" {
		parent = drive.Root
	}
	if it.Type == "application/octet-stream" {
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

// adoptUnindexedInto adopts a single unindexed blob (by sha) into parent with an
// optional name, for the adopt-then-act move/rename paths. It reads the unindexed set
// ONCE (warm, before the adopt publishes and invalidates it) and returns how many
// unindexed blobs remain afterward (for the redirect) plus a user-facing message when
// the blob is private ciphertext (application/octet-stream) that can't be made public.
func (d *Dashboard) adoptUnindexedInto(ctx context.Context, sess *session.Session, sha, name, parent string) (remaining int, msg string) {
	unindexed := d.unindexedOf(ctx, sess)
	remaining = len(unindexed)
	for i := range unindexed {
		if unindexed[i].SHA256 != sha {
			continue
		}
		if unindexed[i].Type == "application/octet-stream" {
			return remaining, "This looks like a private file. Import it with its key from the Bloom Migration first."
		}
		if _, done := d.adoptItem(ctx, sess, unindexed[i], name, parent); done {
			remaining--
		}
		break
	}
	return remaining, ""
}

// AdoptUnindexed adds one or more unindexed blobs to the drive as public file nodes
// (the "Add to drive" action + its bulk form), then reloads the view.
func (d *Dashboard) AdoptUnindexed(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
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
	// Snapshot the unindexed set ONCE. Each adopt publishes, which invalidates the view
	// cache, so resolving per-sha inside the loop would cold-re-hydrate the whole view
	// on every iteration (N blobs would cost N relay round-trips).
	index := map[string]library.Item{}
	for _, it := range d.unindexedOf(ctx, sess) {
		index[it.SHA256] = it
	}
	adopted := 0
	for _, sha := range shas {
		if it, ok := index[sha]; ok {
			if _, done := d.adoptItem(ctx, sess, it, "", drive.Root); done {
				adopted++
			}
		}
	}
	d.invalidateCacheFor(sess.Pubkey)
	// Confirm the result (DB4): adopt used to redirect silently, so "Add to drive" on
	// a private-ciphertext blob (which is skipped) looked like it did nothing.
	skipped := len(shas) - adopted
	switch {
	case adopted > 0 && skipped > 0:
		d.setFlash(w, r, fmt.Sprintf("Added %d to your drive · %d skipped (import private files with their key from the Bloom Migration)", adopted, skipped))
	case adopted > 0:
		d.setFlash(w, r, fmt.Sprintf("Added %d to your drive", adopted))
	case skipped > 0:
		d.setFlash(w, r, fmt.Sprintf("%d couldn’t be added — import private files with their key from the Bloom Migration", skipped))
	}
	// The adopted blobs leave Unindexed for the library. If that emptied the view, land
	// the user in All Files rather than a bare Unindexed screen.
	back := landAfterUnindexed(r, len(index)-adopted)
	if r.Header.Get("H-Request") == "true" {
		redirectHelm(w, back)
		return
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

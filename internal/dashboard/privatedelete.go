package dashboard

import (
	"net/http"
	"strings"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/blossom"
	"hanami/internal/session"
)

// DeletePrivate removes a private file: it drops the entry from the encrypted
// private list and republishes the re-encrypted list (NIP-44 or passphrase
// envelope, matching however it was stored), then deletes the encrypted blob
// from the servers that held it. The list is rewritten first, so a failed blob
// delete only orphans ciphertext rather than leaving a dangling reference.
func (d *Dashboard) DeletePrivate(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "delete private files")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	sha := strings.ToLower(r.PostFormValue("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	ctx := r.Context()

	// Where does the ciphertext live? Take the servers from the merged view.
	_, priv, _ := d.cachedView(ctx, sess)
	servers := sess.Servers
	for i := range priv.Entries {
		if priv.Entries[i].SHA256 == sha {
			servers = dedupeServers(priv.Entries[i].Servers, sess.Servers)
			break
		}
	}

	// Remove the references first, so no reference outlives its blob. When the drive
	// is active, delete its node; the legacy removals below are safe no-ops for a
	// drive-only file (a kind:5 for a non-existent event, a list rewrite for a file
	// not in the list), so we run both and cover either format.
	if d.hasDrive(ctx, sess) {
		if id, ok := d.driveFileNodeID(ctx, sess, sha); ok {
			_ = d.deleteNode(ctx, sess, id)
		}
	}
	_ = d.deleteFileEvent(ctx, sess, sha) // new format (kind:30064)
	if err := d.removeFromLegacyList(ctx, sess, sha); err != nil {
		http.Error(w, "couldn't update your private list: "+err.Error(), http.StatusBadGateway)
		return
	}

	// Now delete the ciphertext blob.
	for _, srv := range servers {
		_ = blossom.Delete(ctx, srv, sha, sess.Signer)
	}
	if d.cfg.IsMember(sess.Pubkey) {
		_ = d.store.Release(ctx, sha, sess.Pubkey)
	}
	d.verified.forget(sess.Pubkey, sha)
	d.invalidateCacheFor(sess.Pubkey)
	d.finishDelete(w, r, sess)
}

// finishDelete ends a delete: for helm, the main swap removes the item row and
// out-of-band fragments refresh the sidebar/seal-line counts; a plain form falls
// back to a full reload.
func (d *Dashboard) finishDelete(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	if r.Header.Get("H-Request") == "true" {
		d.chromeOOB(w, r, sess)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// cloneTags deep-copies an event's tags so an edit never mutates the source.
func cloneTags(tags nostr.Tags) nostr.Tags {
	out := make(nostr.Tags, len(tags))
	for i, t := range tags {
		out[i] = append(nostr.Tag(nil), t...)
	}
	return out
}

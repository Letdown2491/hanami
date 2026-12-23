package dashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/blossom"
)

// MirrorInbound implements BUD-04 `PUT /mirror` safely, replacing khatru's own
// handler, which fetches the client-supplied URL with an unguarded, unbounded
// client and runs the member gate only afterward (a pre-gate SSRF + memory DoS,
// which is why the endpoint was disabled). hanami does the steps in the safe
// order: verify the auth event, gate to a member FIRST, then fetch through the
// SSRF-guarded, size-bounded client, verify the bytes hash to a hash the token
// committed to, and store under the member's ownership subject to their quota.
func (d *Dashboard) MirrorInbound(w http.ResponseWriter, r *http.Request) {
	// BUD-04 mirror is authorized by an upload token. Auth + member gate FIRST,
	// before any outbound fetch, so a stranger with any valid signed event can't
	// drive the server's fetch.
	auth, msg, code := d.wireAuthMember(r, "upload")
	if auth == nil {
		wireError(w, msg, code)
		return
	}
	// A token naming no blob can't authorize whatever comes back, so don't fetch it.
	if auth.Tags.Find("x") == nil {
		wireError(w, errBlobNotCovered, http.StatusForbidden)
		return
	}

	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil || strings.TrimSpace(body.URL) == "" {
		wireError(w, `invalid request body (need {"url":"…"})`, http.StatusBadRequest)
		return
	}

	// Already held: answer from the local copy instead of fetching anything.
	if sha := d.heldMirrorBlob(auth, body.URL); sha != "" && d.mirrorHeld(w, r, auth.PubKey, sha) {
		return
	}

	// This mirror-fetches a whole blob into memory from a member-supplied URL. Gate it on
	// the read-fetch limiter (separate from uploads) so a slow/black-hole source can't
	// starve browser uploads (the fetch is network-bound and the URL is member-controlled).
	if !d.readFetch.acquire(r.Context()) {
		return
	}
	defer d.readFetch.release()

	data, ctype, err := blossom.MirrorFetch(r.Context(), body.URL, d.cfg.MaxBlobSize)
	if err != nil {
		wireError(w, "couldn't mirror the blob: "+err.Error(), http.StatusBadGateway)
		return
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	// The fetched bytes MUST match a hash the member signed for: no storing
	// arbitrary fetched content under a hash the token never committed to (this
	// also stops mirror being used to read back an internal endpoint's response).
	if !blossom.TokenCoversBlob(auth, sha) {
		// BUD-04 names this exact case 409 Conflict.
		wireError(w, "mirrored blob hash matches no x tag in the authorization", http.StatusConflict)
		return
	}
	if err := d.keepLocal(r.Context(), auth.PubKey, sha, "", ctype, data); err != nil {
		wireStoreError(w, err)
		return
	}
	d.writeBlobDescriptor(w, sha, len(data), ctype, wireBlobExt(ctype))
}

// heldMirrorBlob returns the hash of the blob a mirror request is for when it is
// already stored here, or "". A token may cover several blobs, so unless it names
// just one, the source URL has to say which is meant.
func (d *Dashboard) heldMirrorBlob(auth *nostr.Event, source string) string {
	var covered []string
	for _, t := range auth.Tags {
		if len(t) >= 2 && t[0] == "x" {
			covered = append(covered, t[1])
		}
	}
	for _, sha := range covered {
		if (len(covered) == 1 || strings.Contains(source, sha)) && d.store.Has(sha) {
			return sha
		}
	}
	return ""
}

// mirrorHeld answers a mirror of a blob this server already stores, reporting false
// if it turns out not to be. The caller must come away owning it: bytes held only for
// another member vanish when that member deletes them, and the caller has just been
// told the copy is safe here.
func (d *Dashboard) mirrorHeld(w http.ResponseWriter, r *http.Request, pubkey, sha string) bool {
	bd, err := d.store.Get(r.Context(), sha)
	if err != nil || bd == nil {
		return false
	}
	if !d.store.IsOwner(sha, pubkey) {
		ok, release := d.reserveQuota(pubkey, sha, int64(bd.Size))
		if !ok {
			wireStoreError(w, errQuotaExceeded)
			return true
		}
		defer release()
		if claimed, err := d.store.Claim(r.Context(), sha, pubkey); err != nil {
			wireStoreError(w, err)
			return true
		} else if !claimed {
			return false
		}
	}
	// The stored blob's real size and type: BUD-02 clients read the descriptor.
	d.writeBlobDescriptor(w, sha, bd.Size, bd.Type, wireBlobExt(bd.Type))
	return true
}

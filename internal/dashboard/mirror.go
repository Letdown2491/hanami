package dashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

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

	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil || strings.TrimSpace(body.URL) == "" {
		wireError(w, `invalid request body (need {"url":"…"})`, http.StatusBadRequest)
		return
	}

	// Idempotent: if we already hold a blob this token authorizes, return its
	// descriptor without fetching anything (no needless outbound request, and the
	// bytes are content-addressed so we already have exactly those).
	for _, t := range auth.Tags {
		if len(t) >= 2 && t[0] == "x" {
			if sha := strings.ToLower(t[1]); d.store.Has(sha) {
				// Serve the stored blob's real size/type, not zeroes: BUD-02 clients
				// read the descriptor they're handed.
				size, ctype := 0, ""
				if bd, err := d.store.Get(r.Context(), sha); err == nil && bd != nil {
					size, ctype = bd.Size, bd.Type
				}
				d.writeBlobDescriptor(w, sha, size, ctype, wireBlobExt(ctype))
				return
			}
		}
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
	if auth.Tags.FindWithValue("x", sha) == nil {
		// BUD-04 names this exact case 409 Conflict.
		wireError(w, "mirrored blob hash matches no x tag in the authorization", http.StatusConflict)
		return
	}
	if err := d.keepLocal(r.Context(), auth.PubKey, sha, "", ctype, data); err != nil {
		if err == errQuotaExceeded {
			wireError(w, "storage quota exceeded", http.StatusRequestEntityTooLarge)
			return
		}
		wireError(w, "couldn't store the blob: "+err.Error(), http.StatusInternalServerError)
		return
	}
	d.writeBlobDescriptor(w, sha, len(data), ctype, wireBlobExt(ctype))
}

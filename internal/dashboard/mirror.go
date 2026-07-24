package dashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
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
	auth, err := blossom.ParseAuth(r.Header.Get("Authorization"))
	if err != nil {
		mirrorError(w, "invalid authorization: "+err.Error(), http.StatusForbidden)
		return
	}
	if auth == nil {
		mirrorError(w, "authorization required: sign a Blossom (kind 24242) event", http.StatusUnauthorized)
		return
	}
	// BUD-04 mirror is authorized by an upload token.
	if auth.Tags.FindWithValue("t", "upload") == nil {
		mirrorError(w, "authorization must be an upload token (t=upload)", http.StatusForbidden)
		return
	}
	// Member gate FIRST, before any outbound fetch, so a stranger with any valid
	// signed event can't drive the server's fetch.
	if !d.cfg.IsMember(auth.PubKey) && !d.cfg.IsAuthorizedPeer(auth.PubKey) {
		mirrorError(w, "not a member or authorized peer of this server", http.StatusForbidden)
		return
	}

	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil || strings.TrimSpace(body.URL) == "" {
		mirrorError(w, `invalid request body (need {"url":"…"})`, http.StatusBadRequest)
		return
	}

	// Idempotent: if we already hold a blob this token authorizes, return its
	// descriptor without fetching anything (no needless outbound request, and the
	// bytes are content-addressed so we already have exactly those).
	for _, t := range auth.Tags {
		if len(t) >= 2 && t[0] == "x" {
			if sha := strings.ToLower(t[1]); d.store.Has(sha) {
				d.writeMirrorDescriptor(w, sha, 0, "")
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
		mirrorError(w, "couldn't mirror the blob: "+err.Error(), http.StatusBadGateway)
		return
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	// The fetched bytes MUST match a hash the member signed for: no storing
	// arbitrary fetched content under a hash the token never committed to (this
	// also stops mirror being used to read back an internal endpoint's response).
	if auth.Tags.FindWithValue("x", sha) == nil {
		mirrorError(w, "mirrored blob hash matches no x tag in the authorization", http.StatusForbidden)
		return
	}
	if err := d.keepLocal(r.Context(), auth.PubKey, sha, "", ctype, data); err != nil {
		if err == errQuotaExceeded {
			mirrorError(w, "storage quota exceeded", http.StatusRequestEntityTooLarge)
			return
		}
		mirrorError(w, "couldn't store the blob: "+err.Error(), http.StatusInternalServerError)
		return
	}
	d.writeMirrorDescriptor(w, sha, len(data), ctype)
}

// writeMirrorDescriptor returns the BUD-02 blob descriptor for a stored blob.
func (d *Dashboard) writeMirrorDescriptor(w http.ResponseWriter, sha string, size int, ctype string) {
	w.Header().Set("content-type", "application/json")
	_ = json.NewEncoder(w).Encode(khatrublossom.BlobDescriptor{
		URL:      strings.TrimRight(d.cfg.ServiceURL, "/") + "/" + sha,
		SHA256:   sha,
		Size:     size,
		Type:     ctype,
		Uploaded: nostr.Now(),
	})
}

// mirrorError writes a Blossom-style error (X-Reason header + JSON message).
func mirrorError(w http.ResponseWriter, msg string, code int) {
	w.Header().Set("X-Reason", msg)
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": msg})
}

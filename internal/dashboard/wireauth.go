package dashboard

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/nbd-wtf/go-nostr"
)

// wireMemberAuthed reports whether the request carries a valid BUD-11 (kind
// 24242) authorization event signed by a member or authorized peer. It mirrors
// the verification khatru/blossom applies before its Reject* hooks (base64 Nostr
// token, kind, id, signature, non-expired), then applies hanami's membership
// gate. Used to close the HEAD metadata oracle: khatru serves HEAD /<sha>
// without consulting the RejectGet hook, so when public reads are disabled a
// HEAD must be gated here the same way GET is.
func (d *Dashboard) wireMemberAuthed(r *http.Request) bool {
	tok := r.Header.Get("Authorization")
	if !strings.HasPrefix(tok, "Nostr ") {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(tok[6:])
	if err != nil {
		return false
	}
	var ev nostr.Event
	if err := json.Unmarshal(raw, &ev); err != nil {
		return false
	}
	if ev.Kind != 24242 || !ev.CheckID() {
		return false
	}
	if ok, _ := ev.CheckSignature(); !ok {
		return false
	}
	exp := ev.Tags.Find("expiration")
	if len(exp) < 2 {
		return false // BUD-11 requires an expiration; a missing one is not a valid token
	}
	n, err := strconv.ParseInt(exp[1], 10, 64)
	if err != nil || nostr.Timestamp(n) < nostr.Now() {
		return false
	}
	return d.cfg.IsMember(ev.PubKey) || d.cfg.IsAuthorizedPeer(ev.PubKey)
}

// isBlobPath reports whether p addresses a Blossom blob, i.e. /<64-hex-sha>[.ext]
// (khatru's GET/HEAD/DELETE blob routes). Used to scope the raw-wire safe-serve
// wrapper and the HEAD gate to actual blob reads, leaving relay/websocket and
// other routes untouched.
func isBlobPath(p string) bool {
	p = strings.TrimPrefix(p, "/")
	if i := strings.IndexByte(p, '.'); i >= 0 {
		p = p[:i]
	}
	return isSHA256(p)
}

// safeBlobWriter neutralises the content-type on the raw Blossom wire GET/HEAD.
// khatru serves a stored blob with its declared type inline (via ServeContent,
// no Content-Disposition), so a member could upload text/html referencing a
// sibling text/javascript blob and have it execute on the dashboard's own origin
// (stored XSS -> same-origin fetch to authed routes with the victim's cookie).
// The dashboard's own proxies already defend this via serveBlobSafely; the wire
// path delegates to khatru, so we wrap its ResponseWriter and, at header flush,
// force anything outside the inline-safe media allowlist to
// application/octet-stream + attachment (download instead of execute). The
// Range/ETag/Cache-Control headers ServeContent sets are preserved.
type safeBlobWriter struct {
	http.ResponseWriter
	done bool
}

func (s *safeBlobWriter) neutralise() {
	if s.done {
		return
	}
	s.done = true
	h := s.Header()
	if ct := h.Get("Content-Type"); ct != "" && !inlineSafeType(ct) {
		h.Set("Content-Type", "application/octet-stream")
		if h.Get("Content-Disposition") == "" {
			h.Set("Content-Disposition", "attachment")
		}
	}
}

func (s *safeBlobWriter) WriteHeader(code int) {
	s.neutralise()
	s.ResponseWriter.WriteHeader(code)
}

func (s *safeBlobWriter) Write(b []byte) (int, error) {
	s.neutralise()
	return s.ResponseWriter.Write(b)
}

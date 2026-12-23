package dashboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/blossom"
)

// wireAuthMember validates a BUD-11 token for a wire endpoint hanami owns
// (/upload, /media, /mirror, /list): token present, valid, bound to THIS server (a
// `server` tag naming another host is a replayed token, see
// blossom.TokenServerMismatch), carrying the required `t` verb, and signed by a
// member or authorized peer — the gate runs BEFORE the caller does any work on
// the request. Returns the event, or (nil, reason, status) for the caller to
// write. Missing and invalid tokens are both 401 (the credential is absent or
// unusable); a valid token with the wrong verb or a non-member key is 403.
func (d *Dashboard) wireAuthMember(r *http.Request, verb string) (*nostr.Event, string, int) {
	ev, err := blossom.ParseAuth(r.Header.Get("Authorization"))
	if err != nil {
		return nil, "invalid \"Authorization\": " + err.Error(), http.StatusUnauthorized
	}
	if ev == nil {
		return nil, errAuthRequired, http.StatusUnauthorized
	}
	if d.tokenAudienceMismatch(ev) {
		return nil, errForeignAudience, http.StatusUnauthorized
	}
	if ev.Tags.FindWithValue("t", verb) == nil {
		return nil, "authorization must be a t=" + verb + " token", http.StatusForbidden
	}
	if !d.cfg.IsMemberOrPeer(ev.PubKey) {
		return nil, errNotMember, http.StatusForbidden
	}
	return ev, "", 0
}

// hasMemberWireAuth reports whether a blob read carries a valid BUD-11 read token,
// bound to this server and signed by a member or authorized peer. The silent-bool
// sibling of wireAuthMember, used to close the HEAD metadata oracle: khatru serves
// HEAD /<sha> without consulting the RejectGet hook, so when public reads are
// disabled a HEAD must be gated here the same way GET is.
func (d *Dashboard) hasMemberWireAuth(r *http.Request) bool {
	ev, err := blossom.ParseAuth(r.Header.Get("Authorization"))
	if err != nil || ev == nil || d.tokenAudienceMismatch(ev) {
		return false
	}
	// A read token (BUD-11 t=get); its x tags are optional but binding when present.
	if ev.Tags.FindWithValue("t", "get") == nil {
		return false
	}
	sha, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), ".")
	if ev.Tags.Find("x") != nil && !blossom.TokenCoversBlob(ev, sha) {
		return false
	}
	return d.cfg.IsMemberOrPeer(ev.PubKey)
}

// tokenAudienceMismatch reports whether a BUD-11 token was signed for some
// OTHER server (replay) rather than for this one. See config.IsOwnName for the
// audience; deliberately NOT the request's own Host header, which hostGuard
// admits for any IP literal or `.fips` name and therefore cannot establish
// identity: an attacker advertising a Blossom server by IP would otherwise
// replay a member's tokens here behind a matching Host.
func (d *Dashboard) tokenAudienceMismatch(ev *nostr.Event) bool {
	return blossom.TokenServerMismatch(ev, d.isOwnName)
}

// Wire error strings shared by the guard pre-checks and the owned handlers, so a
// client (or a doc) can match on one spelling per condition.
const (
	errForeignAudience = "authorization is bound to a different server"
	errAuthRequired    = "authorization required: sign a Blossom (kind 24242) event"
	errBlobNotCovered  = "authorization has no \"x\" tag for this blob"
	errNotMember       = "not a member or authorized peer of this hanami instance"
)

// isOwnName answers "is this hostname me?" for token audiences: the configured
// names (config.IsOwnName), plus an IP literal that is one of THIS machine's own
// bound addresses, so a peer dialing a Tailscale or LAN address keeps working
// with no configuration while a stranger's IP is refused. A NAT'd instance
// dialed at its public IP needs that IP in allowed_hosts.
func (d *Dashboard) isOwnName(host string) bool {
	if d.cfg.IsOwnName(host) {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return localAddr(ip)
	}
	return false
}

// localAddrs caches this machine's bound IPs. Interfaces change (a mesh or VPN
// comes up), so the set is refreshed rather than read once at startup, and only
// on the rare path where a token names a bare IP.
var (
	localAddrMu   sync.Mutex
	localAddrSet  map[string]bool
	localAddrWhen time.Time
)

func localAddr(ip net.IP) bool {
	if ip.IsLoopback() {
		return true
	}
	localAddrMu.Lock()
	defer localAddrMu.Unlock()
	if localAddrSet == nil || time.Since(localAddrWhen) > time.Minute {
		set := map[string]bool{}
		if addrs, err := net.InterfaceAddrs(); err == nil {
			for _, a := range addrs {
				if n, ok := a.(*net.IPNet); ok {
					set[n.IP.String()] = true
				}
			}
			localAddrSet, localAddrWhen = set, time.Now()
		}
	}
	return localAddrSet[ip.String()]
}

// readVerifiedBody buffers a request body (already size-bounded by the caller
// via MaxBytesReader) in one preallocated pass, hashing as it reads, and
// verifies any declared X-SHA-256 against the actual bytes: malformed header
// 400, over-limit read 413, mismatch 409 (BUD-02/05/06). Returns the body and
// its hash so the caller can store it. code 0 = ok.
func readVerifiedBody(r *http.Request) (body []byte, sha string, msg string, code int) {
	declared := strings.ToLower(strings.TrimSpace(r.Header.Get("X-SHA-256")))
	if declared != "" && !isSHA256(declared) {
		return nil, "", "malformed X-SHA-256 header", http.StatusBadRequest
	}
	var buf bytes.Buffer
	// One allocation instead of ReadAll's doubling churn. NOTE this commits memory
	// on the client's word before the bytes arrive: a member can declare a large
	// Content-Length, send one byte, and hold that much until the request times
	// out. Bounded by MaxBytesReader and the ingest semaphore (and khatru's old
	// handler did the same with make([]byte, 50, size)), so it is a member-only
	// lever, not an anonymous one. A chunked upload declares nothing, so it grows
	// from a floor instead, trading a few reallocations for not trusting a header.
	if n := r.ContentLength; n > 0 {
		buf.Grow(int(min(n, 128<<20)))
	} else {
		buf.Grow(8 << 20)
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(&buf, h), r.Body); err != nil {
		// Only an over-cap read is 413; a client that disconnects or truncates its
		// body gets 400, which is what actually happened.
		var overCap *http.MaxBytesError
		if errors.As(err, &overCap) {
			return nil, "", "blob exceeds the server's max size", http.StatusRequestEntityTooLarge
		}
		return nil, "", "failed to read the upload body", http.StatusBadRequest
	}
	sha = hex.EncodeToString(h.Sum(nil))
	if declared != "" && declared != sha {
		return nil, "", "X-SHA-256 does not match the uploaded content", http.StatusConflict
	}
	return buf.Bytes(), sha, "", 0
}

// blobDescriptor is the BUD-02 descriptor plus BUD-08's optional `nip94` field,
// which khatru's struct has no room for. Field names and JSON shape match
// khatru's so a client can't tell which handler answered.
type blobDescriptor struct {
	URL      string          `json:"url"`
	SHA256   string          `json:"sha256"`
	Size     int             `json:"size"`
	Type     string          `json:"type"`
	Uploaded nostr.Timestamp `json:"uploaded"`
	NIP94    [][2]string     `json:"nip94,omitempty"`
}

// writeBlobDescriptor returns the descriptor for a stored blob. Shared by every
// owned wire endpoint (/upload, /media, /mirror), so they answer identically.
// The URL carries the extension, matching the shape khatru served on this path;
// the URL RECORDED in the index stays the bare hash (keepLocal), since callers
// pass `ext` by inconsistent conventions and both forms resolve. The implied 200
// (no WriteHeader) is load-bearing: BUD-02 wants 201 for a newly stored blob, but
// hanami up to 0.14.1 takes anything except 200 for a failed upload, so sending 201
// has to wait until peers have updated (planned for 0.15.0).
func (d *Dashboard) writeBlobDescriptor(w http.ResponseWriter, sha string, size int, ctype, ext string) {
	url := strings.TrimRight(d.cfg.ServiceURL, "/") + "/" + sha + ext
	// BUD-08: NIP-94 file-metadata tags for clients that build a kind:1063 event
	// from an upload. Keys per NIP-94: url, m (mime), x (sha256), size. Values
	// must agree with the descriptor's own fields, which is what the compliance
	// suite checks.
	desc := blobDescriptor{
		URL:      url,
		SHA256:   sha,
		Size:     size,
		Type:     ctype,
		Uploaded: nostr.Now(),
	}
	for _, kv := range [][2]string{{"url", url}, {"m", ctype}, {"x", sha}, {"size", strconv.Itoa(size)}} {
		// Skip empty values rather than emit a tag a client would copy verbatim into
		// a kind:1063 event (the mirror fast path can have no stored type).
		if kv[1] != "" {
			desc.NIP94 = append(desc.NIP94, kv)
		}
	}
	w.Header().Set("content-type", "application/json")
	_ = json.NewEncoder(w).Encode(desc)
}

// wireStoreError answers a failed keepLocal.
func wireStoreError(w http.ResponseWriter, err error) {
	if err == errQuotaExceeded {
		wireError(w, "storage quota exceeded", http.StatusRequestEntityTooLarge)
		return
	}
	wireError(w, "couldn't store the blob: "+err.Error(), http.StatusInternalServerError)
}

// wireError writes a Blossom-style error (X-Reason header + JSON message) for
// the whole wire surface (guard pre-checks and owned handlers alike).
func wireError(w http.ResponseWriter, msg string, code int) {
	w.Header().Set("X-Reason", msg)
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": msg})
}

// isBlobPath reports whether p addresses a Blossom blob, i.e. /<64-hex-sha>[.ext]
// (khatru's GET/HEAD/DELETE blob routes). Used to scope the raw-wire safe-serve
// wrapper, the HEAD gate, and the CSRF wire exemption to actual blob reads,
// leaving relay/websocket and other routes untouched.
func isBlobPath(p string) bool {
	p = strings.TrimPrefix(p, "/")
	if i := strings.IndexByte(p, '.'); i >= 0 {
		p = p[:i]
	}
	return isSHA256(p)
}

// isKhatruBlobRoute mirrors khatru's own blob-route predicate exactly (65 chars
// or a dot at index 65, no further slash) rather than hanami's stricter hex
// check: the DELETE pre-check in blossomGuard must fire for every path khatru's
// delete handler would accept, or a non-hex 65-char DELETE with no token still
// reaches that handler's nil-dereference.
func isKhatruBlobRoute(p string) bool {
	if len(p) != 65 && strings.IndexByte(p, '.') != 65 {
		return false
	}
	return len(p) > 1 && !strings.Contains(p[1:], "/")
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

package dashboard

import (
	"bytes"
	"io"
	"net/http"
	"strconv"
	"strings"

	"hanami/internal/blossom"
)

// blossomGuard fronts the built-in Blossom surface (the content-addressed
// endpoints khatru serves) with the production behavior khatru's handlers lack.
// One rule decides where a fix lives:
//
//   - hanami OWNS an endpoint outright when khatru's handler is wrong for every
//     input: /mirror (pre-gate SSRF, → MirrorInbound), /media (a 307 to /upload
//     that rejects every valid t=media token, → MediaInbound), GET /list
//     (ignores BUD-12's mandatory pagination params, → ListInbound), /report
//     (reads zero body bytes and 400s every report, → an honest 501).
//   - hanami PRE-CHECKS and passes through when khatru's handler is right but
//     under-defended: PUT /upload (size cap before khatru allocates the
//     client-declared Content-Length, 401 for invalid tokens instead of
//     khatru's 404, member gate before a slot is held, X-SHA-256
//     verification), HEAD /upload (BUD-06 header validation), DELETE (401
//     before khatru's nil-deref on a missing token), GET/HEAD /<sha> (stored
//     XSS neutralisation, member gate when reads are private). Pass-through
//     keeps khatru's RejectUpload quota/peer-cap policy single-sourced in
//     internal/server.
//
// Token AUDIENCE (rejecting a token signed for another server) is enforced here
// on every one of those paths, because khatru's Reject* hooks get no request and
// so cannot ask whether a name identifies this instance. If you add a wire path,
// audience-check it here; internal/server's memberGate will not do it for you.
//
// Plus CORS for the whole surface (BUD-01; browser Blossom clients fetch
// cross-origin, no credentials involved, so the wildcard stays safe). The
// guard is mounted only on the Blossom surface; the cookie-authed dashboard
// routes are protected by the CSRF guard instead, whose wire-path exemption
// list (csrf.go isBlossomWireRequest) must stay in sync with the mutating
// endpoints routed here.
func (d *Dashboard) blossomGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// Also set globally by securityHeaders; kept here so the CORS block a
		// Blossom client depends on reads complete in one place.
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, HEAD, PUT, DELETE, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Content-Length, X-Content-Type, X-SHA-256")
		h.Set("Access-Control-Expose-Headers", "Sunset")
		if r.Method == http.MethodOptions {
			h.Set("Access-Control-Max-Age", "86400")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/mirror" {
			// khatru's handler fetches the client URL unguarded and gates membership
			// only afterward (a pre-gate SSRF), so we never hand it through.
			// MirrorInbound does auth → member gate → guarded, bounded fetch →
			// hash-verify → quota'd store, in that safe order.
			if r.Method == http.MethodPut {
				d.MirrorInbound(w, r)
			} else {
				wireError(w, "mirror accepts PUT", http.StatusMethodNotAllowed)
			}
			return
		}
		if r.URL.Path == "/peer/events" {
			// Durable drive-event backup between peers (node-key authed). GET serves an
			// owner's events for a restore/diff, POST accepts a backup batch.
			d.PeerEvents(w, r)
			return
		}
		if r.URL.Path == "/media" {
			// BUD-05 as identity optimization: khatru's /media is a 307 to /upload,
			// whose t=upload check rejects every valid t=media token.
			d.MediaInbound(w, r)
			return
		}
		if r.URL.Path == "/report" {
			// Not implemented. khatru's handler would misreport that: it reads zero
			// body bytes, so it 400s every report while looking like support. A 501
			// tells clients (and the compliance suite) the truth.
			wireError(w, "not supported by this server", http.StatusNotImplemented)
			return
		}
		if r.Method == http.MethodHead && r.URL.Path == "/upload" {
			// BUD-06 declares per-header rejection codes; khatru's check handler never
			// reads X-SHA-256 and treats a missing X-Content-Length as size 0.
			if msg, code := uploadPrecheckReject(r.Header, d.cfg.MaxBlobSize); code != 0 {
				wireError(w, msg, code)
				return
			}
			// Audience too: khatru's check handler reaches RejectUpload (quota), so a
			// replayed foreign token would otherwise get a BUD-06 accept/reject oracle
			// on a member's quota. The hooks can't see the request, so it happens here.
			if d.rejectForeignToken(w, r) {
				return
			}
		}
		if r.Method == http.MethodDelete && isKhatruBlobRoute(r.URL.Path) {
			// khatru's delete handler nil-derefs on a missing token (unreachable while
			// the CSRF guard blocked unauthenticated DELETEs, reachable now that the
			// wire surface is exempt) and 400s an invalid one; both are 401 per
			// BUD-11. The route predicate mirrors khatru's own (not the stricter hex
			// check) so no path khatru would route can slip past this to the panic.
			ev, err := blossom.ParseAuth(r.Header.Get("Authorization"))
			switch {
			case err != nil:
				wireError(w, "invalid \"Authorization\": "+err.Error(), http.StatusUnauthorized)
				return
			case ev == nil:
				wireError(w, errAuthRequired, http.StatusUnauthorized)
				return
			case d.tokenAudienceMismatch(ev):
				wireError(w, errForeignAudience, http.StatusUnauthorized)
				return
			}
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/list/") {
			// BUD-12, owned by hanami: cursor+limit pagination is a MUST there and
			// khatru ignores every query parameter.
			d.ListInbound(w, r)
			return
		}
		isIngest := r.Method == http.MethodPut && r.URL.Path == "/upload"
		if isIngest && d.cfg.MaxBlobSize > 0 {
			// Enforced BEFORE khatru allocates the client-declared Content-Length
			// (khatru does `make([]byte, …, size)`, so a spoofed Content-Length would
			// otherwise OOM the server), and before any signature verification so an
			// oversize reject stays a free int comparison.
			if r.ContentLength > d.cfg.MaxBlobSize {
				wireError(w, "blob exceeds the server's max size", http.StatusRequestEntityTooLarge)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, d.cfg.MaxBlobSize)
		}
		if isIngest {
			// khatru answers a present-but-invalid (malformed/expired) token with 404;
			// BUD-11 wants a 4xx auth error.
			ev, err := blossom.ParseAuth(r.Header.Get("Authorization"))
			if err != nil {
				wireError(w, "invalid \"Authorization\": "+err.Error(), http.StatusUnauthorized)
				return
			}
			if ev != nil {
				// Reject wrong-audience and non-member tokens BEFORE the ingest slot:
				// khatru runs its member gate only after allocating the client-declared
				// Content-Length, so without this a stranger's self-signed (or replayed)
				// token could hold upload slots and memory while trickling a body. A
				// request with no token at all passes through for khatru's own 401, the
				// signal probe-then-authenticate clients rely on.
				if d.tokenAudienceMismatch(ev) {
					wireError(w, errForeignAudience, http.StatusUnauthorized)
					return
				}
				if !d.cfg.IsMemberOrPeer(ev.PubKey) {
					wireError(w, errNotMember, http.StatusForbidden)
					return
				}
			}
			// Bound concurrent ingestions: each buffers a whole blob to hash it.
			// Acquired after every cheap reject above so none of them holds a slot. A
			// client that gives up while queued cancels its context and takes nothing.
			if !d.ingest.acquire(r.Context()) {
				return
			}
			defer d.ingest.release()
			// BUD-02/06: a declared X-SHA-256 must match the uploaded bytes (409 when
			// it doesn't); khatru never reads the header. Members only (gated above):
			// buffering for anonymous requests would hand strangers a memory lever,
			// and khatru 401s them before reading the body anyway. khatru re-buffers
			// the verified bytes, so a checked upload briefly holds 2× the blob;
			// bounded by the ingest semaphore.
			if ev != nil && r.Header.Get("X-SHA-256") != "" {
				body, _, msg, code := readVerifiedBody(r)
				if code != 0 {
					wireError(w, msg, code)
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
			}
		}
		// Raw blob reads (GET/HEAD /<sha>): khatru serves the stored content-type
		// inline, so wrap the writer to force scriptable types to a download (stored
		// XSS defense). On a PRIVATE instance both verbs are gated here rather than
		// leaning on khatru: its HEAD handler ignores the RejectGet hook entirely
		// (an unauthenticated existence/size/type oracle), and its GET reaches
		// RejectGet, whose hook can't check token audience, so a token replayed from
		// another server would otherwise read a blob here. hasMemberWireAuth covers
		// validity, audience, and membership in one. Public reads stay ungated, so a
		// stale or foreign token never breaks a fetch that needs no auth at all.
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && isBlobPath(r.URL.Path) {
			if !d.cfg.AllowPublicReadsNow() && !d.hasMemberWireAuth(r) {
				wireError(w, "authorization required", http.StatusUnauthorized)
				return
			}
			w = &safeBlobWriter{ResponseWriter: w}
		}
		next.ServeHTTP(w, r)
	})
}

// uploadPrecheckReject maps HEAD /upload's (and /media's) declared headers to
// BUD-06's rejection codes: 411 for a missing X-Content-Length, 400 for a
// malformed length or missing/malformed X-SHA-256, 413 over the size cap.
// code 0 = would be accepted (auth, membership, and quota still run in the
// endpoint's handler).
func uploadPrecheckReject(hdr http.Header, maxBlob int64) (string, int) {
	cl := strings.TrimSpace(hdr.Get("X-Content-Length"))
	if cl == "" {
		return "missing X-Content-Length header", http.StatusLengthRequired
	}
	n, err := strconv.ParseInt(cl, 10, 64)
	if err != nil || n <= 0 {
		return "malformed X-Content-Length header", http.StatusBadRequest
	}
	if maxBlob > 0 && n > maxBlob {
		return "blob exceeds the server's max size", http.StatusRequestEntityTooLarge
	}
	sha := strings.ToLower(strings.TrimSpace(hdr.Get("X-SHA-256")))
	if sha == "" {
		return "missing X-SHA-256 header", http.StatusBadRequest
	}
	if !isSHA256(sha) {
		return "malformed X-SHA-256 header", http.StatusBadRequest
	}
	return "", 0
}

package dashboard

import (
	"cmp"
	"net/http"
	"strings"

	"hanami/internal/blossom"
)

// blossomGuard fronts the built-in Blossom surface (the content-addressed
// endpoints khatru serves) with the production behavior khatru's handlers lack.
// One rule decides where a fix lives:
//
//   - hanami OWNS an endpoint when khatru's handler is wrong for every input, OR
//     right only at a cost or in a response shape the guard cannot fix from
//     outside: /media (a 307 to /upload that rejects every valid t=media token →
//     MediaInbound), /mirror (pre-gate SSRF → MirrorInbound), GET /list (ignores
//     BUD-12's mandatory pagination params → ListInbound), /report (reads zero
//     body bytes and 400s every report → not offered, see wireMethods), and /upload, which is
//     the second kind: khatru's handler is correct for a valid token, but it
//     re-buffers and re-hashes the whole blob and its descriptor struct has no
//     room for BUD-08's nip94 field (→ UploadInbound).
//   - hanami PRE-CHECKS and passes through when khatru's handler is right but
//     under-defended: DELETE (401 before khatru's nil-deref on a missing token)
//     and GET/HEAD /<sha> (stored XSS neutralisation, member gate when reads are
//     private).
//   - /peer/events is neither: it is hanami's own endpoint (node-key authed peer
//     backup), routed here only because it shares the wire surface.
//
// Token AUDIENCE (rejecting a token signed for another server) is enforced here
// or in the owned handlers, because khatru's Reject* hooks get no request and so
// cannot ask whether a name identifies this instance. If you add a wire path,
// audience-check it; internal/server's memberGate will not do it for you.
//
// Plus CORS for the whole surface (BUD-01; browser Blossom clients fetch
// cross-origin, no credentials involved, so the wildcard stays safe). The
// guard is mounted only on the Blossom surface; the cookie-authed dashboard
// routes are protected by the CSRF guard instead, which exempts exactly the paths
// wireMethods names.
func (d *Dashboard) blossomGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// Also set globally by securityHeaders; kept here so the CORS block a
		// Blossom client depends on reads complete in one place.
		h.Set("Access-Control-Allow-Origin", "*")
		// The wildcard covers any header a client adds, but never Authorization,
		// which has to be named. The rest are named for clients that predate it.
		h.Set("Access-Control-Allow-Headers", "Authorization, *, Content-Type, X-Content-Length, X-Content-Type, X-SHA-256")
		h.Set("Access-Control-Expose-Headers", "Allow, Sunset")
		// BUD-01 feature discovery: each wire endpoint names the methods it really
		// supports, in both lists. Any other path gets the surface-wide CORS list and
		// no Allow, which tells a client nothing is supported there.
		methods := wireMethods(r.URL.Path)
		unsupported := methods != "" && !allowsMethod(methods, r.Method)
		h.Set("Access-Control-Allow-Methods", cmp.Or(methods, "GET, HEAD, PUT, DELETE, OPTIONS"))
		if methods != "" && (r.Method == http.MethodOptions || unsupported) {
			h.Set("Allow", methods)
		}
		if r.Method == http.MethodOptions {
			h.Set("Access-Control-Max-Age", "86400")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if unsupported {
			wireError(w, r.Method+" is not supported here (allowed: "+methods+")", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path == "/mirror" {
			// khatru's handler fetches the client URL unguarded and gates membership
			// only afterward (a pre-gate SSRF), so we never hand it through.
			// MirrorInbound does auth → member gate → guarded, bounded fetch →
			// hash-verify → quota'd store, in that safe order.
			d.MirrorInbound(w, r)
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
		if r.URL.Path == "/upload" {
			// BUD-02/06, owned by hanami: khatru would buffer and hash the blob a
			// second time, re-verify the token, answer 404 for an invalid one, and
			// write a descriptor with no room for BUD-08's nip94 field.
			d.UploadInbound(w, r)
			return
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
		if strings.HasPrefix(r.URL.Path, "/list/") {
			// BUD-12, owned by hanami: cursor+limit pagination is a MUST there and
			// khatru ignores every query parameter.
			d.ListInbound(w, r)
			return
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
		// khatru decodes standard base64 only, so a spec-following Base64url token
		// that passed the checks above would still be refused by its handlers.
		if auth := r.Header.Get("Authorization"); auth != "" {
			if std := blossom.StandardAuthHeader(auth); std != auth {
				r = r.Clone(r.Context())
				r.Header.Set("Authorization", std)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// wireMethods returns the methods hanami supports on a Blossom wire endpoint, in
// the form the Allow header wants, or "" when the path isn't one. It is the single
// list behind BUD-01 feature discovery, the 405s, and the CSRF exemption, so a new
// endpoint is added here and in blossomGuard's routing.
func wireMethods(path string) string {
	switch path {
	case "/upload", "/media":
		return "HEAD, PUT, OPTIONS"
	case "/mirror":
		return "PUT, OPTIONS"
	case "/report":
		// BUD-09 is recognized but not implemented.
		return "OPTIONS"
	case "/peer/events":
		return "GET, POST, OPTIONS"
	}
	switch {
	case strings.HasPrefix(path, "/list/"):
		return "GET, OPTIONS"
	case isBlobPath(path):
		return "GET, HEAD, DELETE, OPTIONS"
	}
	return ""
}

// allowsMethod reports whether a wireMethods list contains method.
func allowsMethod(methods, method string) bool {
	for _, m := range strings.Split(methods, ", ") {
		if m == method {
			return true
		}
	}
	return false
}

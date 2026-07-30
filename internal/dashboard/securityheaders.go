package dashboard

import "net/http"

// appCSP is the dashboard's Content-Security-Policy. Notes on the non-obvious
// directives:
//   - script-src 'self': no 'unsafe-inline', all behaviour lives in the served
//     /helm.js, /hext.js, /enhance.js (no inline on* handlers), so an injected
//     inline <script> can't run.
//   - style-src 'unsafe-inline': the stylesheet is inlined in each page's <head>.
//   - connect-src wss: ws:: hext.js opens nostr-relay WebSockets to user-supplied
//     relay URLs; same-origin fetch (helm) is covered by 'self'.
//   - frame-ancestors 'self' (+ X-Frame-Options: SAMEORIGIN): blocks cross-origin
//     framing (clickjacking) while still allowing the dashboard to frame its own
//     /textview and PDF-/blob preview iframes.
const appCSP = "default-src 'self'; " +
	"script-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; " +
	"media-src 'self'; " +
	"font-src 'self'; " +
	"object-src 'none'; " +
	"base-uri 'none'; " +
	"frame-ancestors 'self'; " +
	"form-action 'self'; " +
	"connect-src 'self' wss: ws:; " +
	"frame-src 'self'"

// securityHeaders sets baseline defensive response headers on every route. It
// runs outermost so a handler can still override a specific header (e.g.
// /textview installs its own stricter CSP). nosniff in particular neutralises
// content-type sniffing on the blob proxies.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		// same-origin (not no-referrer) so a same-origin form POST still carries a
		// Referer, which the CSRF guard uses as an Origin fallback; cross-origin
		// navigations still leak nothing.
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", appCSP)
		// BUD-01: every response MUST carry the wildcard CORS origin (compliance
		// checkers probe GET /, which serves the dashboard, not the Blossom mux).
		// Safe on cookie-authed routes: browsers refuse to expose a credentialed
		// response under a wildcard origin, so cross-origin JS still reads nothing.
		h.Set("Access-Control-Allow-Origin", "*")
		next.ServeHTTP(w, r)
	})
}

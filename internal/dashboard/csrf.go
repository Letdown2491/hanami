package dashboard

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// hostGuard rejects requests whose Host header isn't an expected value, defeating
// DNS-rebinding: an attacker domain that resolves to the daemon's (often
// loopback/Tailscale) address arrives with its own Host, which won't match. Any
// IP-literal Host is allowed (direct access isn't rebindable); named hosts must
// be the ServiceURL host, localhost, or a configured allowed_hosts entry.
func (d *Dashboard) hostGuard(next http.Handler) http.Handler {
	allowed := d.allowedHostSet()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostAllowed(r.Host, allowed) {
			http.Error(w, "host not allowed", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (d *Dashboard) allowedHostSet() map[string]bool {
	set := map[string]bool{"localhost": true}
	if u, err := url.Parse(d.cfg.ServiceURL); err == nil && u.Hostname() != "" {
		set[strings.ToLower(u.Hostname())] = true
	}
	for _, h := range d.cfg.AllowedHosts {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			set[h] = true
		}
	}
	return set
}

func hostAllowed(hostport string, allowed map[string]bool) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(strings.TrimSuffix(host, "."), "[]"))
	if host == "" {
		return false
	}
	if net.ParseIP(host) != nil {
		return true // direct IP access, not a DNS-rebinding vector
	}
	if strings.HasSuffix(host, ".fips") {
		// FIPS mesh names resolve only via the local FIPS resolver (to fd00::),
		// never public DNS, so a `.fips` Host can't be a DNS-rebinding vector —
		// auto-allow it so a peer behind FIPS needs no allowed_hosts entry.
		return true
	}
	return allowed[host]
}

// csrfGuard rejects state-changing (unsafe-method) requests that aren't proven
// same-origin. The daemon has no per-request auth token, so an attacker page the
// operator visits could otherwise auto-submit a form to the loopback/Tailscale
// port and act as the operator. Browser requests must carry a same-origin Origin
// (or a same-origin Referer as a fallback, kept alive by Referrer-Policy:
// same-origin). The wire surface is exempt two ways: by path
// (isBlossomWireRequest — those endpoints never consult cookies, so even an
// unauthenticated request there is CSRF-irrelevant and must reach the
// protocol's own 401), and by a `Nostr ` Authorization header anywhere else
// (per-request signed auth, e.g. khatru's NIP-86 management RPC on POST /).
func csrfGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
			// safe methods, no state change
		default:
			if !sameOriginRequest(r) && !isBlossomWireRequest(r) {
				http.Error(w, "cross-origin request blocked", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// isBlossomWireRequest reports whether an unsafe-method request targets the
// Blossom wire surface, which is exempt from the CSRF guard even without an
// Authorization header: those handlers never consult cookies (every mutation is
// gated on the BUD-11 signed event inside the handler), so a CSRF page has no
// ambient authority to ride, and Blossom clients probe unauthenticated first,
// expecting a 401 (not a CSRF 403) as the signal to attach auth. This list must
// stay in sync with the mutating endpoints blossomGuard routes: a wire endpoint
// added there but not here answers unauthenticated probes with a CSRF 403
// instead of the protocol's 401, silently breaking spec-following clients.
func isBlossomWireRequest(r *http.Request) bool {
	switch r.URL.Path {
	case "/upload", "/media", "/mirror", "/report":
		return r.Method == http.MethodPut
	case "/peer/events":
		// Node-key-authed peer backup ingest: the same cookie-free wire model.
		return r.Method == http.MethodPost
	}
	return r.Method == http.MethodDelete && isBlobPath(r.URL.Path)
}

// sameOriginRequest reports whether an unsafe-method request is same-origin (or a
// BUD-11-authenticated Blossom wire call).
func sameOriginRequest(r *http.Request) bool {
	if strings.HasPrefix(r.Header.Get("Authorization"), "Nostr ") {
		return true // Blossom wire client, per-request signed auth, not CSRF-able
	}
	if o := r.Header.Get("Origin"); o != "" {
		return urlHost(o) == r.Host
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		return urlHost(ref) == r.Host
	}
	return false // no proof of same-origin
}

func urlHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

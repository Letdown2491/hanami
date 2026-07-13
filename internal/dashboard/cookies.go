package dashboard

import (
	"net"
	"net/http"
	"strings"

	"hanami/internal/session"
)

// authed wraps a protected dashboard handler so it runs only for a request that
// carries a valid session cookie. Applied at route registration (not inside the
// handlers), so handler-level unit tests that call the handler directly are
// unaffected while the live server enforces authentication.
func (d *Dashboard) authed(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if d.sessions.ForRequest(r) == nil {
			http.Error(w, "sign in first", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

// setSessionCookie issues the session cookie after a successful sign-in.
func (d *Dashboard) setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     session.CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   d.requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   30 * 24 * 3600,
	})
}

// clearSessionCookie removes the session cookie on logout.
func (d *Dashboard) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     session.CookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// requestIsHTTPS reports whether the external connection is HTTPS — directly, or
// via X-Forwarded-Proto from a trusted proxy (Caddy on loopback, or a configured
// trusted_proxies entry). Drives the cookie Secure flag.
func (d *Dashboard) requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return d.trustsProxy(r.RemoteAddr) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (d *Dashboard) trustsProxy(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true // a reverse proxy on the same host (the common Caddy setup)
	}
	for _, p := range d.cfg.TrustedProxies {
		if p == host {
			return true
		}
		if _, cidr, err := net.ParseCIDR(p); err == nil && cidr.Contains(ip) {
			return true
		}
	}
	return false
}

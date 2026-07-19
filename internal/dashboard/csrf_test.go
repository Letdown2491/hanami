package dashboard

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func req(method, host, origin, auth string) *http.Request {
	r := httptest.NewRequest(method, "/app/delete", nil)
	r.Host = host
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if auth != "" {
		r.Header.Set("Authorization", auth)
	}
	return r
}

func TestSameOriginRequest(t *testing.T) {
	cases := []struct {
		name              string
		method, host, org string
		auth              string
		want              bool
	}{
		{"same-origin POST", "POST", "127.0.0.1:8787", "http://127.0.0.1:8787", "", true},
		{"cross-origin POST", "POST", "127.0.0.1:8787", "http://evil.example", "", false},
		{"no origin no referer", "POST", "127.0.0.1:8787", "", "", false},
		{"blossom wire auth", "PUT", "127.0.0.1:8787", "http://evil.example", "Nostr abc", true},
	}
	for _, c := range cases {
		if got := sameOriginRequest(req(c.method, c.host, c.org, c.auth)); got != c.want {
			t.Errorf("%s: sameOriginRequest = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestCSRFGuardBlocksCrossOrigin(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	h := csrfGuard(next)

	// Cross-origin POST → 403.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req("POST", "127.0.0.1:8787", "http://evil.example", ""))
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-origin POST = %d, want 403", rec.Code)
	}
	// Same-origin POST → passes.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req("POST", "127.0.0.1:8787", "http://127.0.0.1:8787", ""))
	if rec.Code != 200 {
		t.Errorf("same-origin POST = %d, want 200", rec.Code)
	}
	// GET is never CSRF-checked.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req("GET", "127.0.0.1:8787", "http://evil.example", ""))
	if rec.Code != 200 {
		t.Errorf("GET = %d, want 200 (safe method)", rec.Code)
	}
}

func TestHostAllowed(t *testing.T) {
	allowed := map[string]bool{"localhost": true, "myhanami.example": true}
	cases := []struct {
		host string
		want bool
	}{
		{"127.0.0.1:8787", true},     // IP literal, direct access
		{"100.64.0.3:8787", true},    // Tailscale IP
		{"localhost:8787", true},     // allowlisted name
		{"myhanami.example", true},   // configured host
		{"evil.example:8787", false}, // rebinding attempt
		{"[::1]:8787", true},         // IPv6 loopback literal
		{"", false},                  // missing host
		{"npub1abc.fips:8443", true}, // FIPS mesh name, auto-allowed
		{"npub1abc.fips", true},      // FIPS mesh name, no port
		{"evil.fips.example", false}, // not a real .fips suffix
	}
	for _, c := range cases {
		if got := hostAllowed(c.host, allowed); got != c.want {
			t.Errorf("hostAllowed(%q) = %v, want %v", c.host, got, c.want)
		}
	}
}

func TestSafeContentType(t *testing.T) {
	html := []byte("<!doctype html><script>alert(1)</script>")
	if ct, attach := safeContentType(html); !attach || ct != "application/octet-stream" {
		t.Errorf("HTML blob = (%q, attach=%v), want octet-stream + attachment", ct, attach)
	}
	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	if ct, attach := safeContentType(png); attach || ct == "application/octet-stream" {
		t.Errorf("PNG blob = (%q, attach=%v), want inline image type", ct, attach)
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	if _, attach := safeContentType(svg); !attach {
		t.Error("SVG must be forced to attachment (can carry script)")
	}
}

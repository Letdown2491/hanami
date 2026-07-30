package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blossom"
	"hanami/internal/signer"
)

// Token audience, tested through the REAL middleware stack (Wrap → hostGuard →
// csrfGuard → blossomGuard), which is the only layer where this is decidable.
// A unit test of the predicate alone passes while the composition is broken: the
// first version of this check fed hostGuard's Host into the audience, and
// hostGuard admits ANY IP literal and ANY .fips name (neither is a
// DNS-rebinding vector), so an attacker who advertises their Blossom server by
// IP or .fips name could replay a member's token here under a matching Host.
func TestTokenAudienceThroughStack(t *testing.T) {
	ownerSK := nostr.GeneratePrivateKey()
	ownerPK, _ := nostr.GetPublicKey(ownerSK)
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	d, _ := ownerMemberDash(t, ownerNpub)
	// ownerMemberDash configures service_url http://local; allow the two names the
	// cases below dial so hostGuard isn't what rejects them.
	d.cfg.AllowedHosts = append(d.cfg.AllowedHosts, "local", "hanami.example")
	ownerSgn, _ := signer.NewLocal(ownerSK)

	stub := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	h := Wrap(stub, d)

	list := func(tokenServer, host string) int {
		hdr, err := blossom.AuthHeader(context.Background(), ownerSgn, "list", tokenServer, "")
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/list/"+ownerPK, nil)
		req.Host = host
		req.Header.Set("Authorization", hdr)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	cases := []struct {
		name        string
		tokenServer string
		host        string
		want        int
	}{
		// Legitimate: the token names a host this instance actually is.
		{"configured service_url host", "http://local", "local", http.StatusOK},
		{"allowed_hosts alias", "http://hanami.example", "hanami.example", http.StatusOK},
		{"loopback", "http://127.0.0.1:8787", "127.0.0.1:8787", http.StatusOK},
		// Replays: the token was signed for somebody else's server. The Host is the
		// attacker's choice, which is exactly why it must not decide the audience.
		{"named foreign host is refused by hostGuard", "http://evil.example", "evil.example", http.StatusForbidden},
		{"foreign IP with matching Host", "http://203.0.113.9:3000", "203.0.113.9", http.StatusUnauthorized},
		{"foreign IP with port in Host", "http://203.0.113.9:3000", "203.0.113.9:3000", http.StatusUnauthorized},
		{"foreign IPv6 with matching Host", "http://[2001:db8::66]:3000", "[2001:db8::66]:3000", http.StatusUnauthorized},
		{"foreign .fips with matching Host", "http://npubevil.fips", "npubevil.fips", http.StatusUnauthorized},
		{"foreign host smuggled behind an allowed Host", "http://evil.example", "local", http.StatusUnauthorized},
	}
	for _, c := range cases {
		if got := list(c.tokenServer, c.host); got != c.want {
			t.Errorf("%s: token server=%q Host=%q -> %d, want %d", c.name, c.tokenServer, c.host, got, c.want)
		}
	}

	// /upload takes the same path through wireAuthMember, but assert it rather than
	// assume it: the earlier bypass survived precisely because a shared helper was
	// verified in isolation instead of through the stack.
	upload := func(tokenServer, host string) int {
		hdr, err := blossom.AuthHeader(context.Background(), ownerSgn, "upload", tokenServer, "")
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPut, "/upload", strings.NewReader("audience probe"))
		req.Host = host
		req.Header.Set("Authorization", hdr)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := upload("http://local", "local"); got != http.StatusOK {
		t.Errorf("upload with our own name = %d, want 200", got)
	}
	if got := upload("http://203.0.113.9:3000", "203.0.113.9"); got != http.StatusUnauthorized {
		t.Errorf("upload with a foreign IP audience = %d, want 401", got)
	}
}

// This instance's own mesh name is a legitimate audience (a peer dials it over
// FIPS), and it is enumerated from the node key rather than trusted from the
// Host header, so only OUR npub.fips passes.
func TestOwnFipsNameIsOwnAudience(t *testing.T) {
	ownerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	d, _ := ownerMemberDash(t, ownerNpub)

	own := d.cfg.InstanceNpub()
	if own == "" {
		t.Fatal("instance npub should exist after config load")
	}
	if !d.isOwnName(own + ".fips") {
		t.Errorf("our own %s.fips must be our audience", own)
	}
	if d.isOwnName("npubsomeoneelse.fips") {
		t.Error("another node's .fips name must not be our audience")
	}
	if d.isOwnName("203.0.113.9") {
		t.Error("a foreign IP must not be our audience")
	}
	if !d.isOwnName("127.0.0.1") {
		t.Error("loopback must be our audience")
	}
}

// Every mutating wire path blossomGuard routes must also be CSRF-exempt, or an
// unauthenticated probe gets a CSRF 403 instead of the protocol's 401 and
// spec-following clients never learn to attach auth. Prose in csrf.go asked
// future editors to remember this; this asserts it instead.
func TestWirePathsAreCSRFExempt(t *testing.T) {
	mutating := []struct{ method, path string }{
		{http.MethodPut, "/upload"},
		{http.MethodPut, "/media"},
		{http.MethodPut, "/mirror"},
		{http.MethodPut, "/report"},
		{http.MethodPost, "/peer/events"},
		{http.MethodDelete, "/" + strings.Repeat("a", 64)},
		{http.MethodDelete, "/" + strings.Repeat("a", 64) + ".png"},
	}
	for _, m := range mutating {
		req := httptest.NewRequest(m.method, m.path, nil)
		if !isBlossomWireRequest(req) {
			t.Errorf("%s %s is routed by blossomGuard but not CSRF-exempt", m.method, m.path)
		}
	}
	// The dashboard's own mutations must stay guarded.
	for _, p := range []string{"/app/bulk-delete", "/app/share", "/settings"} {
		req := httptest.NewRequest(http.MethodPost, p, nil)
		if isBlossomWireRequest(req) {
			t.Errorf("%s is a cookie-authed route and must NOT be CSRF-exempt", p)
		}
	}
}

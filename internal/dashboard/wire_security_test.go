package dashboard

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"
)

// inlineSafeType is the allowlist backing both the proxy serve (serveBlobSafely)
// and the raw-wire safe serve (safeBlobWriter): only non-scriptable media may go
// inline. SVG and anything text/script/unknown must not.
func TestInlineSafeType(t *testing.T) {
	inline := []string{"image/png", "image/jpeg", "image/webp; charset=binary", "video/mp4", "audio/mpeg", "application/pdf"}
	block := []string{"text/html", "text/html; charset=utf-8", "text/javascript", "application/javascript", "image/svg+xml", "application/xml", "text/plain", "application/octet-stream", ""}
	for _, ct := range inline {
		if !inlineSafeType(ct) {
			t.Errorf("inlineSafeType(%q) = false, want true", ct)
		}
	}
	for _, ct := range block {
		if inlineSafeType(ct) {
			t.Errorf("inlineSafeType(%q) = true, want false", ct)
		}
	}
}

// safeBlobWriter must rewrite a scriptable wire content-type to an attachment
// download (P3-1 stored-XSS defense), whichever of WriteHeader/Write triggers
// the flush first.
func TestSafeBlobWriterNeutralisesScriptableType(t *testing.T) {
	for _, flush := range []string{"writeheader", "write"} {
		rec := httptest.NewRecorder()
		w := &safeBlobWriter{ResponseWriter: rec}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if flush == "writeheader" {
			w.WriteHeader(http.StatusOK)
		}
		_, _ = w.Write([]byte("<script>fetch('/settings/members-add')</script>"))
		if ct := rec.Header().Get("Content-Type"); ct != "application/octet-stream" {
			t.Errorf("[%s] Content-Type = %q, want application/octet-stream", flush, ct)
		}
		if cd := rec.Header().Get("Content-Disposition"); cd != "attachment" {
			t.Errorf("[%s] Content-Disposition = %q, want attachment", flush, cd)
		}
	}
}

// Inline-safe media passes through untouched (still previewable in the browser).
func TestSafeBlobWriterKeepsInlineMedia(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &safeBlobWriter{ResponseWriter: rec}
	w.Header().Set("Content-Type", "image/png")
	w.WriteHeader(http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("inline media Content-Type mutated to %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != "" {
		t.Errorf("inline media wrongly got Content-Disposition %q", cd)
	}
}

func TestIsBlobPath(t *testing.T) {
	sha := strings.Repeat("a", 64)
	yes := []string{"/" + sha, "/" + sha + ".png", "/" + sha + ".html"}
	no := []string{"/", "/settings", "/upload", "/media", "/app/delete", "/peer/events", "/mirror", "/" + strings.Repeat("a", 63), "/" + strings.Repeat("g", 64)}
	for _, p := range yes {
		if !isBlobPath(p) {
			t.Errorf("isBlobPath(%q) = false, want true", p)
		}
	}
	for _, p := range no {
		if isBlobPath(p) {
			t.Errorf("isBlobPath(%q) = true, want false", p)
		}
	}
}

// The /connect throttle bounds attempts per IP within the window; a different IP
// is independent, and the window eventually frees the limit.
func TestConnectThrottle(t *testing.T) {
	now := time.Now()
	c := newIPThrottle(3, time.Minute)
	for i := 0; i < 3; i++ {
		if !c.allow("1.2.3.4", now) {
			t.Fatalf("attempt %d within limit should be allowed", i+1)
		}
	}
	if c.allow("1.2.3.4", now) {
		t.Error("attempt over the limit within the window must be denied")
	}
	if !c.allow("5.6.7.8", now) {
		t.Error("a different IP must not be throttled")
	}
	if !c.allow("1.2.3.4", now.Add(2*time.Minute)) {
		t.Error("after the window elapses the IP is allowed again")
	}
}

// The nonce store is hard-capped so an unauthenticated challenge flood (CF1) can't
// grow it without bound; issuing past the cap evicts, never exceeds it.
func TestNonceStoreCapped(t *testing.T) {
	n := newNonceStore()
	for i := 0; i < maxNonces+200; i++ {
		if n.issue() == "" {
			t.Fatal("issue must always return a nonce")
		}
	}
	n.mu.Lock()
	size := len(n.m)
	n.mu.Unlock()
	if size > maxNonces {
		t.Errorf("nonce map size = %d, want <= %d (must stay capped under a flood)", size, maxNonces)
	}
}

// signBUD11 builds a base64 "Nostr <event>" authorization token: a signed
// kind:24242 event with the given expiry offset (seconds; negative = expired).
func signBUD11(t *testing.T, sk string, expiresIn int64) string {
	t.Helper()
	ev := nostr.Event{
		Kind:      24242,
		CreatedAt: nostr.Now(),
		Tags:      nostr.Tags{{"t", "get"}, {"expiration", strconv.FormatInt(int64(nostr.Now())+expiresIn, 10)}},
	}
	if err := ev.Sign(sk); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(&ev)
	if err != nil {
		t.Fatal(err)
	}
	return "Nostr " + base64.StdEncoding.EncodeToString(b)
}

// hasMemberWireAuth backs the HEAD gate (P3-4): only a valid, unexpired BUD-11
// token from a member passes; missing/expired/stranger tokens do not.
func TestHasMemberWireAuth(t *testing.T) {
	ownerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	strangerSK := nostr.GeneratePrivateKey()

	d, _ := ownerMemberDash(t, ownerNpub, memberNpub)

	req := func(auth string) *http.Request {
		r := httptest.NewRequest(http.MethodHead, "http://host.test/"+strings.Repeat("a", 64), nil)
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		return r
	}

	if d.hasMemberWireAuth(req("")) {
		t.Error("no Authorization must not authenticate")
	}
	if d.hasMemberWireAuth(req("Nostr not-base64!!")) {
		t.Error("garbage token must not authenticate")
	}
	if !d.hasMemberWireAuth(req(signBUD11(t, memberSK, 300))) {
		t.Error("a valid member token must authenticate")
	}
	if d.hasMemberWireAuth(req(signBUD11(t, strangerSK, 300))) {
		t.Error("a non-member token must not authenticate")
	}
	if d.hasMemberWireAuth(req(signBUD11(t, memberSK, -300))) {
		t.Error("an expired member token must not authenticate")
	}
}

// preflightBunker (P3-3) rejects a non-member signer pubkey before any relay is
// dialed, closing the pre-auth SSRF; a member with the same shape passes the
// membership gate (self-host skips relay screening).
func TestPreflightBunkerMembershipGate(t *testing.T) {
	ownerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	d, _ := ownerMemberDash(t, ownerNpub, memberNpub)

	strangerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	if err := d.preflightBunker("bunker://" + strangerPK + "?relay=wss://relay.example"); err == nil {
		t.Error("a non-member signer pubkey must be rejected before dialing")
	}
	if err := d.preflightBunker("bunker://" + memberPK + "?relay=wss://relay.example"); err != nil {
		t.Errorf("a member signer pubkey should pass the membership gate: %v", err)
	}
	// A NIP-05-style id isn't a bunker:// URI and is not gated here.
	if err := d.preflightBunker("user@example.com"); err != nil {
		t.Errorf("non-bunker id must pass preflight: %v", err)
	}
}

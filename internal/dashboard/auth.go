package dashboard

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nbd-wtf/go-nostr"
)

const nip98Kind = 27235

// NIP-07 sign-in is the HATEOAS signing dance from hext.js, zero project JS:
//
//  1. The browser POSTs /nip07 (a plain helm h-post form).
//  2. The server replies with H-Nostr-Sign + an unsigned NIP-98 template (below).
//  3. hext.js signs it via window.nostr and POSTs the signed event to /nip07/verify.
//  4. /nip07/verify checks the signature + membership and redirects into the app.
//
// The server authors the event and the continuation URL; the browser only signs
// the exact bytes it's handed. The key never touches this process.

// signRequestBody marshals the template and escapes &, <, > as \uXXXX, the
// "please sign" body flows through helm's HTML-oriented response processing,
// which would otherwise corrupt the JSON the extension signs (hard obligation
// from the hext.js wire contract).
func signRequestBody(tmpl any) []byte {
	b, _ := json.Marshal(tmpl)
	return []byte(strings.NewReplacer("&", "\\u0026", "<", "\\u003c", ">", "\\u003e").Replace(string(b)))
}

func requestScheme(r *http.Request) string {
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return "https"
	}
	return "http"
}

// NIP07Challenge answers the sign-in POST with a "please sign" response: an
// unsigned NIP-98 event bound to /nip07/verify, and the H-Nostr-Sign trigger.
func (d *Dashboard) NIP07Challenge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Unauthenticated and it mints a server nonce, so throttle per IP (shared with the
	// other sign-in endpoints) to bound the outstanding-nonce map under a flood.
	if !d.signInThrottle.allow(d.clientIP(r), time.Now()) {
		http.Error(w, "too many sign-in attempts; wait a moment and try again", http.StatusTooManyRequests)
		return
	}
	u := requestScheme(r) + "://" + r.Host + "/nip07/verify"
	tmpl := map[string]any{
		"kind":       nip98Kind,
		"created_at": time.Now().Unix(),
		"tags":       [][]string{{"u", u}, {"method", http.MethodPost}, {"challenge", d.nonces.issue()}},
		"content":    "",
	}
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.Header().Set("H-Nostr-Sign", "/nip07/verify")
	w.Header().Set("H-Nostr-Method", "sign_event")
	w.Header().Set("H-Reswap", "none")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(signRequestBody(tmpl))
}

// verifyNIP98 validates the signed NIP-98 event, returning the signer's pubkey and the
// server-issued challenge nonce it echoes. The event is bound to this exact endpoint
// (u-tag host+path), must be fresh, and must carry a challenge; the caller consumes that
// nonce (single-use) so a captured event can't be replayed within the freshness window.
func verifyNIP98(r *http.Request, body []byte) (pubkey, challenge string, ok bool) {
	var ev nostr.Event
	if err := json.Unmarshal(body, &ev); err != nil {
		return "", "", false
	}
	if ev.Kind != nip98Kind || !ev.CheckID() {
		return "", "", false
	}
	if valid, _ := ev.CheckSignature(); !valid {
		return "", "", false
	}
	if age := time.Since(ev.CreatedAt.Time()); age > time.Minute || age < -time.Minute {
		return "", "", false
	}
	u := ev.Tags.Find("u")
	if len(u) < 2 {
		return "", "", false
	}
	parsed, err := url.Parse(u[1])
	if err != nil || parsed.Host != r.Host || parsed.Path != r.URL.Path {
		return "", "", false
	}
	if m := ev.Tags.Find("method"); len(m) < 2 || !strings.EqualFold(m[1], http.MethodPost) {
		return "", "", false
	}
	ch := ev.Tags.Find("challenge")
	if len(ch) < 2 || ch[1] == "" {
		return "", "", false
	}
	return ev.PubKey, ch[1], true
}

// NIP07Verify is the continuation: it receives the signed event, verifies it,
// and, if the signer is a member, establishes the session. Non-members are
// turned away (no read-only path). Redirects flow back through helm.
func (d *Dashboard) NIP07Verify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !d.signInThrottle.allow(d.clientIP(r), time.Now()) {
		redirectHelm(w, "/?e=throttled")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		redirectHelm(w, "/?e=auth")
		return
	}
	pk, nonce, ok := verifyNIP98(r, body)
	if !ok || !d.nonces.consume(nonce) {
		redirectHelm(w, "/?e=auth")
		return
	}
	if !d.memberOK(w, pk) {
		return
	}
	tok := d.sessions.ConnectNIP07(r.Context(), pk)
	d.setSessionCookie(w, r, tok)
	d.sessions.WaitDiscoveryFor(tok, 8*time.Second)
	redirectHelm(w, "/")
}

// memberOK verifies pk is a whitelisted member (the owner is auto-added), writing
// a sign-in error redirect and returning false otherwise. When no members are
// configured at all, sign-in is refused with a setup hint.
func (d *Dashboard) memberOK(w http.ResponseWriter, pk string) bool {
	if d.cfg.MemberCount() == 0 {
		redirectHelm(w, "/?e=setup")
		return false
	}
	if !d.cfg.IsMember(pk) {
		redirectHelm(w, "/?e=member")
		return false
	}
	return true
}

// redirectHelm sends a helm-style client redirect (works inside the hext round-trip).
func redirectHelm(w http.ResponseWriter, to string) {
	w.Header().Set("H-Redirect", to)
	w.WriteHeader(http.StatusOK)
}

// setFlash stashes a one-shot success message in a short-lived cookie. It is read
// and cleared by the next full page render (takeFlash) and surfaced in the toast
// region, so a mutation that redirects (rename/move/merge/adopt…) can confirm it
// landed, helm's H-Redirect full-loads the target, which reads the cookie.
func (d *Dashboard) setFlash(w http.ResponseWriter, r *http.Request, msg string) {
	http.SetCookie(w, &http.Cookie{
		Name: "hanami_flash", Value: url.QueryEscape(msg), Path: "/", MaxAge: 15,
		HttpOnly: true, Secure: d.requestIsHTTPS(r), SameSite: http.SameSiteLaxMode,
	})
}

// takeFlash reads and immediately clears the one-shot flash cookie.
func (d *Dashboard) takeFlash(w http.ResponseWriter, r *http.Request) string {
	c, err := r.Cookie("hanami_flash")
	if err != nil || c.Value == "" {
		return ""
	}
	http.SetCookie(w, &http.Cookie{
		Name: "hanami_flash", Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: d.requestIsHTTPS(r), SameSite: http.SameSiteLaxMode,
	})
	msg, _ := url.QueryUnescape(c.Value)
	return msg
}

// redirectHelmFlash sets a success flash, then H-Redirects; helm full-loads the
// target, where takeFlash surfaces the flash as a toast.
func (d *Dashboard) redirectHelmFlash(w http.ResponseWriter, r *http.Request, to, msg string) {
	d.setFlash(w, r, msg)
	redirectHelm(w, to)
}

package dashboard

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"time"
)

// npub-gated shares: the recipient proves they control the target npub via the
// same NIP-98 signing dance as member sign-in, but bound to /s/<id>/verify and
// issuing a share GRANT rather than a member session. A grant only unlocks /s
// links whose recipient matches its pubkey, never the dashboard, so a share
// recipient is never a member.

const (
	shareCookie   = "hanami_share"
	shareGrantTTL = time.Hour
)

// shareGrant is a browser's short-lived proof that it controls a given npub.
type shareGrant struct {
	pubkey string
	expiry time.Time
}

// issueShareGrant records a grant for pubkey and sets the (path-scoped) cookie.
func (d *Dashboard) issueShareGrant(w http.ResponseWriter, r *http.Request, pubkey string) {
	var b [18]byte
	_, _ = rand.Read(b[:])
	tok := hex.EncodeToString(b[:])
	d.shareGrantMu.Lock()
	d.pruneShareGrantsLocked()
	d.shareGrants[tok] = shareGrant{pubkey: pubkey, expiry: time.Now().Add(shareGrantTTL)}
	d.shareGrantMu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     shareCookie,
		Value:    tok,
		Path:     "/s/",
		HttpOnly: true,
		Secure:   d.requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(shareGrantTTL.Seconds()),
	})
}

// shareGrantPubkey returns the authenticated npub from a valid share cookie.
func (d *Dashboard) shareGrantPubkey(r *http.Request) (string, bool) {
	c, err := r.Cookie(shareCookie)
	if err != nil || c.Value == "" {
		return "", false
	}
	d.shareGrantMu.Lock()
	defer d.shareGrantMu.Unlock()
	g, ok := d.shareGrants[c.Value]
	if !ok || time.Now().After(g.expiry) {
		return "", false
	}
	return g.pubkey, true
}

func (d *Dashboard) pruneShareGrantsLocked() {
	now := time.Now()
	for tok, g := range d.shareGrants {
		if now.After(g.expiry) {
			delete(d.shareGrants, tok)
		}
	}
}

// shareViewerOK reports whether the request may view a share: bearer shares are
// always ok; an npub-gated share needs a grant whose pubkey matches its recipient.
func (d *Dashboard) shareViewerOK(r *http.Request, recipient string) bool {
	if recipient == "" {
		return true
	}
	pk, ok := d.shareGrantPubkey(r)
	return ok && pk == recipient
}

// shareChallenge answers a gated share's sign-in POST with a NIP-98 "please sign"
// response bound to /s/<id>/verify (the same hextjs dance as member sign-in).
func (d *Dashboard) shareChallenge(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !d.sharingOn() {
		http.Error(w, "link expired or not found", http.StatusGone)
		return
	}
	u := requestScheme(r) + "://" + r.Host + "/s/" + id + "/verify"
	tmpl := map[string]any{
		"kind":       nip98Kind,
		"created_at": time.Now().Unix(),
		"tags":       [][]string{{"u", u}, {"method", http.MethodPost}, {"challenge", d.nonces.issue()}},
		"content":    "",
	}
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.Header().Set("H-Nostr-Sign", "/s/"+id+"/verify")
	w.Header().Set("H-Nostr-Method", "sign_event")
	w.Header().Set("H-Reswap", "none")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(signRequestBody(tmpl))
}

// shareVerify receives the signed event, checks it is the share's recipient, and
// issues a grant. Never establishes a member session.
func (d *Dashboard) shareVerify(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sh, ok := d.shares.Get(id)
	if !ok || !sh.Active(time.Now()) || !d.sharingOn() || sh.Recipient == "" {
		redirectHelm(w, "/s/"+id)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		redirectHelm(w, "/s/"+id+"?e=auth")
		return
	}
	pk, nonce, ok := verifyNIP98(r, body)
	if !ok || !d.nonces.consume(nonce) || pk != sh.Recipient {
		redirectHelm(w, "/s/"+id+"?e=auth")
		return
	}
	d.issueShareGrant(w, r, pk)
	redirectHelm(w, "/s/"+id)
}

package dashboard

import (
	"net/http"

	"hanami/internal/session"
)

// requireSession returns the session bound to the request's cookie, or writes a
// 403 ("sign in first") and reports false, the standard read-path guard.
func (d *Dashboard) requireSession(w http.ResponseWriter, r *http.Request) (*session.Session, bool) {
	sess := d.sessions.ForRequest(r)
	if sess == nil {
		http.Error(w, "Your session ended. Please sign in again.", http.StatusForbidden)
		return nil, false
	}
	return sess, true
}

// requirePost rejects non-POST requests (405), so a state-changing action can't
// be triggered by a GET (e.g. an <img src> the operator's browser auto-loads).
// The CSRF guard only vets unsafe methods, so mutations must be POST to be
// covered.
func requirePost(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	return true
}

// requireSigner returns the request's session only when it can sign (a bunker),
// otherwise writes a 403 naming the action ("sign in with a bunker to <verb>")
// and reports false, the standard write-path guard.
func (d *Dashboard) requireSigner(w http.ResponseWriter, r *http.Request, verb string) (*session.Session, bool) {
	sess := d.sessions.ForRequest(r)
	if sess == nil || sess.Signer == nil {
		http.Error(w, "Reconnect your Nostr signer to "+verb+".", http.StatusForbidden)
		return nil, false
	}
	return sess, true
}

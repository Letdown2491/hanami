package dashboard

import (
	"context"
	"net/http"
	"net/url"

	"hanami/internal/appdata"
	"hanami/internal/session"
)

// serverNamesCookie is the device-local cache of Blossom-server display names
// (url -> name, url-encoded). It's the source when app-data sync is off, and the
// instant fallback while the encrypted hanami/server-names record hydrates. Mirrors
// the prefs cookie: sync on => Nostr authoritative, sync off => this cookie only.
const serverNamesCookie = "hanami_srvnames"

func readServerNamesCookie(r *http.Request) map[string]string {
	out := map[string]string{}
	c, err := r.Cookie(serverNamesCookie)
	if err != nil {
		return out
	}
	v, err := url.ParseQuery(c.Value)
	if err != nil {
		return out
	}
	for u := range v {
		if name := v.Get(u); name != "" {
			out[u] = name
		}
	}
	return out
}

func writeServerNamesCookie(w http.ResponseWriter, names map[string]string) {
	v := url.Values{}
	for u, name := range names {
		if u != "" && name != "" {
			v.Set(u, name)
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name: serverNamesCookie, Value: v.Encode(), Path: "/",
		MaxAge: 365 * 24 * 60 * 60, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

// fetchServerNames loads and decrypts the user's Blossom-server display names from
// the encrypted hanami/server-names record. Guarded for a nil pool / relay-less or
// signer-less session (empty map). Encrypted-only: a legacy plaintext event won't
// decode and simply yields no names (the operator re-sets them once).
func (d *Dashboard) fetchServerNames(ctx context.Context, sess *session.Session) map[string]string {
	out := map[string]string{}
	if d.pool == nil || sess == nil || len(sess.Relays) == 0 {
		return out
	}
	_, dec := d.appdataCrypto(ctx, sess)
	evs := d.fetchAppData(ctx, sess.Relays, sess.Pubkey, appdata.NSServerNames)
	if ev := evs[appdata.NSServerNames]; ev != nil {
		_ = appdata.Parse(ev, dec, &out)
	}
	return out
}

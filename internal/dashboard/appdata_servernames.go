package dashboard

import (
	"net/http"
	"net/url"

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

// serverNamesOf resolves the Blossom-server display names to show: the encrypted
// hanami/server-names when sync is on, the local cookie when off (and the instant
// fallback while cold). Delegates to the shared appdata cache. sess is unused (the
// cache reads the session from r) but kept so the ~10 call sites stay unchanged.
func (d *Dashboard) serverNamesOf(r *http.Request, _ *session.Session) map[string]string {
	return d.serverNamesCache.effective(r)
}

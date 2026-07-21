package dashboard

import "net/http"

// effectivePrefs resolves the browsing prefs to render with: the hydrated hanami/prefs
// when app-data sync is on (so a change on another device follows you), else the local
// cookie, which is also the instant fallback while the pull is cold. See appdataCache.
func (d *Dashboard) effectivePrefs(r *http.Request) uiPrefs {
	return d.prefsCache.effective(r)
}

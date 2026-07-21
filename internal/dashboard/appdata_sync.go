package dashboard

import "net/http"

// appdataSyncCookie records whether THIS browser participates in the NIP-78 app-data
// layer: syncing prefs, server names, pinned favorites, and the migration marker under
// your npub so they follow you across devices. Default on; only "0" turns it off. It is
// device-local by necessity, it gates the app-data layer, so it can't be stored in it.
// The encrypted-drive key is deliberately NOT gated by this: that key is required to
// read your drive, not a convenience, so it is always fetched and stored.
const appdataSyncCookie = "hanami_sync"

// appdataSyncOn reports whether this browser should fetch and store app-data. Default
// on: an absent cookie (or any value other than "0") counts as on.
func (d *Dashboard) appdataSyncOn(r *http.Request) bool {
	c, err := r.Cookie(appdataSyncCookie)
	return err != nil || c.Value != "0"
}

// SetAppdataSync flips the app-data sync toggle for this browser (Settings ->
// Appearance). Off keeps prefs, server names, and pins on this device only and stops
// publishing them to your relays.
func (d *Dashboard) SetAppdataSync(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	if d.sessions.ForRequest(r) == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	val := "1"
	if r.PostFormValue("sync") == "0" {
		val = "0"
	}
	http.SetCookie(w, &http.Cookie{
		Name: appdataSyncCookie, Value: val, Path: "/",
		MaxAge: 365 * 24 * 60 * 60, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/settings?p=appearance", http.StatusSeeOther)
}

package dashboard

import "net/http"

// themeCookie holds the user's explicit light/dark override. Absent = follow the
// OS (prefers-color-scheme). Server-stamped onto <html data-theme> so there's no
// flash and no client JS — the same cookie-driven, HATEOAS approach as uploads.
const themeCookie = "hanami_theme"

// themeAttr returns "light", "dark", or "" (follow system) from the cookie.
func themeAttr(r *http.Request) string {
	c, err := r.Cookie(themeCookie)
	if err != nil {
		return ""
	}
	switch c.Value {
	case "light", "dark":
		return c.Value
	default:
		return ""
	}
}

// SetTheme records the appearance choice (light|dark|auto) in a cookie and
// returns to settings. "auto" clears the override.
func (d *Dashboard) SetTheme(w http.ResponseWriter, r *http.Request) {
	choice := r.PostFormValue("theme")
	switch choice {
	case "light", "dark":
		http.SetCookie(w, &http.Cookie{
			Name: themeCookie, Value: choice, Path: "/",
			MaxAge: 365 * 24 * 60 * 60, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		})
	default: // auto — clear the override
		http.SetCookie(w, &http.Cookie{Name: themeCookie, Value: "", Path: "/", MaxAge: -1})
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

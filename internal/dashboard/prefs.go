package dashboard

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// uiPrefs are the browsing defaults, view mode, sort field, direction, kept in
// a cookie so the library opens the way you last left it (sticky, per-browser,
// like the theme). URL params always override; an explicit param also updates
// the cookie so the choice sticks.
type uiPrefs struct {
	View       string `json:"view"`       // icons | list
	Sort       string `json:"sort"`       // name | recent | size | copies
	Dir        string `json:"dir"`        // asc | desc
	GridThumbs bool   `json:"gridThumbs"` // show image thumbnails in icon view
	ListThumbs bool   `json:"listThumbs"` // show image thumbnails in list view
	StripMeta  bool   `json:"stripMeta"`  // strip EXIF/metadata from JPEGs on upload
	ResizeMax  int    `json:"resizeMax"`  // downscale images past this long-edge (px) on upload; 0 = off
	Wallpaper  string `json:"wallpaper"`  // sha256 of the image shown as the desktop behind the window ("" = none)
	ShareMode  string `json:"shareMode"`  // default share recipient mode: anyone | npub
	ShareExp   string `json:"shareExp"`   // default share expiry preset: 1h | 1d | 7d | 30d | never
}

// defaultPrefs are the built-in browsing defaults, before any cookie or synced
// (hanami/prefs) override.
func defaultPrefs() uiPrefs {
	return uiPrefs{View: "icons", Sort: "name", Dir: "asc", GridThumbs: true, ListThumbs: true, StripMeta: true, ShareMode: "anyone", ShareExp: "7d"}
}

const prefsCookie = "hanami_prefs"

// sidebarCookie holds the comma-separated sidebar section keys the user has
// collapsed. Unlike prefsCookie it is NOT HttpOnly: enhance.js rewrites it on
// each fold/unfold so the choice is instant and survives the sidebar's re-render
// on navigation (the server reapplies it via readSidebarCollapsed on render).
const sidebarCookie = "hanami_sb"

// sidebarSections is the closed set of foldable sidebar groups; anything else in
// the cookie is ignored so a stale/hand-edited value can't inject template keys.
var sidebarSections = map[string]bool{"folders": true, "kinds": true, "servers": true, "peers": true}

// readSidebarCollapsed resolves which sidebar sections are folded.
func readSidebarCollapsed(r *http.Request) map[string]bool {
	out := map[string]bool{}
	c, err := r.Cookie(sidebarCookie)
	if err != nil {
		return out
	}
	for _, k := range strings.Split(c.Value, ",") {
		if k = strings.TrimSpace(k); sidebarSections[k] {
			out[k] = true
		}
	}
	return out
}

// sortMeta drives the sort control + validation, in menu order.
var sortMeta = []struct{ Key, Label string }{
	{"name", "Name"},
	{"recent", "Recent"},
	{"size", "Size"},
	{"copies", "Copies"},
}

// resizeOptions are the selectable max long-edge caps (px) for resize-on-upload;
// 0 (Off) is always valid too. 2560 is the recommended default cap.
var resizeOptions = []int{2048, 2560, 4096}

func validResize(n int) bool {
	for _, o := range resizeOptions {
		if o == n {
			return true
		}
	}
	return false
}

func validSort(s string) bool {
	for _, m := range sortMeta {
		if m.Key == s {
			return true
		}
	}
	return false
}

func sortLabel(s string) string {
	for _, m := range sortMeta {
		if m.Key == s {
			return m.Label
		}
	}
	return "Name"
}

// readPrefs resolves the stored browsing defaults (falling back to icons / name
// / ascending).
func readPrefs(r *http.Request) uiPrefs {
	p := defaultPrefs()
	if c, err := r.Cookie(prefsCookie); err == nil {
		v, _ := url.ParseQuery(c.Value)
		if s := v.Get("smode"); s == "anyone" || s == "npub" {
			p.ShareMode = s
		}
		if s := v.Get("sexp"); validShareExpiry(s) {
			p.ShareExp = s
		}
		if s := v.Get("view"); s == "list" || s == "icons" {
			p.View = s
		}
		if s := v.Get("sort"); validSort(s) {
			p.Sort = s
		}
		if s := v.Get("dir"); s == "asc" || s == "desc" {
			p.Dir = s
		}
		if v.Get("gthumb") == "0" {
			p.GridThumbs = false
		}
		if v.Get("lthumb") == "0" {
			p.ListThumbs = false
		}
		if v.Get("strip") == "0" {
			p.StripMeta = false
		}
		if n, err := strconv.Atoi(v.Get("resize")); err == nil && validResize(n) {
			p.ResizeMax = n
		}
		if s := v.Get("wp"); isSHA256(s) {
			p.Wallpaper = s
		}
	}
	return p
}

func boolBit(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func writePrefs(w http.ResponseWriter, p uiPrefs) {
	v := url.Values{"view": {p.View}, "sort": {p.Sort}, "dir": {p.Dir},
		"gthumb": {boolBit(p.GridThumbs)}, "lthumb": {boolBit(p.ListThumbs)}, "strip": {boolBit(p.StripMeta)}}
	if p.ResizeMax > 0 {
		v.Set("resize", strconv.Itoa(p.ResizeMax))
	}
	if p.Wallpaper != "" {
		v.Set("wp", p.Wallpaper)
	}
	if p.ShareMode == "anyone" || p.ShareMode == "npub" {
		v.Set("smode", p.ShareMode)
	}
	if validShareExpiry(p.ShareExp) {
		v.Set("sexp", p.ShareExp)
	}
	http.SetCookie(w, &http.Cookie{
		Name: prefsCookie, Value: v.Encode(), Path: "/",
		MaxAge: 365 * 24 * 60 * 60, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

// SetLayout saves browsing defaults from the settings Appearance pane.
func (d *Dashboard) SetLayout(w http.ResponseWriter, r *http.Request) {
	if d.sessions.ForRequest(r) == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	d.prefsCache.writeSynced(w, r, func(p uiPrefs) uiPrefs {
		if v := r.PostFormValue("view"); v == "list" || v == "icons" {
			p.View = v
		}
		if s := r.PostFormValue("sort"); validSort(s) {
			p.Sort = s
		}
		if dir := r.PostFormValue("dir"); dir == "asc" || dir == "desc" {
			p.Dir = dir
		}
		if v := r.PostFormValue("gthumb"); v == "0" || v == "1" {
			p.GridThumbs = v == "1"
		}
		if v := r.PostFormValue("lthumb"); v == "0" || v == "1" {
			p.ListThumbs = v == "1"
		}
		return p
	})
	http.Redirect(w, r, "/settings?p=appearance", http.StatusSeeOther)
}

// SetShareDefaults saves the per-user Share dialog defaults (recipient mode +
// expiry) from the Sharing settings pane.
func (d *Dashboard) SetShareDefaults(w http.ResponseWriter, r *http.Request) {
	if d.sessions.ForRequest(r) == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	d.prefsCache.writeSynced(w, r, func(p uiPrefs) uiPrefs {
		if v := r.PostFormValue("smode"); v == "anyone" || v == "npub" {
			p.ShareMode = v
		}
		if v := r.PostFormValue("sexp"); validShareExpiry(v) {
			p.ShareExp = v
		}
		return p
	})
	http.Redirect(w, r, "/settings?p=sharing", http.StatusSeeOther)
}

// SetUploads saves upload-processing defaults (metadata stripping, resizing).
func (d *Dashboard) SetUploads(w http.ResponseWriter, r *http.Request) {
	if d.sessions.ForRequest(r) == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	d.prefsCache.writeSynced(w, r, func(p uiPrefs) uiPrefs {
		if v := r.PostFormValue("strip"); v == "0" || v == "1" {
			p.StripMeta = v == "1"
		}
		if v := r.PostFormValue("resize"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && (n == 0 || validResize(n)) {
				p.ResizeMax = n
			}
		}
		return p
	})
	http.Redirect(w, r, "/settings?p=uploads", http.StatusSeeOther)
}

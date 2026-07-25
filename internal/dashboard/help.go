package dashboard

import "net/http"

// helpData drives the two-pane Help window. The only dynamic bits are the
// selected pane, admin gating (the Peers pane), the shared avatar dropdown, and
// theme/wallpaper for the page chrome; all copy is static.
type helpData struct {
	Pane         string
	IsAdmin      bool
	Theme        string
	WallpaperSha string
	BrowserSign  bool // session signs via the NIP-07 browser bridge → run signer.js (without this, sitting on Help left the signer offline)
	AcctNpub     string
	AcctNpubFull string
	AvatarVer    string
	ProfileName  string
}

// ServeHelp renders the Help page, a concise task-focused guide reachable from
// the account menu. Same window/layout as Settings, so it inherits the mobile
// drawer and logo-as-home toolbar.
func (d *Dashboard) ServeHelp(w http.ResponseWriter, r *http.Request) {
	sess := d.sessions.ForRequest(r)
	if sess == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	isAdmin := d.cfg.IsOwner(sess.Pubkey)
	pane := r.URL.Query().Get("p")
	switch pane {
	case "signin", "files", "sharing", "private", "storage", "relays", "troubleshooting":
		// valid
	case "peers":
		if !isAdmin {
			pane = "getting-started" // the peers guide is owner-only, same as its settings pane
		}
	default:
		pane = "getting-started"
	}
	avatarVer, profileName, npub, npubFull := d.acctMenuData(sess)
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.help.Execute(w, helpData{
		Pane:         pane,
		IsAdmin:      isAdmin,
		Theme:        themeAttr(r),
		WallpaperSha: d.effectivePrefs(r).Wallpaper,
		BrowserSign:  usesBrowserSigner(sess),
		AcctNpub:     npub,
		AcctNpubFull: npubFull,
		AvatarVer:    avatarVer,
		ProfileName:  profileName,
	})
}

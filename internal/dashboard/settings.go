package dashboard

import (
	"net"
	"net/http"
	"strconv"
	"strings"
)

// fipsPort extracts the port from listen_addr so the Peers pane can suggest the
// correct <npub>.fips:<port> URL instead of a hardcoded one; falls back to the
// recommended 8443 when the address carries no parseable port.
func fipsPort(listenAddr string) string {
	if _, port, err := net.SplitHostPort(listenAddr); err == nil && port != "" {
		return port
	}
	return "8443"
}

type listRow struct {
	URL   string
	Name  string // display name (servers only; "" = show the hostname)
	Host  string // hostname, the name-input placeholder (servers only)
	First bool
	Last  bool
}

func listRows(items []string) []listRow {
	rows := make([]listRow, len(items))
	for i, u := range items {
		rows[i] = listRow{URL: u, First: i == 0, Last: i == len(items)-1}
	}
	return rows
}

// serverRows are the relay-style rows plus each server's editable display name.
func serverRows(items []string, names map[string]string) []listRow {
	rows := listRows(items)
	for i := range rows {
		rows[i].Name = names[trimSlash(rows[i].URL)]
		rows[i].Host = hostOf(rows[i].URL)
	}
	return rows
}

// peerRow is one backup-peer row in the Settings > Peers pane, with the
// replication driver's last-known backup status.
type peerRow struct {
	Key          string // stable identity for edit/remove (URL or npub)
	Name         string
	Host         string
	Npub         string
	HasURL       bool   // backs up to this peer (outbound)
	HasKey       bool   // accepts this peer's backups (inbound)
	Pinned       bool   // config-seeded: shown but not UI-removable
	PresentLabel string // abbreviated for display (1.2M)
	TotalLabel   string
	Synced       bool // reachable and fully backed up
	OK           bool // reachable on the last pass
	Pending      bool // no pass reported yet (outbound peers only)
}

// gbString renders a byte quota as a decimal-GB number for a form input
// (1 GB = 1e9 bytes; "" = unlimited).
func gbString(bytes int64) string {
	if bytes <= 0 {
		return ""
	}
	return strconv.FormatFloat(float64(bytes)/1e9, 'g', -1, 64)
}

// gbBytes parses a decimal-GB form value into bytes (0/blank/negative = unlimited).
func gbBytes(form string) int64 {
	gb, _ := strconv.ParseFloat(strings.TrimSpace(form), 64)
	if gb < 0 {
		gb = 0
	}
	return int64(gb * 1e9)
}

func (d *Dashboard) peerRows() []peerRow {
	list := d.peerList()
	rows := make([]peerRow, len(list))
	for i, p := range list {
		r := peerRow{
			Key: p.Key(), Name: p.Name, Host: hostOf(p.URL),
			Npub: p.Npub, HasURL: p.URL != "", HasKey: p.Npub != "", Pinned: p.Pinned,
		}
		if p.URL != "" { // backup status applies only to outbound targets
			if st, ok := d.getPeerStatus(p.URL); ok {
				r.OK = st.Reachable
				r.PresentLabel, r.TotalLabel = abbrevCount(st.Present), abbrevCount(st.Total)
				r.Synced = st.synced()
			} else {
				r.Pending = true
			}
		}
		rows[i] = r
	}
	return rows
}

type settingsData struct {
	AcctNpub      string // shortened npub for the avatar dropdown
	AcctNpubFull  string // full npub, for the dropdown copy affordance
	AvatarVer     string // avatar dropdown (shared toolbar chrome)
	ProfileName   string
	Mode          string
	CanWrite      bool
	IsAdmin       bool // the session is the owner; gates instance-wide controls
	RelayRows     []listRow
	ServerRows    []listRow
	PeerRows      []peerRow
	InstanceNpub  string // node key, shown so the operator can whitelist it on a backup peer
	Err           string // "publish" → a failure banner
	BuiltinURL    string
	BuiltinWarn   bool // service_url looks local/unroutable to other clients
	ServiceURL    string
	ListenAddr    string
	FipsPort      string // listen_addr's port, for the <npub>.fips:<port> peer hint
	DataDir       string
	Members       []string
	AdminMembers  []memberRow // full whitelist for the owner-only Members pane
	PublicReads   bool
	ShowMigrate   bool // show the Bloom Migration row: an un-migrated operator, or a populated drive (for Reset / re-import)
	VaultDegraded bool // the durable vault failed to open; durability is off until fixed (shown in About)
	MemberCount   int

	// Sharing
	SharingEnabled bool          // master switch (owner control)
	PrefShareMode  string        // per-user default recipient mode: anyone | npub
	PrefShareExp   string        // per-user default expiry preset
	ShareExpOpts   []shareOption // expiry presets for the default-expiry select
	BlobCount      int
	TotalBytes     string

	// Durability
	Target        int
	TargetOptions []int
	LocationCount int
	ScrubInterval int        // current background-scrub interval in minutes (0 = off)
	ScrubOptions  []scrubOpt // selectable interval presets
	ScrubLabel    string     // human label for the current interval (read-only display)

	// About
	Version string
	Build   string // short VCS revision, or "" when unstamped

	Theme       string // data-theme for <html> ("" = follow system)
	ThemeChoice string // "auto" | "light" | "dark" for the segmented control
	Pane        string // active settings category
	BrowserSign bool   // session signs via the NIP-07 browser bridge → run signer.js

	// Layout defaults
	PrefView       string
	PrefSort       string
	PrefDir        string
	PrefGridThumbs bool
	PrefListThumbs bool
	PrefStripMeta  bool
	PrefResizeMax  int
	ResizeOptions  []int
	WallpaperSha   string // current desktop wallpaper ("" = none)
	SyncAppData    bool   // this browser syncs settings to the NIP-78 app-data layer
	SortMeta       []sortDef
}

type sortDef struct{ Key, Label string }

// memberRow is one whitelist entry for the owner-only Members pane.
type memberRow struct {
	Npub    string // shortened, for display
	Name    string // owner-assigned label, "" when unset
	Pubkey  string // hex, for the edit/remove forms
	Owner   bool
	Used    string // human-readable bytes owned
	Quota   string // human-readable quota, or "unlimited"
	QuotaGB string // quota in decimal GB for the form input, "" when unlimited
}

// scrubOpt is one background-scrub interval preset in the Storage pane.
type scrubOpt struct {
	Min   int // minutes (0 = off)
	Label string
}

// scrubOptions are the selectable background-scrub intervals.
func scrubOptions() []scrubOpt {
	return []scrubOpt{
		{0, "Off"},
		{30, "Every 30 min"},
		{60, "Every hour"},
		{180, "Every 3 hours"},
		{360, "Every 6 hours"},
		{720, "Every 12 hours"},
		{1440, "Every day"},
	}
}

// scrubLabel is the human label for an interval in minutes, matching a preset
// where possible and otherwise describing the raw value.
func scrubLabel(min int) string {
	for _, o := range scrubOptions() {
		if o.Min == min {
			return o.Label
		}
	}
	if min <= 0 {
		return "Off"
	}
	return "Every " + strconv.Itoa(min) + " min"
}

// SetScrubInterval updates the runtime background-scrub interval (owner-only).
func (d *Dashboard) SetScrubInterval(w http.ResponseWriter, r *http.Request) {
	if !d.requireOwnerRedirect(w, r, "/settings?p=storage") {
		return
	}
	if n, err := strconv.Atoi(r.PostFormValue("interval")); err == nil {
		d.setScrubInterval(n)
	}
	http.Redirect(w, r, "/settings?p=storage", http.StatusSeeOther)
}

// SetRedundancy updates the runtime redundancy target from the settings form.
func (d *Dashboard) SetRedundancy(w http.ResponseWriter, r *http.Request) {
	// Instance-wide durability target: owner-only (not a per-member setting).
	if !d.requireOwnerRedirect(w, r, "/settings?p=storage") {
		return
	}
	if n, err := strconv.Atoi(r.PostFormValue("target")); err == nil {
		d.setRedundancyTarget(n)
	}
	http.Redirect(w, r, "/settings?p=storage", http.StatusSeeOther)
}

// SettingsDurabilityMini lazily renders the durability counts for the settings storage
// pane. It's fetched on load by the pane, so the whole-library hydrate (slow on a bunker)
// never blocks the settings page from painting.
func (d *Dashboard) SettingsDurabilityMini(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	sum := d.libraryHealth(r.Context(), sess)
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.settings.ExecuteTemplate(w, "durability-mini", sum)
}

// SetPublicReads flips whether public files are fetchable by hash without a
// session (owner-only). Takes effect immediately on the GET /<sha> gate.
func (d *Dashboard) SetPublicReads(w http.ResponseWriter, r *http.Request) {
	if !d.requireOwnerRedirect(w, r, "/settings?p=sharing") {
		return
	}
	d.setPublicReads(r.PostFormValue("on") == "1")
	http.Redirect(w, r, "/settings?p=sharing", http.StatusSeeOther)
}

// SetSharing flips the share-links master switch (owner-only). When off, no new
// links can be created and existing /s/ links stop resolving.
func (d *Dashboard) SetSharing(w http.ResponseWriter, r *http.Request) {
	if !d.requireOwnerRedirect(w, r, "/settings?p=sharing") {
		return
	}
	d.setSharingEnabled(r.PostFormValue("on") == "1")
	http.Redirect(w, r, "/settings?p=sharing", http.StatusSeeOther)
}

// ServeSettings shows the signed-in user's discovered relays + Blossom servers
// and the server's own configuration, so discovery is visible and diagnosable.
func (d *Dashboard) ServeSettings(w http.ResponseWriter, r *http.Request) {
	sess := d.sessions.ForRequest(r)
	if sess == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	avatarVer, profileName, acctNpub, acctNpubFull := d.acctMenuData(sess)
	mode := "bunker (full signing)"
	if usesBrowserSigner(sess) {
		mode = "browser extension (NIP-07)"
	}
	isAdmin := d.cfg.IsOwner(sess.Pubkey)
	memberList := d.cfg.MemberList()
	members := make([]string, 0, len(memberList))
	for _, m := range memberList {
		members = append(members, shortNpub(m.Npub))
	}
	// The per-member usage/quota rows only render in the owner-only Members pane, so
	// skip the full-index UsageByOwner scan entirely for non-owners.
	var adminMembers []memberRow
	if isAdmin {
		usage := d.store.UsageByOwner()
		adminMembers = make([]memberRow, 0, len(memberList))
		for _, m := range memberList {
			row := memberRow{
				Npub:   shortNpub(m.Npub),
				Name:   m.Name,
				Pubkey: m.Pubkey,
				Owner:  m.Owner,
				Used:   humanBytes(usage[m.Pubkey]),
				Quota:  "unlimited",
			}
			if m.Quota > 0 {
				row.Quota = humanBytes(m.Quota)
				row.QuotaGB = gbString(m.Quota)
			}
			adminMembers = append(adminMembers, row)
		}
	}
	count, total := d.store.Stats()

	// Durability counts are loaded lazily (see /settings/durability-mini): computing them
	// needs the whole-library hydrate, which on a slow bunker would otherwise block the
	// entire settings page from painting.
	// The same "how many locations" the durability engine clamps to (built-in + remote
	// servers + synced peers), so the Settings count and the "effective target" note agree
	// with the durability panel instead of omitting peers.
	locations := d.locationCount(sess)
	theme := themeAttr(r)
	themeChoice := theme
	if themeChoice == "" {
		themeChoice = "auto"
	}
	showMigrate := d.migrateVisible(r.Context(), sess)
	pane := r.URL.Query().Get("p")
	switch pane {
	case "appearance", "uploads", "storage", "servers", "sharing", "relays", "about":
		// valid
	case "members", "peers":
		if !isAdmin {
			pane = "appearance" // members + peers admin is owner-only
		}
	case "migrate":
		if !showMigrate {
			pane = "appearance" // Bloom Migration surfaces only for an un-migrated or populated drive
		}
	default:
		pane = "appearance"
	}
	prefs := d.effectivePrefs(r)

	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.settings.Execute(w, settingsData{
		AcctNpub:      acctNpub,
		AcctNpubFull:  acctNpubFull,
		AvatarVer:     avatarVer,
		ProfileName:   profileName,
		Mode:          mode,
		CanWrite:      sess.CanUpload(),
		IsAdmin:       isAdmin,
		RelayRows:     listRows(sess.Relays),
		ServerRows:    serverRows(sess.Servers, d.serverNamesOf(r)),
		PeerRows:      d.peerRows(),
		InstanceNpub:  d.cfg.InstanceNpub(),
		Err:           r.URL.Query().Get("e"),
		BuiltinURL:    d.cfg.ServiceURL,
		BuiltinWarn:   strings.Contains(d.cfg.ServiceURL, "127.0.0.1") || strings.Contains(d.cfg.ServiceURL, "localhost") || strings.Contains(d.cfg.ServiceURL, "0.0.0.0"),
		ServiceURL:    d.cfg.ServiceURL,
		ListenAddr:    d.cfg.ListenAddr,
		FipsPort:      fipsPort(d.cfg.ListenAddr),
		DataDir:       d.cfg.DataDir,
		Members:       members,
		AdminMembers:  adminMembers,
		PublicReads:   d.cfg.AllowPublicReadsNow(),
		ShowMigrate:   showMigrate,
		VaultDegraded: d.vaultDegraded,
		MemberCount:   d.cfg.MemberCount(),

		SharingEnabled: d.sharingOn(),
		PrefShareMode:  prefs.ShareMode,
		PrefShareExp:   prefs.ShareExp,
		ShareExpOpts:   shareExpiryOptionList(),
		BlobCount:      count,
		TotalBytes:     humanBytes(total),

		Target:        d.redundancyTarget(),
		TargetOptions: []int{1, 2, 3, 4, 5, 6},
		LocationCount: locations,
		ScrubInterval: d.scrubIntervalMin(),
		ScrubOptions:  scrubOptions(),
		ScrubLabel:    scrubLabel(d.scrubIntervalMin()),

		Version: appVersion,
		Build:   buildRevision(),

		Theme:       theme,
		ThemeChoice: themeChoice,
		Pane:        pane,
		BrowserSign: usesBrowserSigner(sess),

		PrefView:       prefs.View,
		PrefSort:       prefs.Sort,
		PrefDir:        prefs.Dir,
		PrefGridThumbs: prefs.GridThumbs,
		PrefListThumbs: prefs.ListThumbs,
		PrefStripMeta:  prefs.StripMeta,
		PrefResizeMax:  prefs.ResizeMax,
		SyncAppData:    d.appdataSyncOn(r),
		ResizeOptions:  resizeOptions,
		WallpaperSha:   prefs.Wallpaper,
		SortMeta:       sortDefs(),
	})
}

func sortDefs() []sortDef {
	out := make([]sortDef, 0, len(sortMeta))
	for _, m := range sortMeta {
		out = append(out, sortDef{Key: m.Key, Label: m.Label})
	}
	return out
}

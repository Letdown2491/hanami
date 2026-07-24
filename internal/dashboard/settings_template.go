package dashboard

import "html/template"

// settingsFuncs: dict builds an inline map so the shared "reorder" sub-template
// can take multiple named args.
var settingsFuncs = template.FuncMap{
	"dict": func(kv ...any) map[string]any {
		m := make(map[string]any, len(kv)/2)
		for i := 0; i+1 < len(kv); i += 2 {
			if k, ok := kv[i].(string); ok {
				m[k] = kv[i+1]
			}
		}
		return m
	},
}

// settingsCSS: a macOS System Settings-style two-pane layout, a category
// sidebar and a wide content pane of grouped cards. Each setting is a full-width
// row (label + description on the left, control on the right), so the pane fills
// its width instead of stranding controls in the top-left.
const settingsCSS = `
.settings-nav{flex:0 0 200px}
.settings-nav .sb-item{gap:.6rem}
.settings-nav .gi{width:16px;height:16px;flex:0 0 auto;display:flex;align-items:center;justify-content:center;color:var(--muted)}
.settings-nav .gi svg{width:16px;height:16px;display:block}
.settings-nav .sb-item.on .gi{color:var(--accent)}
/* .pane / .pane-title / .pane-sub live in finder_css.go so both the settings pane
   and the library shell's Shared view (which reuses finderCSS) can render them. */

/* grouped card = header + full-width rows */
.scard{background:var(--panel);border:1px solid var(--line);border-radius:12px;overflow:hidden}
.scard-h{font-family:var(--mono);font-size:.64rem;text-transform:uppercase;letter-spacing:.08em;color:var(--muted);
  padding:.7rem 1.05rem .55rem;display:flex;align-items:baseline;justify-content:space-between;gap:1rem}
.scard-h .n{color:var(--accent)}
.scard-h .aside{font-size:.9em}
.srow{display:flex;align-items:center;justify-content:space-between;gap:1.5rem;padding:.75rem 1.05rem;border-top:1px solid var(--line)}
.srow.stack{flex-direction:column;align-items:stretch;gap:.6rem}
.srow-main{min-width:0}
.srow-label{font-size:.9rem}
.srow-desc{color:var(--muted);font-size:.78rem;margin-top:.15rem;line-height:1.45}
.srow-link{color:var(--accent);font-size:.86rem}
.srow-ctl{flex:0 0 auto;display:flex;align-items:center;gap:.5rem}
.srow-val{font-family:var(--mono);font-size:.82rem;color:var(--text);word-break:break-all}
.srow-none{color:var(--muted);font-size:.85rem}
.wp-preview{width:72px;height:44px;border-radius:6px;border:1px solid var(--line);object-fit:cover;display:block}
.scard-foot{padding:.7rem 1.05rem;border-top:1px solid var(--line);color:var(--muted);font-size:.79rem;line-height:1.5}
.scard-foot b{color:var(--text);font-weight:600}
.scard-foot em{color:var(--text);font-style:normal;font-weight:600}

.sinput{width:100%;font:inherit;font-size:.82rem;font-family:var(--mono);padding:.4rem .6rem;
  border:1px solid var(--line);border-radius:8px;background:var(--bg);color:var(--text)}
.sinput:focus{outline:2px solid var(--accent);outline-offset:1px;border-color:var(--accent)}

/* controls */
.seg{display:inline-flex;border:1px solid var(--line);border-radius:9px;overflow:hidden;background:var(--bg)}
.seg form{margin:0}
.seg button{font:inherit;font-size:.82rem;padding:.36rem .9rem;border:none;border-right:1px solid var(--line);
  background:none;color:var(--muted);cursor:pointer;transition:background .12s,color .12s;white-space:nowrap}
.seg form:last-child button,.seg>button:last-child{border-right:none}
.seg button:hover{color:var(--text)}
.seg button.on{background:var(--accent-soft);color:var(--accent)}
.sselect{font:inherit;font-size:.86rem;font-weight:600;padding:.3rem 1.9rem .3rem .6rem;border:1px solid var(--line);
  border-radius:8px;background:var(--bg);color:var(--text);cursor:pointer;-webkit-appearance:none;appearance:none;
  background-image:linear-gradient(45deg,transparent 50%,var(--muted) 50%),linear-gradient(135deg,var(--muted) 50%,transparent 50%);
  background-position:calc(100% - 15px) 55%,calc(100% - 10px) 55%;background-size:5px 5px,5px 5px;background-repeat:no-repeat}
.sselect:focus{outline:2px solid var(--accent);outline-offset:1px;border-color:var(--accent)}
.btn-go2{font:inherit;font-weight:600;font-size:.82rem;padding:.4rem .9rem;border:1px solid var(--accent-line);border-radius:8px;
  background:var(--accent-soft);color:var(--accent);cursor:pointer;white-space:nowrap}
.btn-go2:hover{background:var(--accent-soft-hi);border-color:var(--accent)}
.sbtn{font:inherit;font-size:.82rem;padding:.4rem .8rem;border:1px solid var(--line);border-radius:8px;background:var(--bg);
  color:var(--text);cursor:pointer;white-space:nowrap}
.sbtn:hover{background:var(--panel-2);border-color:var(--muted)}

/* durability mini + warnings */
.dura-mini{display:flex;gap:1rem;align-items:center;font-size:.82rem;color:var(--muted);flex-wrap:wrap}
.dura-mini b{color:var(--text);font-variant-numeric:tabular-nums}
.dura-mini .m{display:inline-flex;align-items:center;gap:.35rem}
.swarn{color:var(--accent);font-size:.8rem;line-height:1.5;margin:0}
.sbanner{color:var(--accent);font-size:.82rem;margin:0 0 .2rem}

/* editable lists (relays / servers) */
.elist{list-style:none;padding:0;margin:0}
.elist li{display:flex;align-items:center;gap:.6rem;padding:.5rem 1.05rem;border-top:1px solid var(--line);
  font-family:var(--mono);font-size:.82rem}
.elabel{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.srv-name{display:flex;gap:.3rem;margin:0;flex:0 0 auto;align-items:center}
.srv-name .sinput-name{width:9em;padding:.28rem .5rem}
.row-acts{display:flex;gap:.1rem;flex:0 0 auto}
.row-acts form{margin:0}
/* peers pane: name in front, host muted; each row shows live backup status; a
   pinned (config) peer shows a "config" badge instead of a Remove button. */
.pname{color:var(--text)}
.phost{color:var(--muted)}
.pstatus{display:flex;align-items:center;gap:.35rem;flex:0 0 auto;margin-right:.4rem}
.pstatus .dot{width:7px;height:7px;border-radius:2px;background:var(--muted);opacity:.4;flex:0 0 auto}
.pstatus .dot.up{background:var(--good);opacity:1}
.pstatus .dot.warn{background:var(--warn);opacity:1}
.ptag{font-family:var(--mono);font-size:.6rem;text-transform:uppercase;letter-spacing:.06em;color:var(--muted);border:1px solid var(--line);border-radius:5px;padding:.08rem .32rem}
.peer-form{display:flex;flex-direction:column;gap:.95rem;margin-top:.4rem}
.pf-label{display:flex;flex-direction:column;gap:.35rem;font-size:.85rem;color:var(--text)}
.pf-label .sinput{width:100%}
.pf-inline{display:flex;align-items:center;gap:.5rem}
.pf-inline .sinput-num{width:7rem;flex:0 0 auto}
.pf-unit{color:var(--muted);font-size:.82rem}
.pf-hint{font-size:.75rem;color:var(--muted);line-height:1.4}
.keyrow{display:flex;align-items:center;gap:.6rem;padding:.7rem 1.05rem}
.keyval{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-family:var(--mono);font-size:.8rem;color:var(--text)}
.ra-btn{width:24px;height:24px;padding:0;border:none;background:none;border-radius:6px;color:var(--muted);cursor:pointer;
  font-size:.9rem;line-height:1;display:inline-flex;align-items:center;justify-content:center;transition:background .12s,color .12s}
.ra-btn:hover:not(:disabled){background:var(--panel-2);color:var(--text)}
.ra-btn:disabled{opacity:.3;cursor:default}
.ra-del:hover:not(:disabled){background:var(--accent);color:#fff}
.add-row{display:flex;gap:.5rem;padding:.7rem 1.05rem;border-top:1px solid var(--line)}
.add-row .sinput{flex:1}
.mlist{list-style:none;padding:0;margin:0}
.mrow{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap;padding:.55rem 1.05rem;border-top:1px solid var(--line);
  font-family:var(--mono);font-size:.82rem}
.mrow .elabel{flex:0 1 auto}
.mrow .use{margin-left:auto;font-size:.72rem;color:var(--muted);white-space:nowrap}
.mrow .use b{color:var(--text);font-weight:600}
.mrow .aside{font-size:.72rem;color:var(--muted)}
.macts{display:flex;align-items:center;gap:.35rem;flex:0 0 auto}
.macts form{margin:0;display:flex;gap:.3rem;align-items:center}
.macts .sinput{width:5em;text-align:right}
.sbtn.danger{color:var(--accent)}
.sbtn.danger:hover{background:var(--accent);color:#fff;border-color:var(--accent)}
.sempty{color:var(--muted);font-style:italic;font-size:.83rem;padding:.7rem 1.05rem;border-top:1px solid var(--line)}
`

// Settings-sidebar icons (16px line-art, currentColor).
const (
	icGeneral = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="5.4" r="2.6"/><path d="M2.7 13.4a5.3 5.3 0 0 1 10.6 0"/></svg>`
	// icAppearance: a half-filled circle, the conventional theme/appearance glyph.
	icAppearance = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3"><circle cx="8" cy="8" r="5.6"/><path d="M8 2.4a5.6 5.6 0 0 1 0 11.2z" fill="currentColor" stroke="none"/></svg>`
	icUploads    = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"><path d="M8 10.5V3.2M5 6l3-3 3 3"/><path d="M3 11.5v1a1 1 0 0 0 1 1h8a1 1 0 0 0 1-1v-1"/></svg>`
	// icStorage: a database cylinder (durability / where files are kept safe).
	icStorage = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linejoin="round"><ellipse cx="8" cy="3.8" rx="5" ry="2"/><path d="M3 3.8v8.4c0 1.1 2.24 2 5 2s5-.9 5-2V3.8"/><path d="M3 8c0 1.1 2.24 2 5 2s5-.9 5-2"/></svg>`
	// icServers: a two-slot server rack (your Blossom storage endpoints).
	icServers = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3"><rect x="2.5" y="3.2" width="11" height="4" rx="1"/><rect x="2.5" y="8.8" width="11" height="4" rx="1"/><circle cx="5" cy="5.2" r=".55" fill="currentColor" stroke="none"/><circle cx="5" cy="10.8" r=".55" fill="currentColor" stroke="none"/></svg>`
	icRelays  = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"><circle cx="8" cy="8" r="1.5" fill="currentColor" stroke="none"/><path d="M4.6 4.6a4.8 4.8 0 0 0 0 6.8M11.4 4.6a4.8 4.8 0 0 1 0 6.8"/></svg>`
	// icAbout: an info (i) circle, for the read-only instance-info pane.
	icAbout   = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="6"/><path d="M8 7.4v3.8"/><circle cx="8" cy="4.9" r=".55" fill="currentColor" stroke="none"/></svg>`
	icMembers = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"><circle cx="6" cy="5.5" r="2.2"/><path d="M1.8 12.6a4.3 4.3 0 0 1 8.4 0"/><path d="M10.6 3.7a2.2 2.2 0 0 1 0 4.1M11 12.6a4.3 4.3 0 0 0-1.1-2.8"/></svg>`
	icSharing = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"><circle cx="4.2" cy="8" r="1.9"/><circle cx="11.4" cy="4.2" r="1.9"/><circle cx="11.4" cy="11.8" r="1.9"/><path d="M5.9 7.1 9.7 5.1M5.9 8.9l3.8 2"/></svg>`
	icPeers   = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"><rect x="2.2" y="2.4" width="4.6" height="4.6" rx="1"/><rect x="9.2" y="9" width="4.6" height="4.6" rx="1"/><path d="M6.8 4.7h3a1.4 1.4 0 0 1 1.4 1.4V9"/></svg>`
	// icMigrate: an arrow descending into a tray (import into the drive).
	icMigrate = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2v7"/><path d="M5 6.5 8 9.5 11 6.5"/><path d="M2.8 11.4v1.4a1 1 0 0 0 1 1h8.4a1 1 0 0 0 1-1v-1.4"/></svg>`
)

var settingsHTML = htmlHead(styleCSS+finderCSS+settingsCSS) + wallpaperStyleBlock + `
{{if .BrowserSign}}<meta name="hanami-browser-signer" content="1">{{end}}
<div class="finder" h-boost>
  <input type="checkbox" id="nav-open" class="nav-toggle" hidden aria-hidden="true">
  <label for="nav-open" class="nav-scrim" aria-hidden="true"></label>
  <div class="toolbar">
    <label for="nav-open" class="hamburger" title="Menu" aria-label="Open settings navigation">{{icoMenu}}</label>
    <a class="brand" href="/" title="hanami" aria-label="hanami, home">` + brandSVG + `</a>
    <nav class="crumbs"><span class="here">Settings</span></nav>
    <div class="tools">` + acctMenuHTML + `</div>
  </div>

  <div class="split">
    <aside class="sidebar settings-nav">
      <div class="sb-sec">Settings</div>
      <a class="sb-item {{if eq .Pane "appearance"}}on{{end}}" href="/settings?p=appearance"><span class="gi">` + icAppearance + `</span>Appearance</a>
      <a class="sb-item {{if eq .Pane "uploads"}}on{{end}}" href="/settings?p=uploads"><span class="gi">` + icUploads + `</span>Uploads</a>
      <a class="sb-item {{if eq .Pane "storage"}}on{{end}}" href="/settings?p=storage"><span class="gi">` + icStorage + `</span>Storage</a>
      <a class="sb-item {{if eq .Pane "servers"}}on{{end}}" href="/settings?p=servers"><span class="gi">` + icServers + `</span>Servers</a>
      <a class="sb-item {{if eq .Pane "relays"}}on{{end}}" href="/settings?p=relays"><span class="gi">` + icRelays + `</span>Relays</a>
      <a class="sb-item {{if eq .Pane "sharing"}}on{{end}}" href="/settings?p=sharing"><span class="gi">` + icSharing + `</span>Sharing</a>
      {{if .IsAdmin}}<a class="sb-item {{if eq .Pane "members"}}on{{end}}" href="/settings?p=members"><span class="gi">` + icMembers + `</span>Members</a>{{end}}
      {{if .IsAdmin}}<a class="sb-item {{if eq .Pane "peers"}}on{{end}}" href="/settings?p=peers"><span class="gi">` + icPeers + `</span>Peers</a>{{end}}
      {{if .ShowMigrate}}<a class="sb-item {{if eq .Pane "migrate"}}on{{end}}" href="/settings?p=migrate"><span class="gi">` + icMigrate + `</span>Bloom Migration</a>{{end}}
      <a class="sb-item {{if eq .Pane "about"}}on{{end}}" href="/settings?p=about"><span class="gi">` + icAbout + `</span>About</a>
    </aside>

    <main class="main">
      <div class="pane">
      {{if eq .Pane "appearance"}}
        <h2 class="pane-title">Appearance</h2>
        <div class="pane-sub">How your library looks and opens by default. You can always change view and sort from the toolbar.</div>
        <div class="scard">
          <div class="scard-h">Theme</div>
          <div class="srow">
            <div class="srow-main"><div class="srow-label">Theme</div><div class="srow-desc">Auto follows your system.</div></div>
            <div class="srow-ctl"><div class="seg">
              <form method="post" action="/settings/theme" h-boost="false"><input type="hidden" name="theme" value="auto"><button type="submit" class="{{if eq .ThemeChoice "auto"}}on{{end}}">Auto</button></form>
              <form method="post" action="/settings/theme" h-boost="false"><input type="hidden" name="theme" value="light"><button type="submit" class="{{if eq .ThemeChoice "light"}}on{{end}}">Light</button></form>
              <form method="post" action="/settings/theme" h-boost="false"><input type="hidden" name="theme" value="dark"><button type="submit" class="{{if eq .ThemeChoice "dark"}}on{{end}}">Dark</button></form>
            </div></div>
          </div>
        </div>

        <div class="scard">
          <div class="scard-h">Browsing</div>
          <div class="srow">
            <div class="srow-label">Default view</div>
            <div class="srow-ctl"><div class="seg">
              <form method="post" action="/settings/layout" h-boost="false"><input type="hidden" name="view" value="icons"><button type="submit" class="{{if eq .PrefView "icons"}}on{{end}}">Icons</button></form>
              <form method="post" action="/settings/layout" h-boost="false"><input type="hidden" name="view" value="list"><button type="submit" class="{{if eq .PrefView "list"}}on{{end}}">List</button></form>
            </div></div>
          </div>
          <div class="srow">
            <div class="srow-label">Default sort</div>
            <div class="srow-ctl"><div class="seg">{{range .SortMeta}}<form method="post" action="/settings/layout" h-boost="false"><input type="hidden" name="sort" value="{{.Key}}"><button type="submit" class="{{if eq $.PrefSort .Key}}on{{end}}">{{.Label}}</button></form>{{end}}</div></div>
          </div>
          <div class="srow">
            <div class="srow-label">Direction</div>
            <div class="srow-ctl"><div class="seg">
              <form method="post" action="/settings/layout" h-boost="false"><input type="hidden" name="dir" value="asc"><button type="submit" class="{{if eq .PrefDir "asc"}}on{{end}}">Ascending ↑</button></form>
              <form method="post" action="/settings/layout" h-boost="false"><input type="hidden" name="dir" value="desc"><button type="submit" class="{{if eq .PrefDir "desc"}}on{{end}}">Descending ↓</button></form>
            </div></div>
          </div>
        </div>
        <div class="scard">
          <div class="scard-h">Image previews</div>
          <div class="srow">
            <div class="srow-main"><div class="srow-label">Icon view thumbnails</div><div class="srow-desc">Off shows glyphs and skips proxying each image.</div></div>
            <div class="srow-ctl">{{template "onoff" dict "Action" "/settings/layout" "Name" "gthumb" "On" .PrefGridThumbs}}</div>
          </div>
          <div class="srow">
            <div class="srow-main"><div class="srow-label">List view thumbnails</div></div>
            <div class="srow-ctl">{{template "onoff" dict "Action" "/settings/layout" "Name" "lthumb" "On" .PrefListThumbs}}</div>
          </div>
        </div>
        <div class="scard scard-desktop">
          <div class="scard-h">Desktop</div>
          <div class="srow">
            <div class="srow-main"><div class="srow-label">Wallpaper</div><div class="srow-desc">{{if .WallpaperSha}}An image is set as the backdrop behind the window.{{else}}Set any image as the backdrop from its ⋯ menu → “Set as wallpaper”.{{end}}</div></div>
            <div class="srow-ctl">{{if .WallpaperSha}}<img class="wp-preview" src="/wallpaper?sha={{.WallpaperSha}}" alt="Current wallpaper" width="72" height="44"><form method="post" action="/app/wallpaper-clear" h-boost="false"><input type="hidden" name="back" value="/settings?p=appearance"><button type="submit" class="sbtn">Clear</button></form>{{else}}<span class="srow-none">None</span>{{end}}</div>
          </div>
        </div>
        <div class="scard">
          <div class="scard-h">Sync</div>
          <div class="srow">
            <div class="srow-main"><div class="srow-label">Sync settings across devices</div><div class="srow-desc">Store your view, sort, server names, and pinned favorites encrypted on your relays, so they follow your account instead of this browser. Off keeps them on this device only.</div></div>
            <div class="srow-ctl">{{template "onoff" dict "Action" "/settings/appdata-sync" "Name" "sync" "On" .SyncAppData}}</div>
          </div>
        </div>

      {{else if eq .Pane "uploads"}}
        <h2 class="pane-title">Uploads</h2>
        <div class="pane-sub">Processing applied to files before they're stored.</div>
        <div class="scard">
          <div class="scard-h">Privacy</div>
          <div class="srow">
            <div class="srow-main"><div class="srow-label">Strip image metadata</div><div class="srow-desc">Removes GPS, camera model, and timestamps from JPEGs. Lossless, the image is untouched.</div></div>
            <div class="srow-ctl">{{template "onoff" dict "Action" "/settings/uploads" "Name" "strip" "On" .PrefStripMeta}}</div>
          </div>
        </div>
        <div class="scard">
          <div class="scard-h">Images</div>
          <div class="srow">
            <div class="srow-main"><div class="srow-label">Resize large images</div><div class="srow-desc">Downscale images past this on their longest edge and re-encode to save space. Lossy and one-way: the original isn't kept (JPEG/PNG only). Off keeps originals untouched.</div></div>
            <div class="srow-ctl"><form method="post" action="/settings/uploads" h-boost="false"><select class="sselect" name="resize" data-autosubmit aria-label="Resize large images">
              <option value="0"{{if eq .PrefResizeMax 0}} selected{{end}}>Off</option>
              {{range .ResizeOptions}}<option value="{{.}}"{{if eq . $.PrefResizeMax}} selected{{end}}>{{.}} px</option>{{end}}
            </select></form></div>
          </div>
        </div>

      {{else if eq .Pane "sharing"}}
        <h2 class="pane-title">Sharing</h2>
        <div class="pane-sub">Share links let anyone you choose view a file or folder through this server, with optional expiry, revoke, or an npub gate. Public files are also fetchable directly by their hash.</div>
        {{if .IsAdmin}}
        <div class="scard">
          <div class="scard-h">Instance <span class="aside">applies to everyone</span></div>
          <div class="srow">
            <div class="srow-main"><div class="srow-label">Public files readable by hash</div><div class="srow-desc">When on, anyone with a file's hash can fetch it from this server without signing in. Off makes every read member-gated.</div></div>
            <div class="srow-ctl">{{template "onoff" dict "Action" "/settings/public-reads" "Name" "on" "On" .PublicReads}}</div>
          </div>
          <div class="srow">
            <div class="srow-main"><div class="srow-label">Allow share links</div><div class="srow-desc">The master switch for server-mediated sharing. Off hides every Share action and stops existing links from resolving.</div></div>
            <div class="srow-ctl">{{template "onoff" dict "Action" "/settings/sharing" "Name" "on" "On" .SharingEnabled}}</div>
          </div>
        </div>
        {{end}}
        <div class="scard">
          <div class="scard-h">Share dialog defaults</div>
          <div class="srow">
            <div class="srow-main"><div class="srow-label">Default recipient</div><div class="srow-desc">What the Share dialog pre-selects when you create a link.</div></div>
            <div class="srow-ctl"><div class="seg">
              <form method="post" action="/settings/share-defaults" h-boost="false"><input type="hidden" name="smode" value="anyone"><button type="submit" class="{{if ne .PrefShareMode "npub"}}on{{end}}">Anyone</button></form>
              <form method="post" action="/settings/share-defaults" h-boost="false"><input type="hidden" name="smode" value="npub"><button type="submit" class="{{if eq .PrefShareMode "npub"}}on{{end}}">Specific person</button></form>
            </div></div>
          </div>
          <div class="srow">
            <div class="srow-main"><div class="srow-label">Default expiry</div><div class="srow-desc">How long a new link lasts unless you change it.</div></div>
            <div class="srow-ctl"><form method="post" action="/settings/share-defaults" h-boost="false"><select class="sselect" name="sexp" data-autosubmit aria-label="Default link expiry">{{range .ShareExpOpts}}<option value="{{.Value}}"{{if eq .Value $.PrefShareExp}} selected{{end}}>{{.Label}}</option>{{end}}</select></form></div>
          </div>
          <div class="srow"><a class="srow-link" href="/shares" h-boost="false">Manage your shared links →</a></div>
        </div>

      {{else if eq .Pane "storage"}}
        <h2 class="pane-title">Storage</h2>
        <div class="pane-sub">How safely your files are kept: the redundancy target and this instance's built-in store.</div>
        <div class="scard">
          <div class="scard-h">Redundancy <span class="aside">{{.LocationCount}} location{{if ne .LocationCount 1}}s{{end}}</span></div>
          <div class="srow">
            <div class="srow-main"><div class="dura-mini" h-get="/settings/durability-mini" h-trigger="load" h-target="this" h-swap="inner"><span class="dura-sub">checking…</span></div></div>
            {{if .CanWrite}}<div class="srow-ctl"><button class="btn-go2" type="button" h-get="/durability" h-target="#modal" h-swap="inner">Check &amp; repair…</button></div>{{end}}
          </div>
          {{if .CanWrite}}<div class="srow">
            <div class="srow-main"><div class="srow-label">Aim to keep every file on</div><div class="srow-desc">A target of how many places each file should live. It's capped at what you actually have (built-in store + your servers + backup peers), so a file on every place you have reads as safe. A higher target means more copies and more local disk.{{if gt .Target .LocationCount}} Right now you have {{.LocationCount}} location{{if ne .LocationCount 1}}s{{end}}, so the effective target is {{.LocationCount}} until you add more servers or peers.{{end}}</div></div>
            <div class="srow-ctl">{{if .IsAdmin}}<form method="post" action="/settings/durability" h-boost="false"><select class="sselect" name="target" data-autosubmit aria-label="Redundancy target">{{range .TargetOptions}}<option value="{{.}}"{{if eq . $.Target}} selected{{end}}>{{.}} location{{if ne . 1}}s{{end}}</option>{{end}}</select></form>{{else}}<span class="srow-val">{{.Target}} location{{if ne .Target 1}}s{{end}}</span>{{end}}</div>
          </div>
          <div class="srow">
            <div class="srow-main"><div class="srow-label">Background check</div><div class="srow-desc">How often hanami re-verifies copies and tops up anything below target on its own, so counts stay accurate without a manual run.</div></div>
            <div class="srow-ctl">{{if .IsAdmin}}<form method="post" action="/settings/scrub-interval" h-boost="false"><select class="sselect" name="interval" data-autosubmit aria-label="Background check interval">{{range .ScrubOptions}}<option value="{{.Min}}"{{if eq .Min $.ScrubInterval}} selected{{end}}>{{.Label}}</option>{{end}}</select></form>{{else}}<span class="srow-val">{{.ScrubLabel}}</span>{{end}}</div>
          </div>{{end}}
        </div>
        <div class="scard">
          <div class="scard-h">This server <span class="aside">built-in</span></div>
          <div class="srow"><div class="srow-label">{{.BuiltinURL}}</div><div class="srow-ctl srow-val">{{.BlobCount}} blobs · {{.TotalBytes}}</div></div>
          <div class="srow"><div class="srow-main"><div class="srow-label">Thumbnail cache</div><div class="srow-desc">Cached previews on disk. Cleared caches regenerate on demand.</div></div><div class="srow-ctl">{{if .IsAdmin}}<form method="post" action="/settings/clear-thumbs" h-boost="false"><button class="sbtn" type="submit">Clear cache</button></form>{{end}}</div></div>
          {{if .BuiltinWarn}}<div class="scard-foot"><span class="swarn">⚠ service_url points at a local address, blob URLs won't be reachable by other clients. Set it to your public/Tailscale URL in config.toml.</span></div>{{end}}
        </div>

      {{else if eq .Pane "servers"}}
        <h2 class="pane-title">Servers</h2>
        <div class="pane-sub">Your Blossom servers (kind 10063). Your files are copied across all of these; the top server is used first for repairs and as the primary link. Changes republish your kind:10063 list.</div>
        {{if eq .Err "publish"}}<div class="sbanner">Couldn't publish to your relays, the change wasn't saved.</div>{{end}}
        <div class="scard">
          <div class="scard-h">Your Blossom servers <span class="aside">kind 10063 · top server preferred</span></div>
          {{if .ServerRows}}<ul class="elist">{{range .ServerRows}}<li><span class="elabel">{{.URL}}</span>{{if $.CanWrite}}<form class="srv-name" method="post" action="/settings/server-name" h-boost="false"><input type="hidden" name="url" value="{{.URL}}"><input class="sinput sinput-name" name="name" value="{{.Name}}" placeholder="{{.Host}}" maxlength="60" autocomplete="off" spellcheck="false" title="Display name for this server ({{.Host}})"><button class="sbtn" type="submit">Name</button></form><span class="row-acts">{{template "reorder" dict "Action" "/settings/servers" "URL" .URL "First" .First "Last" .Last}}</span>{{end}}</li>{{end}}</ul>{{else}}<p class="sempty">None yet. Add your first Blossom server below.</p>{{end}}
          {{if .CanWrite}}<form class="add-row" method="post" action="/settings/servers" h-boost="false"><input type="hidden" name="action" value="add"><input class="sinput" name="url" placeholder="https://blossom.example.com" autocomplete="off" spellcheck="false"><button class="sbtn" type="submit">Add</button></form>{{else}}<p class="sempty">Sign in with a bunker to edit your servers.</p>{{end}}
        </div>

      {{else if eq .Pane "relays"}}
        <h2 class="pane-title">Relays</h2>
        <div class="pane-sub">Your Nostr relays (NIP-65). hanami reads your folders, private list, and server list from these. Changes republish your <span class="mono">kind:10002</span>.</div>
        {{if eq .Err "publish"}}<div class="sbanner">Couldn't publish to your relays, the change wasn't saved.</div>{{end}}
        <div class="scard">
          <div class="scard-h">Your relays <span class="aside">NIP-65</span></div>
          {{if .RelayRows}}<ul class="elist">{{range .RelayRows}}<li><span class="elabel">{{.URL}}</span>{{if $.CanWrite}}<span class="row-acts">{{template "reorder" dict "Action" "/settings/relays" "URL" .URL "First" .First "Last" .Last}}</span>{{end}}</li>{{end}}</ul>{{else}}<p class="sempty">None yet. Add one below to get started.</p>{{end}}
          {{if .CanWrite}}<form class="add-row" method="post" action="/settings/relays" h-boost="false"><input type="hidden" name="action" value="add"><input class="sinput" name="url" placeholder="wss://relay.example.com" autocomplete="off" spellcheck="false"><button class="sbtn" type="submit">Add</button></form>
          <div class="scard-foot"><form method="post" action="/app/resync" h-boost="false"><button class="sbtn" type="submit">Re-sync from relays</button></form></div>{{else}}<p class="sempty">Sign in with a bunker to edit your relays.</p>{{end}}
        </div>

      {{else if eq .Pane "members"}}
        <h2 class="pane-title">Members</h2>
        <div class="pane-sub">Whitelisted npubs. Each can sign in and gets its own isolated space; the owner is the admin and can't be removed.</div>
        {{if eq .Err "member-add"}}<div class="sbanner">Couldn't add that npub, check it's a valid npub1… and isn't already a member.</div>{{end}}
        <div class="scard">
          <div class="scard-h">Whitelist <span class="n">{{.MemberCount}}</span></div>
          <ul class="mlist">{{range .AdminMembers}}<li class="mrow"><span class="elabel">{{if .Name}}<span class="pname">{{.Name}}</span> {{end}}<span class="phost mono">{{.Npub}}</span></span>{{if .Owner}}<span class="use"><b>{{.Used}}</b> used</span><span class="aside">owner</span>{{else}}<span class="use"><b>{{.Used}}</b> / {{.Quota}}</span><span class="macts"><button class="sbtn" type="button" h-get="/member-modal?pubkey={{.Pubkey}}" h-target="#modal" h-swap="inner">Edit</button><form method="post" action="/settings/members-remove" h-boost="false" h-confirm="Remove this member? They keep their files but lose access."><input type="hidden" name="pubkey" value="{{.Pubkey}}"><input type="hidden" name="mode" value="keep"><button class="sbtn" type="submit">Remove</button></form><form method="post" action="/settings/members-remove" h-boost="false" h-confirm="Purge this member? They lose access and every file only they own is deleted. This can't be undone."><input type="hidden" name="pubkey" value="{{.Pubkey}}"><input type="hidden" name="mode" value="purge"><button class="sbtn danger" type="submit">Purge</button></form></span>{{end}}</li>{{end}}</ul>
          <div class="add-row"><button class="sbtn" type="button" h-get="/member-modal" h-target="#modal" h-swap="inner">＋ Add member</button></div>
        </div>

      {{else if eq .Pane "peers"}}
        <h2 class="pane-title">Peers</h2>
        <div class="pane-sub">Other instances you federate with, kept private and separate from your public server list. A peer's <b>URL</b> is where this instance backs up to; its <b>node key</b> is the identity whose backups this instance accepts. Peers are a backup tier only, not browse locations.</div>
        {{if eq .Err "publish"}}<div class="sbanner">Couldn't save that peer. Give a valid http(s) URL and/or a valid npub1… node key.</div>{{end}}
        <div class="scard">
          <div class="scard-h">This instance's node key <span class="aside">give this to a peer so it accepts your backups</span></div>
          <div class="keyrow"><code id="peerkey" class="keyval">{{.InstanceNpub}}</code><button class="sbtn" type="button" data-copy="#peerkey">Copy</button></div>
          <div class="scard-foot">Over a <b>FIPS</b> mesh, this instance's address is <code id="fipsaddr">{{.InstanceNpub}}.fips</code>, and a peer adds it with URL <code>http://{{.InstanceNpub}}.fips:{{.FipsPort}}</code>. <code>.fips</code> hosts are auto-allowed, no <code>allowed_hosts</code> entry needed.</div>
        </div>
        <div class="scard">
          <div class="scard-h">Peers <span class="n">{{len .PeerRows}}</span></div>
          {{if .PeerRows}}<ul class="elist">{{range .PeerRows}}<li><span class="elabel">{{if .Name}}<span class="pname">{{.Name}}</span> {{end}}<span class="phost">{{if .HasURL}}{{.Host}}{{else}}inbound only{{end}}</span></span><span class="pstatus">{{if .HasURL}}{{if .Pending}}<span class="aside">pending…</span>{{else}}<span class="dot {{if .Synced}}up{{else if .OK}}warn{{end}}"></span><span class="aside">{{if .OK}}{{.PresentLabel}}/{{.TotalLabel}} backed up{{else}}unreachable{{end}}</span>{{end}}{{end}}{{if .HasKey}}<span class="ptag" title="Accepts backups signed by {{.Npub}}">accepts ↓</span>{{end}}</span><span class="row-acts">{{if .Pinned}}<span class="ptag" title="Set in this server's config file; edit it there">config</span>{{else}}<button class="sbtn" type="button" h-get="/peer-modal?key={{.Key | urlquery}}" h-target="#modal" h-swap="inner">Edit</button><form method="post" action="/settings/peers" h-boost="false" h-confirm="Remove this peer? Its backup copies are left in place."><input type="hidden" name="action" value="remove"><input type="hidden" name="key" value="{{.Key}}"><button class="sbtn" type="submit">Remove</button></form>{{end}}</span></li>{{end}}</ul>{{else}}<p class="sempty">No peers yet. Add one below.</p>{{end}}
          <div class="add-row"><button class="sbtn" type="button" h-get="/peer-modal" h-target="#modal" h-swap="inner">＋ Add peer</button></div>
        </div>

      {{else if eq .Pane "migrate"}}
        <h2 class="pane-title">Bloom Migration</h2>
        <div class="pane-sub">Bring a library made with Bloom into hanami's new encrypted drive.</div>
        <div class="scard">
          <div class="scard-h">Encrypted drive</div>
          <div class="srow"><div class="srow-main"><div class="srow-label">Import into the encrypted drive</div><div class="srow-desc">Import your Bloom library, folders, files, and structure, into hanami's encrypted drive, so your folder names and layout live encrypted on your relays instead of as public events. One-way and non-destructive: imported items no longer sync back to Bloom, but your Bloom originals are left untouched.</div></div><div class="srow-ctl"><button class="sbtn" type="button" h-get="/migrate-private" h-target="#modal" h-swap="inner">Import…</button></div></div>
        </div>

      {{else if eq .Pane "about"}}
        <h2 class="pane-title">About</h2>
        <div class="pane-sub">This instance's configuration and version. The config values are read from config.toml; edit the file and restart to change them.</div>
        {{if .VaultDegraded}}<div class="scard"><div class="scard-h" style="color:var(--warn)">⚠ Durability degraded</div><div class="srow"><div class="srow-main"><div class="srow-desc">The durable event vault could not be opened, so this instance is running with a temporary in-memory vault. Your drive index and private-file keys are <b>not being backed up locally</b> right now; they live only on your relays until this is fixed. Check that <code>{{.DataDir}}</code> is writable and restart. The server log has the exact error.</div></div></div></div>{{end}}
        <div class="scard">
          <div class="scard-h">Server config <span class="aside">config.toml</span></div>
          <div class="srow"><div class="srow-label">service_url</div><div class="srow-val">{{.ServiceURL}}</div></div>
          <div class="srow"><div class="srow-label">listen_addr</div><div class="srow-val">{{.ListenAddr}}</div></div>
          <div class="srow"><div class="srow-label">data_dir</div><div class="srow-val">{{.DataDir}}</div></div>
          <div class="srow"><div class="srow-label">public reads</div><div class="srow-val">{{.PublicReads}}</div></div>
          <div class="srow"><div class="srow-label">members</div><div class="srow-val">{{if .Members}}{{range $i, $m := .Members}}{{if $i}}, {{end}}{{$m}}{{end}}{{else}}none, uploads disabled{{end}}</div></div>
        </div>
        <div class="scard">
          <div class="scard-h">Version <span class="aside">hanami</span></div>
          <div class="srow"><div class="srow-label">version</div><div class="srow-val">{{.Version}}{{if .Build}} <span class="mono">({{.Build}})</span>{{end}}</div></div>
          <div class="srow"><div class="srow-label">signing</div><div class="srow-val">{{.Mode}}</div></div>
        </div>
      {{end}}
      </div>
    </main>
  </div>
</div>
<div id="modal"></div>
<div class="toast" h-error role="status" aria-live="assertive"></div>
` + helmFoot + `
{{define "onoff"}}<div class="seg"><form method="post" action="{{.Action}}" h-boost="false"><input type="hidden" name="{{.Name}}" value="1"><button type="submit" class="{{if .On}}on{{end}}">On</button></form><form method="post" action="{{.Action}}" h-boost="false"><input type="hidden" name="{{.Name}}" value="0"><button type="submit" class="{{if not .On}}on{{end}}">Off</button></form></div>{{end}}
{{define "reorder"}}<form method="post" action="{{.Action}}" h-boost="false"><input type="hidden" name="action" value="up"><input type="hidden" name="url" value="{{.URL}}"><button type="submit" class="ra-btn" title="Move up"{{if .First}} disabled{{end}}>↑</button></form><form method="post" action="{{.Action}}" h-boost="false"><input type="hidden" name="action" value="down"><input type="hidden" name="url" value="{{.URL}}"><button type="submit" class="ra-btn" title="Move down"{{if .Last}} disabled{{end}}>↓</button></form><form method="post" action="{{.Action}}" h-boost="false"><input type="hidden" name="action" value="remove"><input type="hidden" name="url" value="{{.URL}}"><button type="submit" class="ra-btn ra-del" title="Remove">×</button></form>{{end}}

{{define "peer-modal"}}<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">{{if .Edit}}Edit peer{{else}}Add peer{{end}}</h2>
  {{if .Edit}}<div class="modal-note">{{if .Host}}{{.Host}}{{end}}{{if and .Host .Npub}} · {{end}}{{if .Npub}}accepts its backups{{end}}</div>{{else}}<div class="modal-note">A peer needs a URL, a node key, or both.</div>{{end}}
  <form method="post" action="/settings/peers" h-boost="false" class="peer-form">
    <input type="hidden" name="action" value="{{if .Edit}}edit{{else}}add{{end}}">
    {{if .Edit}}<input type="hidden" name="key" value="{{.Key}}">
    <label class="pf-label">Name<input class="sinput" name="name" value="{{.Name}}" placeholder="{{if .Host}}{{.Host}}{{else}}name{{end}}" maxlength="60" autocomplete="off" autofocus></label>
    {{else}}
    <label class="pf-label">Back up to<input class="sinput" name="url" placeholder="https://my-other-instance.example" autocomplete="off" spellcheck="false" autofocus><span class="pf-hint">This instance streams a copy of its blobs to this address.</span></label>
    <label class="pf-label">Accept backups from<input class="sinput" name="npub" placeholder="npub1…" autocomplete="off" spellcheck="false"><span class="pf-hint">The other instance's node key, so it's allowed to back up here.</span></label>
    <label class="pf-label">Name<input class="sinput" name="name" placeholder="e.g. Backup box (optional)" maxlength="60" autocomplete="off"></label>
    {{end}}
    <label class="pf-label">Storage cap<span class="pf-inline"><input class="sinput sinput-num" type="number" min="0" step="0.5" name="gb" value="{{.QuotaGB}}" placeholder="unlimited" autocomplete="off"><span class="pf-unit">GB</span></span><span class="pf-hint">The most this peer may back up here. Blank = the server default.</span></label>
    <div class="modal-actions"><a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Cancel</a><button class="btn-go" type="submit">{{if .Edit}}Save{{else}}Add peer{{end}}</button></div>
  </form>
</div>{{end}}

{{define "member-modal"}}<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">{{if .Edit}}Edit member{{else}}Add member{{end}}</h2>
  {{if .Edit}}<div class="modal-note">{{.Npub}}</div>{{else}}<div class="modal-note">Whitelist an npub to give it access, its own isolated space, and an optional storage cap.</div>{{end}}
  <form method="post" action="/settings/members-{{if .Edit}}edit{{else}}add{{end}}" h-boost="false" class="peer-form">
    {{if .Edit}}<input type="hidden" name="pubkey" value="{{.Pubkey}}">
    <label class="pf-label">Name<input class="sinput" name="name" value="{{.Name}}" placeholder="optional" maxlength="60" autocomplete="off" autofocus></label>
    {{else}}
    <label class="pf-label">npub<input class="sinput" name="npub" placeholder="npub1…" autocomplete="off" spellcheck="false" autofocus></label>
    <label class="pf-label">Name<input class="sinput" name="name" placeholder="e.g. Alice (optional)" maxlength="60" autocomplete="off"></label>
    {{end}}
    <label class="pf-label">Storage cap<span class="pf-inline"><input class="sinput sinput-num" type="number" min="0" step="0.5" name="gb" value="{{.QuotaGB}}" placeholder="unlimited" autocomplete="off"><span class="pf-unit">GB</span></span><span class="pf-hint">The most this member may store here. Blank = unlimited.</span></label>
    <div class="modal-actions"><a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Cancel</a><button class="btn-go" type="submit">{{if .Edit}}Save{{else}}Add member{{end}}</button></div>
  </form>
</div>{{end}}
{{define "durability-mini"}}<span class="m"><span class="hdot" style="background:var(--good)"></span><b>{{.Healthy}}</b> healthy</span>{{if .AtRisk}} <span class="m"><span class="hdot h-atrisk"></span><b>{{.AtRisk}}</b> at risk</span>{{end}}{{if .Critical}} <span class="m"><span class="hdot h-critical"></span><b>{{.Critical}}</b> critical</span>{{end}}{{if .Missing}} <span class="m"><span class="hdot h-critical"></span><b>{{.Missing}}</b> missing</span>{{end}}{{end}}`

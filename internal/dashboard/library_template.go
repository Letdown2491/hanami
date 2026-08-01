package dashboard

// libraryHTML is the file-manager shell: a toolbar with breadcrumbs + view
// toggle + search + upload, a sidebar where your folders and your Blossom
// servers (the signature) appear as sovereign Locations, an icon/list browser, and
// a seal line carrying your npub. h-boost makes folder/sidebar/view navigation
// swap instantly (HATEOAS: state lives in the URL, not client JS).
// wallpaperStyleBlock paints the user's chosen image as the desktop behind the
// floating window (a subtle vignette lifts the window's shadow). Injected into
// every full-page shell that carries a WallpaperSha, so the backdrop is consistent
// across the library and settings. Painted on a fixed, full-bleed body::before
// (z-index:-1, above the base color, below the window) rather than a
// background-attachment:fixed on body, which some browsers intermittently drop on
// scroll/compositing changes (the backdrop would vanish until a reload).
// acctMenuHTML is the avatar dropdown shared by the library, settings, and help
// toolbars, so its links (Help / Settings / Sign out) stay defined in one place.
// Shared links is a first-class sidebar view now, not a dropdown entry. The host
// template must supply .AvatarVer,
// .ProfileName, .AcctNpub (shortened for display), and .AcctNpubFull (the full
// npub, hidden, for the click-to-copy affordance).
const acctMenuHTML = `<details class="ab-pop up-pop acctmenu" h-dismiss>
        <summary class="avatar-btn" title="Account" aria-label="Settings and account"><img class="avatar" src="/avatar?v={{.AvatarVer}}" alt="" width="28" height="28"></summary>
        <div class="ab-menu up-menu acct-menu">
          <div class="acct-id">{{if .ProfileName}}<span class="acct-name">{{.ProfileName}}</span>{{end}}<button class="acct-npub" type="button" data-copy="#acct-npub-full" title="Copy your npub" aria-label="Copy your npub">{{.AcctNpub}}</button><input id="acct-npub-full" class="sr-only" type="text" value="{{.AcctNpubFull}}" readonly tabindex="-1" aria-hidden="true"></div>
          <div class="menu-div"></div>
          <a href="/help">Help</a>
          <a href="/settings">Settings</a>
          <form method="post" action="/logout" h-boost="false"><button type="submit" class="menu-del">Sign out</button></form>
        </div>
      </details>`

const wallpaperStyleBlock = `{{if .WallpaperSha}}<style>body::before{content:"";position:fixed;inset:0;z-index:-1;background-image:radial-gradient(circle at 50% 38%,rgba(0,0,0,0) 0%,rgba(0,0,0,.22) 100%),url("/wallpaper?sha={{.WallpaperSha}}");background-size:cover,cover;background-position:center center,center center;background-repeat:no-repeat,no-repeat}</style>{{end}}`

var libraryHTML = htmlHead(pageCSS) + wallpaperStyleBlock + `
{{if .BrowserSign}}<meta name="hanami-browser-signer" content="1">{{end}}
{{if .Queue}}<script type="application/json" id="player-queue">{{.Queue}}</script>{{end}}
<div class="finder" h-boost>
  <input type="checkbox" id="nav-open" class="nav-toggle" hidden aria-hidden="true">
  <label for="nav-open" class="nav-scrim" aria-hidden="true"></label>
  <div class="toolbar">
    <label for="nav-open" class="hamburger" title="Menu" aria-label="Open navigation">{{icoMenu}}</label>
    <a class="brand" href="/" title="hanami" aria-label="hanami, home">` + brandSVG + `</a>
    <nav class="crumbs">{{range $i, $c := .Crumbs}}{{if $i}}{{if gt $i 1}}<span class="sep">/</span>{{end}}{{if $c.Here}}<span class="here">{{$c.Label}}</span>{{else}}<a href="{{$c.Href}}">{{$c.Label}}</a>{{end}}{{end}}{{end}}</nav>
    <div class="tools">
      {{if not .SharedActive}}<form class="tb-search{{if .Query}} open{{end}}" method="get" action="/">
        {{if .Path}}<input type="hidden" name="path" value="{{.Path}}">{{end}}
        {{if .Server}}<input type="hidden" name="server" value="{{.Server}}">{{end}}
        {{if .Kind}}<input type="hidden" name="kind" value="{{.Kind}}">{{end}}
        {{if .ListView}}<input type="hidden" name="view" value="list">{{end}}
        <label class="tb-search-btn" title="Search" aria-label="Search">{{icoSearch}}<input name="q" value="{{.Query}}" placeholder="Search" autocomplete="off"></label>
      </form>
      <div class="viewtoggle">
        <a href="{{.IconsHref}}" class="{{if not .ListView}}on{{end}}" title="Icons" aria-label="Icon view">{{icoGrid}}</a>
        <a href="{{.ListHref}}" class="{{if .ListView}}on{{end}}" title="List" aria-label="List view">{{icoList}}</a>
        <details class="sortmenu" h-dismiss>
          <summary class="vt-sort" title="Sort: {{.SortLabel}}, {{if eq .Dir "desc"}}descending{{else}}ascending{{end}}" aria-label="Sort order">{{if eq .Dir "desc"}}{{icoSortDesc}}{{else}}{{icoSortAsc}}{{end}}</summary>
          <div class="sort-menu">
            <div class="ab-lbl">Sort by</div>
            {{range .SortOpts}}<a href="{{.Href}}"{{if .Active}} class="on"{{end}}>{{.Label}}</a>{{end}}
            <div class="menu-div"></div>
            <a href="{{.AscHref}}"{{if eq .Dir "asc"}} class="on"{{end}}>Ascending ↑</a>
            <a href="{{.DescHref}}"{{if eq .Dir "desc"}} class="on"{{end}}>Descending ↓</a>
          </div>
        </details>
      </div>
      {{if .CanWrite}}
      <span class="tb-div" aria-hidden="true"></span>
      <button class="tb-icon" type="button" h-get="{{.NewFolderHref}}" h-target="#modal" h-swap="inner" title="New folder" aria-label="New folder">{{icoFolderPlus}}</button>
      <button class="tb-btn primary" type="button" h-get="{{.UploadHref}}" h-target="#modal" h-swap="inner" title="Upload">{{icoUpload}}<span>Upload</span></button>
      {{end}}
      <details class="tb-more up-pop acctmenu" h-dismiss>
        <summary class="tb-icon more-btn" title="More" aria-label="More actions">{{icoDots}}</summary>
        <div class="ab-menu more-menu">
          <div class="ab-lbl">View</div>
          <a href="{{.IconsHref}}"{{if not .ListView}} class="on"{{end}}>Icons</a>
          <a href="{{.ListHref}}"{{if .ListView}} class="on"{{end}}>List</a>
          <div class="menu-div"></div>
          <div class="ab-lbl">Sort by</div>
          {{range .SortOpts}}<a href="{{.Href}}"{{if .Active}} class="on"{{end}}>{{.Label}}</a>{{end}}
          <a href="{{.AscHref}}"{{if eq .Dir "asc"}} class="on"{{end}}>Ascending ↑</a>
          <a href="{{.DescHref}}"{{if eq .Dir "desc"}} class="on"{{end}}>Descending ↓</a>
          {{if .CanWrite}}<div class="menu-div"></div><button type="button" h-get="{{.NewFolderHref}}" h-target="#modal" h-swap="inner">New folder…</button>{{end}}
        </div>
      </details>
      <span class="tb-div" aria-hidden="true"></span>{{end}}
      ` + acctMenuHTML + `
    </div>
  </div>

  <div class="split">
    <aside class="sidebar" id="sidebar">{{template "sidebar-inner" .}}</aside>

    <main class="main">
      {{if .SignerReconnecting}}{{template "signer-banner" .}}{{end}}
      {{if .SharedActive}}{{template "shares-pane" .}}{{else}}

      {{if .Items}}
        {{if .ListView}}
        <table class="list">
          <thead><tr><th class="selcol"></th><th>Name</th><th>Kind</th><th class="c">Servers</th><th class="sz">Size</th><th class="act">Actions</th></tr></thead>
          <tbody id="grid">{{template "page" .}}</tbody>
        </table>
        {{else}}
        <div class="grid" id="grid">{{template "page" .}}</div>
        {{end}}
      {{else}}
        <div class="empty-fold">
          <span class="empty-mark" aria-hidden="true">{{icoBloom}}</span>
          {{if .Query}}
          <div class="big">Nothing matches “{{.Query}}”</div>
          <p class="empty-sub">Try a different search.</p>
          {{else if .PinnedActive}}
          <div class="big">Nothing pinned yet</div>
          <p class="empty-sub">Pin a file or folder from its ⋯ menu to keep it here for quick access. Pins follow your account across devices.</p>
          <a class="empty-link" href="{{.AllFilesHref}}">Browse All Files →</a>
          {{else if .PrivateActive}}
          <div class="big">No private files yet</div>
          <p class="empty-sub">Private files are encrypted by your server with a per-file key before they're stored, so your Blossom servers only ever hold ciphertext.</p>
          {{if .CanUpload}}{{template "empty-upload" .}}{{end}}
          {{else if .Server}}
          <div class="big">Nothing on this server yet</div>
          <p class="empty-sub">Copy files here from All Files to keep an extra copy on this server.</p>
          <a class="empty-link" href="{{.AllFilesHref}}">Browse All Files →</a>
          {{else if .UnindexedActive}}
          <div class="big">Nothing unindexed</div>
          <p class="empty-sub">Unindexed files are blobs on your servers that aren't in your drive yet, like uploads from other Nostr apps. Everything here is now in your drive.</p>
          <a class="empty-link" href="{{.AllFilesHref}}">Browse All Files →</a>
          {{else if .Kind}}
          <div class="big">No {{.Kind}} files yet</div>
          <p class="empty-sub">Files of this kind collect here as you add them.</p>
          {{if .CanUpload}}{{template "empty-upload" .}}{{end}}
          {{else if not .AtRoot}}
          <div class="big">This folder is empty</div>
          <p class="empty-sub">Upload straight into it, or move files here from a file's ⋯ menu.</p>
          {{if .CanUpload}}{{template "empty-upload" .}}{{end}}
          {{else if .CanUpload}}
          <div class="big">Your library is empty</div>
          <p class="empty-sub">hanami keeps your files private by default and can mirror them across multiple Blossom servers, so no single server holds your only copy. Upload one to begin.</p>
          {{template "empty-upload" .}}
          <p class="empty-sub">New here? <a class="empty-link" href="/help?p=getting-started">Read the quick guide →</a></p>
          <p class="empty-recover">Expecting files here? They stay safe on your Blossom servers even when a relay is slow — <a href="/">reload</a> to try again.</p>
          {{else}}
          <div class="big">This library is empty</div>
          <p class="empty-sub">Sign in with your Nostr bunker to add files.</p>
          {{end}}
        </div>
      {{end}}
      {{end}}
    </main>
  </div>

  <div class="batchbar" role="toolbar" aria-label="Bulk actions">
    <input type="hidden" class="batchctx" name="path" value="{{.Path}}">
    <input type="hidden" class="batchctx" name="server" value="{{.Server}}">
    <input type="hidden" class="batchctx" name="kind" value="{{.Kind}}">
    <input type="hidden" class="batchctx" name="q" value="{{.Query}}">
    <input type="hidden" class="batchctx" name="view" value="{{if .ListView}}list{{else}}icons{{end}}">
    <input type="hidden" class="batchctx" name="sort" value="{{.Sort}}">
    <input type="hidden" class="batchctx" name="dir" value="{{.Dir}}">
    <span class="batch-lbl">Selected</span>
    {{if and .CanWrite .UnindexedActive}}<button type="button" class="batch-btn" h-post="/app/adopt" h-include=".selbox:checked,.batchctx" h-target="#grid" h-swap="inner">Add to drive</button>{{end}}
    {{if and .CanWrite (not .PrivateActive)}}<button type="button" class="batch-btn" h-post="/app/bulk-copy" h-include=".selbox:checked,.batchctx" h-target="#modal" h-swap="inner">Copy…</button>
    <button type="button" class="batch-btn" h-post="/app/bulk-move" h-include=".selbox:checked,.batchctx" h-target="#modal" h-swap="inner">Move…</button>{{end}}
    <button type="button" class="batch-btn" h-post="/app/bulk-download" h-include=".selbox:checked" h-target="#modal" h-swap="inner">Download</button>
    {{if .CanWrite}}<button type="button" class="batch-btn batch-del" h-post="/app/bulk-delete" h-include=".selbox:checked,.batchctx" h-target="#grid" h-swap="inner" h-confirm="Delete the selected files everywhere? This can’t be undone.">Delete</button>{{end}}
    <a class="batch-btn batch-clear" href="{{.ClearHref}}" h-get="{{.ClearHref}}" h-target="#grid" h-swap="inner" h-push-url="false">Clear</a>
  </div>

  <div class="sealline" id="sealline">{{template "sealline-inner" .}}</div>
  {{if and .CanWrite (not .SharedActive)}}<button class="fab" type="button" h-get="{{.UploadHref}}" h-target="#modal" h-swap="inner" title="Upload" aria-label="Upload a file">{{icoUpload}}</button>{{end}}
</div>
<div id="modal"></div>
<div class="toast" h-error role="status" aria-live="assertive">{{if .Flash}}{{.Flash}}{{end}}</div>
<script src="/vidthumb.js" defer></script>
` + helmFoot + `
{{define "actionbar"}}<details class="cmenu" h-dismiss><summary class="cmenu-btn" title="Actions" aria-label="Actions">{{icoDots}}</summary><div class="ab-menu">{{if and .CanWrite .CanAdopt}}<form class="menu-adopt" action="/app/adopt" method="post" h-boost="false"><input type="hidden" name="sha" value="{{.Sha}}"><input type="hidden" name="back" value="{{.Back}}"><button type="submit">Add to drive</button></form>{{end}}<button type="button" h-get="/view?sha={{.Sha}}" h-target="#modal" h-swap="inner">View &amp; preview</button>{{if eq .Kind "audio"}}<button type="button" data-play="{{.Open}}" data-play-name="{{.Name}}" data-play-sha="{{.Sha}}">Play</button>{{end}}<form class="menu-pin" action="/app/pin" method="post"><input type="hidden" name="kind" value="file"><input type="hidden" name="id" value="{{.Sha}}"><input type="hidden" name="back" value="{{.Back}}"><button type="submit">{{if .IsPinned}}Unpin{{else}}Pin{{end}}</button></form><a href="{{if .Private}}{{.Open}}{{else}}/download?sha={{.Sha}}{{end}}"{{if .Private}} target="_blank" rel="noopener"{{end}}>Download</a>{{if and .CanWrite (not .Private)}}<button type="button" h-get="/copy?sha={{.Sha}}" h-include=".batchctx" h-target="#modal" h-swap="inner">Copy to servers…</button>{{end}}{{if .CanMove}}<button type="button" h-get="{{.MoveHref}}" h-target="#modal" h-swap="inner">Move to…</button>{{end}}{{if .CanWrite}}<button type="button" h-get="{{.RenameHref}}" h-target="#modal" h-swap="inner">Rename…</button>{{end}}{{if .CanShare}}<button type="button" h-get="/share?sha={{.Sha}}" h-target="#modal" h-swap="inner">Share…</button>{{end}}{{if and (not .Private) .CanCopyLink}}<button type="button" class="menu-copy" data-copy="#pl-{{.Sha}}">Copy public link</button><input id="pl-{{.Sha}}" class="sr-only" type="text" value="{{.Direct}}" readonly tabindex="-1" aria-hidden="true">{{end}}{{if and (eq .Kind "image") (not .Private)}}{{if .IsWallpaper}}<form class="menu-wallpaper" action="/app/wallpaper-clear" method="post" h-post h-target="#modal" h-swap="inner"><input type="hidden" name="back" value="{{.Back}}"><button type="submit">Clear wallpaper</button></form>{{else}}<form class="menu-wallpaper" action="/app/wallpaper" method="post" h-post h-target="#modal" h-swap="inner"><input type="hidden" name="sha" value="{{.Sha}}"><input type="hidden" name="back" value="{{.Back}}"><button type="submit">Set as wallpaper</button></form>{{end}}{{end}}{{if .CanWrite}}<div class="menu-div"></div>{{if .Private}}<form action="/app/private-delete" method="post" h-post h-include=".batchctx" h-target="#i-{{.Sha}}" h-swap="outer" h-confirm="Delete “{{.Name}}”? This removes it from your private list and deletes the encrypted file from your servers. This can't be undone."><input type="hidden" name="sha" value="{{.Sha}}"><button type="submit" class="menu-del">Delete</button></form>{{else}}<form action="/app/delete" method="post" h-post h-include=".batchctx" h-target="#i-{{.Sha}}" h-swap="outer" h-confirm="Delete “{{.Name}}” everywhere? This can't be undone."><input type="hidden" name="sha" value="{{.Sha}}"><button type="submit" class="menu-del">Delete</button></form>{{end}}{{end}}</div></details>{{end}}
{{define "foldermenu"}}<details class="cmenu" h-dismiss><summary class="cmenu-btn" title="Folder actions" aria-label="Folder actions">{{icoDots}}</summary><div class="ab-menu"><a href="{{.Open}}">Open</a><form class="menu-pin" action="/app/pin" method="post"><input type="hidden" name="kind" value="folder"><input type="hidden" name="id" value="{{.FolderID}}"><input type="hidden" name="back" value="{{.Back}}"><button type="submit">{{if .IsPinned}}Unpin{{else}}Pin{{end}}</button></form><button type="button" h-get="{{.NewSubHref}}" h-target="#modal" h-swap="inner">New subfolder…</button><button type="button" h-get="{{.MoveFolderHref}}" h-target="#modal" h-swap="inner">Move folder…</button><button type="button" h-get="{{.MergeFolderHref}}" h-target="#modal" h-swap="inner">Merge into…</button><button type="button" h-get="{{.RenameFolderHref}}" h-target="#modal" h-swap="inner">Rename folder…</button>{{if .CustomizeHref}}<button type="button" h-get="{{.CustomizeHref}}" h-target="#modal" h-swap="inner">Customize…</button>{{end}}{{if .DownloadZipHref}}<a href="{{.DownloadZipHref}}" download h-boost="false">Download as zip</a>{{end}}{{if .ShareFolderHref}}<button type="button" h-get="{{.ShareFolderHref}}" h-target="#modal" h-swap="inner">Share…</button>{{end}}{{if .CanPolicy}}<form action="/app/folder-share-policy" method="post" h-post h-target="#modal" h-swap="inner"><input type="hidden" name="id" value="{{.FolderID}}"><input type="hidden" name="policy" value="{{if .Shareable}}none{{else}}all{{end}}"><input type="hidden" name="back" value="{{.Back}}"><button type="submit">{{if .Shareable}}Don’t allow sharing{{else}}Allow sharing{{end}}</button></form>{{end}}<div class="menu-div"></div><form action="/app/folder-delete" method="post" h-post h-target="#modal" h-swap="inner" h-confirm="Delete “{{.Name}}” and any subfolders? Your files are not deleted."><input type="hidden" name="id" value="{{.FolderID}}"><input type="hidden" name="back" value="{{.Back}}"><button type="submit" class="menu-del">Delete folder</button></form></div></details>{{end}}
{{define "sidebar-inner"}}<div class="sb-sec">Library</div>
<a class="sb-item {{if and .AtRoot (not .SharedActive)}}on{{end}}" href="{{.AllFilesHref}}"><span class="gi">▤</span><span class="sb-label">All Files</span></a>
<a class="sb-item {{if .PrivateActive}}on{{end}}" href="{{.PrivateHref}}" title="Files hanami encrypts before storing, so your servers only hold ciphertext"><span class="gi">{{icoLock}}</span><span class="sb-label">Private</span>{{if .PrivateCount}}<span class="ct">{{abbrev .PrivateCount}}</span>{{end}}</a>
{{if .PinnedCount}}<a class="sb-item {{if .PinnedActive}}on{{end}}" href="{{.PinnedHref}}"><span class="gi">{{icoPin}}</span><span class="sb-label">Pinned</span><span class="ct">{{abbrev .PinnedCount}}</span></a>{{end}}
<a class="sb-item {{if .SharedActive}}on{{end}}" href="/shares"><span class="gi">{{icoLink}}</span><span class="sb-label">Shared</span>{{if .SharedCount}}<span class="ct">{{abbrev .SharedCount}}</span>{{end}}</a>
{{if .UnindexedCount}}<a class="sb-item {{if .UnindexedActive}}on{{end}}" href="{{.UnindexedHref}}" title="Files on your servers not yet in your drive"><span class="gi">◌</span><span class="sb-label">Unindexed</span><span class="ct">{{abbrev .UnindexedCount}}</span></a>{{end}}
{{if .Folders}}<div class="sb-grp{{if index .Collapsed "folders"}} collapsed{{end}}" data-sec="folders"><button type="button" class="sb-toggle sb-zhead"><span class="sb-caret"></span>Folders<span class="sb-n">{{len .Folders}}</span></button><div class="sb-grp-items">{{range .Folders}}<a class="sb-item {{if .Active}}on{{end}}" href="{{.Href}}" title="{{.Name}}"><span class="gi fico{{if .Color}} fc-{{.Color}}{{end}}">{{icoFolder}}{{if .Emoji}}<span class="fbadge-s">{{.Emoji}}</span>{{end}}</span><span class="sb-label">{{.Name}}</span></a>{{end}}</div></div>{{end}}
{{if or .Kinds .Servers}}<div class="sb-sec">Browse</div>{{end}}
{{if .Kinds}}<div class="sb-grp{{if index .Collapsed "kinds"}} collapsed{{end}}" data-sec="kinds"><button type="button" class="sb-toggle"><span class="sb-caret"></span>Kinds<span class="sb-n">{{len .Kinds}}</span></button><div class="sb-grp-items">{{range .Kinds}}<a class="sb-item sb-kind {{if .Active}}on{{end}}" href="{{.Href}}" title="{{.Label}}"><span class="gi">{{.Glyph}}</span><span class="sb-label">{{.Label}}</span><span class="ct">{{abbrev .Count}}</span></a>{{end}}</div></div>{{end}}
{{if .Servers}}<div class="sb-grp{{if index .Collapsed "servers"}} collapsed{{end}}" data-sec="servers"><button type="button" class="sb-toggle"><span class="sb-caret"></span>Servers<span class="sb-n">{{len .Servers}}</span></button><div class="sb-grp-items">{{range .Servers}}<a class="sb-item sb-server {{if .Active}}on{{end}}" href="{{.Href}}" title="{{.Host}}"><span class="dot {{if .OK}}up{{end}}"></span><span class="sb-label">{{.Label}}</span><span class="ct">{{abbrev .Count}}</span></a>{{end}}</div></div>{{end}}
{{if .PeersPollHref}}<div id="sb-peers" class="sb-grp{{if index .Collapsed "peers"}} collapsed{{end}}" data-sec="peers">{{template "peers-inner" .}}</div>{{end}}{{end}}

{{define "peers-inner"}}{{if .Peers}}{{template "peers-body" .}}{{end}}<span class="peerpoll" h-get="{{.PeersPollHref}}" h-trigger="every 10s visible" h-target="this" h-swap="none" hidden aria-hidden="true"></span>{{end}}
{{define "peers-body"}}<button type="button" class="sb-toggle sb-zhead"><span class="sb-caret"></span>Peers<span class="sb-n">{{len .Peers}}</span></button><div class="sb-grp-items">{{range .Peers}}<a class="sb-item sb-peer" href="{{.Href}}" title="Backup peer · {{.Host}}{{if .Pending}} · pending{{else if .OK}} · {{.Present}}/{{.Total}} backed up{{else}} · unreachable{{end}}"><span class="dot {{if .Synced}}up{{else if .Behind}}warn{{end}}"></span><span class="sb-label">{{.Label}}</span><span class="ct">{{if .Pending}}…{{else if .OK}}{{.Pct}}%{{end}}</span></a>{{end}}</div>{{end}}
{{define "peers-oob"}}<div id="sb-peers" h-oob="inner">{{template "peers-inner" .}}</div>{{end}}
{{define "sealline-inner"}}<span class="seal-count">{{.FileCount}} file{{if ne .FileCount 1}}s{{end}}<span class="seal-size"> · {{.TotalBytes}} used here</span></span>
{{if .CanWrite}}<span class="sealid"><a class="dura-foot" href="{{.DurabilityHref}}" h-get h-target="#modal" h-swap="inner" title="{{if .Health.SingleLocation}}Your files exist in only one place. Add a Blossom server to keep a second copy{{else}}{{.Health.Healthy}} of {{.Health.Total}} files meet your {{.Health.Target}}-copy target{{end}}{{if .VerifiedAgo}} · verified {{.VerifiedAgo}}{{end}} · click to check &amp; repair"><span class="dura-dot {{if .Health.SingleLocation}}risk{{else if .Health.AllSafe}}ok{{else if or .Health.Critical .Health.Missing}}crit{{else}}risk{{end}}" aria-hidden="true"></span><span class="dura-lbl">{{if .Health.SingleLocation}}1 copy · add a server{{else if .Health.AllSafe}}All synced{{else}}{{.Health.Healthy}} of {{.Health.Total}} synced{{end}}</span>{{if .VerifiedAgo}}<span class="dura-ago">· {{.VerifiedAgo}}</span>{{end}}</a></span><span h-get="{{.SealPollHref}}" h-trigger="every 60s visible" h-target="this" h-swap="none" style="display:none" aria-hidden="true"></span>{{end}}{{end}}

{{define "empty-upload"}}<button class="tb-btn primary empty-cta" type="button" h-get="{{.UploadHref}}" h-target="#modal" h-swap="inner">{{icoUpload}}<span>Upload a file</span></button>{{end}}

{{define "chrome-oob"}}<aside id="sidebar" h-oob="inner">{{template "sidebar-inner" .}}</aside><div id="sealline" h-oob="inner">{{template "sealline-inner" .}}</div>{{end}}
{{define "page"}}{{if .ListView}}{{range .Items}}<tr{{if not .IsFolder}} id="i-{{.Sha}}"{{end}}><td class="selcol">{{if not .IsFolder}}<input type="checkbox" class="selbox" name="sha" value="{{.Sha}}" aria-label="Select {{.Name}}">{{end}}</td>{{if .IsFolder}}<td><span class="nm"><span class="ic fold fico{{if .Color}} fc-{{.Color}}{{end}}">{{if .Emoji}}<span class="fbadge-l">{{.Emoji}}</span>{{end}}</span><a href="{{.Open}}">{{.Name}}</a></span></td><td>folder</td><td class="c">-</td><td class="sz">{{.Size}}</td><td class="act">{{if .CanWrite}}{{template "foldermenu" .}}{{end}}</td>{{else}}<td><span class="nm"><a class="ic-open" href="/view?sha={{.Sha}}" h-get h-target="#modal" h-swap="inner">{{if .Thumb}}<img class="ic-thumb" src="{{.Thumb}}" loading="lazy" alt="">{{else if .Capture}}<span class="ic" data-vidcap="{{.Capture}}" data-sha="{{.Sha}}"{{if .Private}} data-vp="1"{{end}}></span>{{else}}<span class="ic"></span>{{end}}<span class="nm-t{{if not .Named}} unnamed{{end}}">{{.Name}}</span></a></span></td><td>{{if .Private}}<span class="enc">{{icoLock}}</span> private{{else}}{{.Ext}}{{end}}</td><td class="c">{{if and .Health (ne .Health "healthy")}}<span class="hdot h-{{.Health}}" title="{{.Copies}} cop{{if eq .Copies 1}}y{{else}}ies{{end}}, {{.Health}}"></span> {{end}}{{if .Private}}<span class="badge lock">private</span>{{else}}<span class="badge">{{.Copies}} cop{{if eq .Copies 1}}y{{else}}ies{{end}}</span>{{end}}</td><td class="sz">{{.Size}}</td><td class="act">{{template "actionbar" .}}</td>{{end}}</tr>{{end}}{{if .MoreHref}}<tr class="more" h-get="{{.MoreHref}}" h-trigger="intersect once" h-target="this" h-swap="outer"><td colspan="6" class="more-cell">Loading more…</td></tr>{{end}}{{else}}{{range .Items}}{{if .IsFolder}}<div class="cell"><a class="card" href="{{.Open}}"><div class="thumb fico{{if .Color}} fc-{{.Color}}{{end}}">{{icoFolderCard}}{{if .Emoji}}<span class="fbadge">{{.Emoji}}</span>{{end}}</div><div class="cardname">{{.Name}}</div><div class="cardmeta">{{.Size}}</div></a>{{if .CanWrite}}{{template "foldermenu" .}}{{end}}</div>{{else}}<div class="cell" id="i-{{.Sha}}"><input type="checkbox" class="selbox" name="sha" value="{{.Sha}}" aria-label="Select {{.Name}}"><a class="card" href="/view?sha={{.Sha}}" h-get h-target="#modal" h-swap="inner"><div class="thumb">{{if .Thumb}}<img src="{{.Thumb}}" loading="lazy" alt="{{.Name}}">{{if eq .Kind "video"}}<span class="vbadge"></span>{{end}}{{else if .Capture}}<span class="glyph k-{{.Kind}}" data-vidcap="{{.Capture}}" data-sha="{{.Sha}}"{{if .Private}} data-vp="1"{{end}}>{{.Ext}}</span>{{else}}<span class="glyph k-{{.Kind}}">{{.Ext}}</span>{{end}}{{if .Private}}<span class="lock" aria-hidden="true">{{icoLock}}</span>{{end}}</div><div class="cardname{{if not .Named}} unnamed{{end}}" title="{{.Name}}">{{.Name}}</div><div class="cardmeta">{{.Size}}<span class="sep">·</span><span class="cnt{{if and .Health (ne .Health "healthy")}} h-{{.Health}}{{end}}" title="{{.Copies}} cop{{if eq .Copies 1}}y{{else}}ies{{end}}{{if .Health}}, {{.Health}}{{end}}">{{.Copies}}×</span>{{if .Private}}<span class="enc" title="Encrypted, private">{{icoLock}}</span>{{end}}</div></a>{{template "actionbar" .}}</div>{{end}}{{end}}{{if .MoreHref}}<div class="more" h-get="{{.MoreHref}}" h-trigger="intersect once" h-target="this" h-swap="outer">Loading more…</div>{{end}}{{end}}{{end}}`

// duraMeterDefine is the shared durability meter partial, a stacked
// healthy/at-risk/critical proportion bar. Parsed into BOTH the library template
// (seal line) and the durability modal (headline), which are separate template
// sets, so each can render it. Works for durabilitySummary and scrubStatus alike
// (both expose .Healthy/.AtRisk/.Critical/.Missing).
// signerBannerDefine: shown (and re-rendered by SignerStatus) while a NIP-07 browser
// signer's bridge is down. It self-polls every 2s; SignerStatus returns this again
// while still disconnected, or an H-Redirect that reloads the view once the signer is
// back (so the drive appears without a manual reload).
const signerBannerDefine = `{{define "signer-banner"}}<div id="signerbanner" class="signer-banner" h-get="{{.ReconnectPollHref}}" h-trigger="every 2s" h-target="#signerbanner" h-swap="outer" role="status" aria-live="polite"><span class="spin"></span><span class="sb-msg">Connecting to your Nostr signer… your drive unlocks once it is ready.</span></div>{{end}}`

const duraMeterDefine = `{{define "dura-meter"}}<span class="dura-meter" aria-hidden="true">{{if .Healthy}}<i class="seg ok" style="flex:{{.Healthy}}"></i>{{end}}{{if .AtRisk}}<i class="seg risk" style="flex:{{.AtRisk}}"></i>{{end}}{{if .Critical}}<i class="seg crit" style="flex:{{.Critical}}"></i>{{end}}{{if .Missing}}<i class="seg crit" style="flex:{{.Missing}}"></i>{{end}}</span>{{end}}`

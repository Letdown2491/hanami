package dashboard

// libraryHTML is the file-manager shell: a toolbar with breadcrumbs + view
// toggle + search + upload, a sidebar where your folders and — the signature —
// your Blossom servers appear as sovereign Locations, an icon/list browser, and
// a seal line carrying your npub. h-boost makes folder/sidebar/view navigation
// swap instantly (HATEOAS: state lives in the URL, not client JS).
var libraryHTML = htmlHead(styleCSS+finderCSS) + `
{{if .BrowserSign}}<meta name="hanami-browser-signer" content="1">{{end}}
<div class="finder" h-boost>
  {{if .UnlockHref}}<a href="{{.UnlockHref}}" h-trigger="load" aria-hidden="true" tabindex="-1" style="display:none">unlock</a>{{end}}
  <div class="toolbar">
    <a class="brand" href="/" title="hanami" aria-label="hanami — home">` + brandSVG + `</a>
    <nav class="crumbs">{{range $i, $c := .Crumbs}}{{if $i}}<span class="sep">/</span>{{end}}{{if $c.Here}}<span class="here">{{$c.Label}}</span>{{else}}<a href="{{$c.Href}}">{{$c.Label}}</a>{{end}}{{end}}</nav>
    <div class="tools">
      <form class="tb-search{{if .Query}} open{{end}}" method="get" action="/" h-boost="false">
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
      <span class="tb-div" aria-hidden="true"></span>
      <details class="ab-pop up-pop acctmenu" h-dismiss>
        <summary class="avatar-btn" title="Account" aria-label="Settings and account"><img class="avatar" src="/avatar?v={{.AvatarVer}}" alt="" width="28" height="28"></summary>
        <div class="ab-menu up-menu acct-menu">
          <div class="acct-id">{{if .ProfileName}}<span class="acct-name">{{.ProfileName}}</span>{{end}}<span class="acct-npub">{{.Npub}}</span></div>
          <div class="menu-div"></div>
          <a href="/settings" h-boost="false">Settings</a>
          <form method="post" action="/logout" h-boost="false"><button type="submit" class="menu-del">Sign out</button></form>
        </div>
      </details>
    </div>
  </div>

  <div class="split">
    <aside class="sidebar" id="sidebar">{{template "sidebar-inner" .}}</aside>

    <main class="main">
      {{if .Locked}}
      <form class="unlockbar" method="post" action="/app/unlock" h-boost="false">
        <span>🔒</span>
        <input type="hidden" name="back" value="{{.Back}}">
        <input type="password" name="passphrase" placeholder="Private-list passphrase" autocomplete="off" required>
        <button type="submit">Unlock</button>
        {{if .UnlockError}}<span class="unlock-err">Incorrect passphrase</span>{{end}}
      </form>
      {{end}}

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
          <div class="big">{{if .Kind}}Nothing of this type here{{else if .Query}}Nothing matches “{{.Query}}”{{else}}This folder is empty{{end}}</div>
          <div>{{if .CanWrite}}Drop a file on Upload to begin.{{else}}Sign in with a bunker to add files.{{end}}</div>
        </div>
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
    {{if and .CanWrite (not .PrivateActive)}}<button type="button" class="batch-btn" h-post="/app/bulk-copy" h-include=".selbox:checked,.batchctx" h-target="#modal" h-swap="inner">Copy…</button>
    <button type="button" class="batch-btn" h-post="/app/bulk-move" h-include=".selbox:checked,.batchctx" h-target="#modal" h-swap="inner">Move…</button>{{end}}
    <button type="button" class="batch-btn" h-post="/app/bulk-download" h-include=".selbox:checked" h-target="#modal" h-swap="inner">Download</button>
    {{if .CanWrite}}<button type="button" class="batch-btn batch-del" h-post="/app/bulk-delete" h-include=".selbox:checked,.batchctx" h-target="#grid" h-swap="inner" h-confirm="Delete the selected files everywhere? This can’t be undone.">Delete</button>{{end}}
    <a class="batch-btn batch-clear" href="{{.ClearHref}}" h-get="{{.ClearHref}}" h-target="#grid" h-swap="inner" h-push-url="false">Clear</a>
  </div>

  <div class="sealline" id="sealline">{{template "sealline-inner" .}}</div>
</div>
<div id="modal"></div>
` + helmFoot + `
{{define "actionbar"}}<details class="cmenu" h-dismiss><summary class="cmenu-btn" title="Actions" aria-label="Actions">{{icoDots}}</summary><div class="ab-menu"><button type="button" h-get="/view?sha={{.Sha}}" h-target="#modal" h-swap="inner">View &amp; preview</button><a href="{{if .Private}}{{.Open}}{{else}}/download?sha={{.Sha}}{{end}}"{{if .Private}} target="_blank" rel="noopener"{{end}}>Download</a>{{if and .CanWrite (not .Private)}}<button type="button" h-get="/copy?sha={{.Sha}}" h-include=".batchctx" h-target="#modal" h-swap="inner">Copy to servers…</button><button type="button" h-get="{{.MoveHref}}" h-target="#modal" h-swap="inner">Move to…</button>{{end}}{{if .CanWrite}}<button type="button" h-get="{{.RenameHref}}" h-target="#modal" h-swap="inner">Rename…</button>{{end}}{{if .CanWrite}}<div class="menu-div"></div>{{if .Private}}<form action="/app/private-delete" method="post" h-post h-include=".batchctx" h-target="#i-{{.Sha}}" h-swap="outer" h-confirm="Delete “{{.Name}}”? This removes it from your private list and deletes the encrypted file from your servers. This can't be undone."><input type="hidden" name="sha" value="{{.Sha}}"><button type="submit" class="menu-del">Delete</button></form>{{else}}<form action="/app/delete" method="post" h-post h-include=".batchctx" h-target="#i-{{.Sha}}" h-swap="outer" h-confirm="Delete “{{.Name}}” everywhere? This can't be undone."><input type="hidden" name="sha" value="{{.Sha}}"><button type="submit" class="menu-del">Delete</button></form>{{end}}{{end}}</div></details>{{end}}
{{define "foldermenu"}}<details class="cmenu" h-dismiss><summary class="cmenu-btn" title="Folder actions" aria-label="Folder actions">{{icoDots}}</summary><div class="ab-menu"><a href="{{.Open}}">Open</a><button type="button" h-get="{{.NewSubHref}}" h-target="#modal" h-swap="inner">New subfolder…</button><div class="menu-div"></div><form action="/app/folder-delete" method="post" h-post h-target="#modal" h-swap="inner" h-confirm="Delete “{{.Name}}” and any subfolders? Your files are not deleted."><input type="hidden" name="id" value="{{.FolderID}}"><input type="hidden" name="back" value="{{.Back}}"><button type="submit" class="menu-del">Delete folder</button></form></div></details>{{end}}
{{define "sidebar-inner"}}<div class="sb-sec">Library</div>
<a class="sb-item {{if .AtRoot}}on{{end}}" href="{{.AllFilesHref}}"><span class="gi">▤</span>All Files</a>
{{if .PrivateCount}}<a class="sb-item {{if .PrivateActive}}on{{end}}" href="{{.PrivateHref}}"><span class="gi">{{icoLock}}</span>Private<span class="ct">{{.PrivateCount}}</span></a>{{end}}
{{if .Folders}}<div class="sb-sec">Folders</div>
{{range .Folders}}<a class="sb-item {{if .Active}}on{{end}}" href="{{.Href}}"><span class="gi">{{if .Private}}◆{{else}}▸{{end}}</span>{{.Name}}</a>{{end}}{{end}}
<div class="sb-sec">Servers</div>
{{range .Servers}}<a class="sb-item sb-server {{if .Active}}on{{end}}" href="{{.Href}}" title="{{.Host}}"><span class="dot {{if .OK}}up{{end}}"></span>{{.Label}}<span class="ct">{{.Count}}</span></a>{{end}}
{{if .Kinds}}<div class="sb-sec">Kinds</div>
{{range .Kinds}}<a class="sb-item sb-kind {{if .Active}}on{{end}}" href="{{.Href}}"><span class="gi">{{.Glyph}}</span>{{.Label}}<span class="ct">{{.Count}}</span></a>{{end}}{{end}}{{end}}
{{define "sealline-inner"}}<span class="seal-count">{{.FileCount}} file{{if ne .FileCount 1}}s{{end}}{{if .PrivateCount}} · {{.PrivateCount}} private{{end}} · {{.TotalBytes}} on this server</span>
{{if .CanWrite}}<span class="sealid"><a class="dura-foot{{if .Health.AllSafe}} ok{{end}}" href="/durability" h-get h-target="#modal" h-swap="inner" title="{{.Health.Healthy}} of {{.Health.Total}} files on at least {{.Health.Target}} servers — click to check &amp; repair">{{if .Health.AllSafe}}✓ all protected{{else}}<span class="dura-frac">{{.Health.DurablePctLabel}} protected</span>{{end}}</a>{{if .VerifiedAgo}}<span class="seal-fresh" title="last HEAD-verified durability check">verified {{.VerifiedAgo}}</span>{{end}}</span>{{end}}{{end}}
{{define "chrome-oob"}}<aside id="sidebar" h-oob="inner">{{template "sidebar-inner" .}}</aside><div id="sealline" h-oob="inner">{{template "sealline-inner" .}}</div>{{end}}
{{define "page"}}{{if .ListView}}{{range .Items}}<tr{{if not .IsFolder}} id="i-{{.Sha}}"{{end}}><td class="selcol">{{if not .IsFolder}}<input type="checkbox" class="selbox" name="sha" value="{{.Sha}}" aria-label="Select {{.Name}}">{{end}}</td>{{if .IsFolder}}<td><span class="nm"><span class="ic fold"></span><a href="{{.Open}}">{{.Name}}</a></span></td><td>folder</td><td class="c">—</td><td class="sz">{{.Size}}</td><td class="act">{{if .CanWrite}}{{template "foldermenu" .}}{{end}}</td>{{else}}<td><span class="nm"><a class="ic-open" h-get="/view?sha={{.Sha}}" h-target="#modal" h-swap="inner" role="button" tabindex="0">{{if .Thumb}}<img class="ic-thumb" src="{{.Thumb}}" loading="lazy" alt="">{{else}}<span class="ic"></span>{{end}}<span class="nm-t">{{.Name}}</span></a></span></td><td>{{if .Private}}<span class="enc">{{icoLock}}</span> private{{else}}{{.Ext}}{{end}}</td><td class="c">{{if and .Health (ne .Health "healthy")}}<span class="hdot h-{{.Health}}" title="{{.Copies}} cop{{if eq .Copies 1}}y{{else}}ies{{end}} — {{.Health}}"></span> {{end}}{{if .Private}}<span class="badge lock">private</span>{{else}}<span class="badge">{{.Copies}} cop{{if eq .Copies 1}}y{{else}}ies{{end}}</span>{{end}}</td><td class="sz">{{.Size}}</td><td class="act">{{template "actionbar" .}}</td>{{end}}</tr>{{end}}{{if .MoreHref}}<tr class="more" h-get="{{.MoreHref}}" h-trigger="intersect once" h-target="this" h-swap="outer"><td colspan="6" class="more-cell">Loading more…</td></tr>{{end}}{{else}}{{range .Items}}{{if .IsFolder}}<div class="cell"><a class="card" href="{{.Open}}"><div class="thumb"><span class="folder-glyph"></span></div><div class="cardname">{{.Name}}</div><div class="cardmeta">{{.Size}}</div></a>{{if .CanWrite}}{{template "foldermenu" .}}{{end}}</div>{{else}}<div class="cell" id="i-{{.Sha}}"><input type="checkbox" class="selbox" name="sha" value="{{.Sha}}" aria-label="Select {{.Name}}">{{if and .Health (ne .Health "healthy")}}<span class="hdot h-{{.Health}}" title="{{.Copies}} cop{{if eq .Copies 1}}y{{else}}ies{{end}} — {{.Health}}"></span>{{end}}<div class="card" h-get="/view?sha={{.Sha}}" h-target="#modal" h-swap="inner" role="button" tabindex="0"><div class="thumb">{{if .Thumb}}<img src="{{.Thumb}}" loading="lazy" alt="{{.Name}}">{{else}}<span class="glyph k-{{.Kind}}">{{.Ext}}</span>{{end}}{{if .Private}}<span class="lock">🔒</span>{{end}}</div><div class="cardname">{{.Name}}</div><div class="cardmeta">{{.Size}}{{if .Private}}<span class="enc" title="Encrypted — private">{{icoLock}}</span>{{end}}</div></div>{{template "actionbar" .}}</div>{{end}}{{end}}{{if .MoreHref}}<div class="more" h-get="{{.MoreHref}}" h-trigger="intersect once" h-target="this" h-swap="outer">Loading more…</div>{{end}}{{end}}{{end}}`

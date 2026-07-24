package dashboard

// transferModalHTML is the in-app dialog shared by Copy-to-servers and Upload:
// a destination picker (with live per-server status) or, after acting, an
// inline per-target result, both in the #modal layer, styled like the app, no
// full-page navigation.
const transferModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">{{.Title}}</h2>
  {{if .Picker}}
  <div class="modal-note">Choose where to copy it. Places that already have it are checked off.</div>
  <form method="post" action="/app/mirror" h-post h-target="#modal" h-swap="inner">
    <input type="hidden" name="sha" value="{{.Sha}}">
    <input type="hidden" name="tsel" value="1">
    <input type="hidden" name="refresh" value="{{.RefreshHref}}">
    <div class="xfer-list">
      {{range .Rows}}
      <label class="xfer-row{{if .Has}} there{{end}}">
        <input type="checkbox" name="target" value="{{.Value}}"{{if .Has}} disabled{{else}} checked{{end}}>
        <span class="xfer-name">{{.Label}}</span>
        {{if .Has}}<span class="xfer-badge ok">✓ has it</span>{{else}}<span class="xfer-badge">missing</span>{{end}}
      </label>
      {{end}}
    </div>
    <div class="modal-actions">
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Cancel</a>
      <button class="btn-go" type="submit">Copy</button>
    </div>
  </form>
  {{else}}
  <div class="xfer-list">
    {{range .Rows}}
    <div class="xfer-row">
      <span class="xfer-ic{{if .OK}} ok{{else}} err{{end}}">{{if .OK}}✓{{else}}✗{{end}}</span>
      <span class="xfer-name">{{.Label}}</span>
      <span class="xfer-badge{{if .OK}} ok{{end}}">{{.Note}}</span>
    </div>
    {{end}}
  </div>
  {{if .Uploaded}}<div class="modal-note">Next: open a file's ⋯ menu to share it, copy it to another server, or move it into a folder. Choose Private when you upload to have hanami encrypt a file before storing it.</div>{{end}}
  <div class="modal-actions"><a class="btn-go" href="/blank" h-get h-target="#modal" h-swap="inner">Done</a></div>
  {{end}}
  {{if .RefreshHref}}<span h-get="{{.RefreshHref}}" h-trigger="load" h-target="#grid" h-swap="inner" style="display:none" aria-hidden="true"></span>{{end}}
</div>`

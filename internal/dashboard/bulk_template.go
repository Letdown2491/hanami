package dashboard

// Bulk-action modals: a server picker for Copy, a folder picker for Move, and a
// zip link for Download. All share the app's modal chrome and stay in the #modal
// layer. The selected shas are threaded through as hidden inputs.

const bulkCopyModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Copy {{.Count}} file{{if ne .Count 1}}s{{end}}</h2>
  <div class="modal-note">Choose where to copy the selected files. Each is verified and re-uploaded if a mirror doesn't land.</div>
  <form method="post" action="/app/bulk-copy-run" h-post h-target="#modal" h-swap="inner">
    {{range .Shas}}<input type="hidden" name="sha" value="{{.}}">{{end}}
    <div class="xfer-list">
      {{range .Servers}}<label class="xfer-row"><input type="checkbox" name="target" value="{{.Value}}" checked><span class="xfer-name">{{.Label}}</span></label>{{end}}
    </div>
    <div class="modal-actions">
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Cancel</a>
      <button class="btn-go" type="submit">Copy</button>
    </div>
  </form>
</div>`

const bulkMoveModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Move {{.Count}} file{{if ne .Count 1}}s{{end}}</h2>
  <p class="mv2-scope">{{if .From}}In {{.FromLabel}} → choose a destination{{else}}Choose a destination folder{{end}}</p>
  {{if or .Targets .From}}
  <div class="mv2-list">
    {{if .From}}
    <form method="post" action="/app/bulk-move-run" h-post h-target="#modal" h-swap="inner">
      {{range .Shas}}<input type="hidden" name="sha" value="{{.}}">{{end}}
      <input type="hidden" name="to" value="">
      <input type="hidden" name="path" value="{{.Path}}">
      <input type="hidden" name="server" value="{{.Server}}">
      <input type="hidden" name="kind" value="{{.Kind}}">
      <input type="hidden" name="q" value="{{.Query}}">
      <input type="hidden" name="view" value="{{.View}}">
      <button class="mv2-out" type="submit"><span class="mv2-lead">↑</span><span class="mv2-name">All Files</span><span class="mv2-tag">move out</span></button>
    </form>
    {{if .Targets}}<div class="mv2-div"></div>{{end}}
    {{end}}
    {{range .Targets}}
    <form method="post" action="/app/bulk-move-run" h-post h-target="#modal" h-swap="inner">
      {{range $.Shas}}<input type="hidden" name="sha" value="{{.}}">{{end}}
      <input type="hidden" name="to" value="{{.ID}}">
      <input type="hidden" name="path" value="{{$.Path}}">
      <input type="hidden" name="server" value="{{$.Server}}">
      <input type="hidden" name="kind" value="{{$.Kind}}">
      <input type="hidden" name="q" value="{{$.Query}}">
      <input type="hidden" name="view" value="{{$.View}}">
      <input type="hidden" name="sort" value="{{$.Sort}}">
      <input type="hidden" name="dir" value="{{$.Dir}}">
      <button class="mv2-row" type="submit" style="padding-left:{{.PadPx}}px"><span class="mv2-glyph"></span><span class="mv2-name">{{.Label}}</span><span class="mv2-count">{{.Count}}</span><span class="mv2-go">→</span></button>
    </form>
    {{end}}
  </div>
  {{else}}
  <p class="modal-note">You don't have any folders yet, make one to file these into.</p>
  {{end}}
  <div class="mv2-div"></div>
  {{range .Shas}}<input type="hidden" class="nf-ctx" name="sha" value="{{.}}">{{end}}
  <input type="hidden" class="nf-ctx" name="from" value="{{.From}}">
  <input type="hidden" class="nf-ctx" name="back" value="{{.Back}}">
  <button class="mv2-new" type="button" h-get="/folder/new" h-include=".nf-ctx" h-target="#modal" h-swap="inner"><span class="mv2-lead">＋</span><span class="mv2-name">New folder…</span></button>
</div>`

const bulkDownloadModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Download {{.Count}} file{{if ne .Count 1}}s{{end}}</h2>
  {{if .Count}}
  <div class="modal-note">Bundled into a single zip archive.{{if .SkippedPrivate}} {{.SkippedPrivate}} private file{{if ne .SkippedPrivate 1}}s{{end}} can't be included.{{end}}</div>
  <div class="modal-actions">
    <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Cancel</a>
    <a class="btn-go" href="{{.ZipHref}}" download="hanami-files.zip" h-boost="false">Download zip</a>
  </div>
  {{else}}
  <div class="modal-note">Nothing to download, the selection has no public files.</div>
  <div class="modal-actions"><a class="btn-go" href="/blank" h-get h-target="#modal" h-swap="inner">Close</a></div>
  {{end}}
</div>`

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
  {{if .Targets}}
  <div class="modal-note">Choose a folder to file the selected files into{{if .From}} — they'll be removed from the current folder{{end}}.</div>
  <div class="movelist">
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
      <button class="move-row" type="submit"><span class="move-ic"></span><span class="move-name">{{.Label}}</span></button>
    </form>
    {{end}}
  </div>
  {{else}}
  <div class="modal-note">You don't have any folders yet.</div>
  <div class="modal-actions"><a class="btn-go" href="/blank" h-get h-target="#modal" h-swap="inner">OK</a></div>
  {{end}}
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
  <div class="modal-note">Nothing to download — the selection has no public files.</div>
  <div class="modal-actions"><a class="btn-go" href="/blank" h-get h-target="#modal" h-swap="inner">OK</a></div>
  {{end}}
</div>`

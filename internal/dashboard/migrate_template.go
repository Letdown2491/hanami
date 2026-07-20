package dashboard

// migrateModalHTML is the Bloom-to-drive migration panel: it imports the
// legacy Bloom-format library (folders, public and private files) into the
// encrypted drive. While a migration runs it polls itself every 2s for live
// progress (helm `every` trigger; the poll stops when the re-render no longer
// carries it). Non-destructive: the original Bloom events are never modified.
const migrateModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true"{{if .Status.Running}} h-get="/migrate-private" h-trigger="every 2s" h-target="#modal" h-swap="inner"{{end}}>
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Import from Bloom</h2>

  {{if .Status.Err}}
    <div class="modal-note swarn">{{.Status.Err}}</div>
  {{else if .Status.Running}}
    <div class="modal-note">Importing your library into the encrypted drive… you can close this; it keeps running, and reopening shows the progress.</div>
    <div class="dura-prog"><div class="dura-bar" style="width:{{.Status.Pct}}%"></div></div>
    <div class="dura-progtext mono">{{.Status.Migrated}} / {{.Status.Total}} published{{if .Status.Total}} · {{.Status.Pct}}%{{end}}</div>
  {{else}}
    {{if .Status.Done}}
    <div class="dura-grid">
      <div class="dura-row"><span class="hdot" style="background:var(--good)"></span><b>{{.Status.Migrated}}</b> item{{if ne .Status.Migrated 1}}s{{end}} imported</div>
    </div>
    {{end}}
    {{if .Pending}}
    <div class="modal-note">{{.Pending}} folder{{if ne .Pending 1}}s{{end}} and file{{if ne .Pending 1}}s{{end}} can be imported into your encrypted drive, so their names and structure live encrypted on your relays. Your existing library is left untouched, so you can re-run this safely.</div>
    {{else if not .Status.Done}}
    <div class="modal-note">Your library is already in the drive, nothing to import.</div>
    {{end}}
  {{end}}

  <div class="modal-actions">
    {{if .Status.Running}}
      <span class="modal-note" style="margin-right:auto">Running in the background…</span>
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Close</a>
    {{else if and .CanRun .Pending}}
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Close</a>
      <button class="btn-go" type="button" h-post="/app/migrate-private" h-target="#modal" h-swap="inner">Import {{.Pending}}</button>
    {{else}}
      <a class="btn-go" href="/blank" h-get h-target="#modal" h-swap="inner">{{if .Status.Done}}Done{{else}}Close{{end}}</a>
    {{end}}
  </div>
</div>`

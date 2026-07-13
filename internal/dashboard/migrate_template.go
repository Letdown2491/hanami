package dashboard

// migrateModalHTML is the private-library migration panel. While a migration
// runs it polls itself every 2s for live progress (helm `every` trigger; the
// poll stops when the re-render no longer carries it). Non-destructive: the
// legacy list is never modified.
const migrateModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true"{{if .Status.Running}} h-get="/migrate-private" h-trigger="every 2s" h-target="#modal" h-swap="inner"{{end}}>
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Migrate private library</h2>

  {{if .Status.Err}}
    <div class="modal-note swarn">{{.Status.Err}}</div>
  {{else if .Status.Running}}
    <div class="modal-note">Verifying &amp; republishing your encrypted files to the new per-file format…</div>
    <div class="dura-prog"><div class="dura-bar" style="width:{{.Status.Pct}}%"></div></div>
    <div class="dura-progtext mono">{{.Status.Checked}} / {{.Status.Total}} · {{.Status.Migrated}} migrated</div>
  {{else}}
    {{if .Status.Done}}
    <div class="dura-grid">
      <div class="dura-row"><span class="hdot" style="background:var(--good)"></span><b>{{.Status.Migrated}}</b> migrated</div>
      {{if .Status.Unreachable}}<div class="dura-row"><span class="hdot h-atrisk"></span><b>{{.Status.Unreachable}}</b> skipped <span class="dura-sub">ciphertext unreachable</span></div>{{end}}
      {{if .Status.Failed}}<div class="dura-row"><span class="hdot h-critical"></span><b>{{.Status.Failed}}</b> failed</div>{{end}}
    </div>
    {{end}}
    {{if .Pending}}
    <div class="modal-note">{{.Pending}} file{{if ne .Pending 1}}s{{end}} can move to the new per-file format (kind 30064). Files whose encrypted bytes can't be fetched are skipped. Your legacy list is left untouched.</div>
    {{else if not .Status.Done}}
    <div class="modal-note">Nothing to migrate — your private files are already on the new format.</div>
    {{end}}
  {{end}}

  <div class="modal-actions">
    {{if .Status.Running}}
      <span class="modal-note" style="margin-right:auto">Running in the background…</span>
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Close</a>
    {{else if and .CanRun .Pending}}
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Close</a>
      <button class="btn-go" type="button" h-post="/app/migrate-private" h-target="#modal" h-swap="inner">Migrate {{.Pending}}</button>
    {{else}}
      <a class="btn-go" href="/blank" h-get h-target="#modal" h-swap="inner">{{if .Status.Done}}Done{{else}}Close{{end}}</a>
    {{end}}
  </div>
</div>`

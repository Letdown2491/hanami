package dashboard

// migrateModalHTML is the Bloom-to-drive migration panel: it imports the
// legacy Bloom-format library (folders, public and private files) into the
// encrypted drive. While a migration runs it polls itself every 2s for live
// progress (helm `every` trigger; the poll stops when the re-render no longer
// carries it). Non-destructive: the original Bloom events are never modified.
const migrateModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm{{if .Status.Running}} no-anim{{end}}" role="dialog" aria-modal="true"{{if .Status.Running}} h-get="/migrate-private" h-trigger="every 2s" h-target="#modal" h-swap="inner"{{end}}>
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">{{if and (eq .Status.Op "reset") .Status.Running}}Reset drive{{else}}Import from Bloom{{end}}</h2>

  {{if .Locked}}
    <div class="modal-note">Some of your files are in a passphrase-locked private list. Enter your passphrase to include them, folders and public files can import without it.</div>
    {{if .UnlockFail}}<div class="modal-note swarn">Incorrect passphrase.</div>{{end}}
    <form class="modal-form" action="/app/migrate-unlock" method="post" h-post h-target="#modal" h-swap="inner">
      <label class="modal-lbl" for="mpw">Private-list passphrase</label>
      <input id="mpw" class="modal-input" type="password" name="passphrase" autofocus autocomplete="off" placeholder="Passphrase">
      <div class="modal-actions">
        <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Close</a>
        <button class="btn-go" type="submit">Unlock</button>
      </div>
    </form>
  {{else}}
    {{if .Status.Err}}
      <div class="modal-note swarn">{{.Status.Err}}</div>
    {{else if .Status.Running}}
      {{if eq .Status.Op "reset"}}
      <div class="modal-note">Resetting the drive (removing its nodes)… you can close this; it keeps running.</div>
      {{else}}
      <div class="modal-note">Importing your library into the encrypted drive… you can close this; it keeps running, and reopening shows the progress.</div>
      {{end}}
      <div class="dura-prog"><div class="dura-bar" style="width:{{.Status.Pct}}%"></div></div>
      <div class="dura-progtext mono">{{.Status.Migrated}} / {{.Status.Total}} {{if eq .Status.Op "reset"}}removed{{else}}published{{end}}{{if .Status.Total}} · {{.Status.Pct}}%{{end}}</div>
    {{else if .Marked}}
      <div class="dura-grid">
        <div class="dura-row"><span class="hdot" style="background:var(--good)"></span>Migrated on <b>{{.MarkedWhen}}</b></div>
      </div>
      {{if .Pending}}<div class="modal-note">{{.Pending}} new item{{if ne .Pending 1}}s{{end}} can still be imported.</div>{{end}}
    {{else}}
      {{if .Status.Done}}
      <div class="dura-grid">
        <div class="dura-row"><span class="hdot" style="background:var(--good)"></span>{{if eq .Status.Op "reset"}}Drive reset, <b>{{.Status.Migrated}}</b> node{{if ne .Status.Migrated 1}}s{{end}} removed{{else}}<b>{{.Status.Migrated}}</b> item{{if ne .Status.Migrated 1}}s{{end}} imported{{end}}</div>
      </div>
      {{end}}
      {{if .Pending}}
      <div class="modal-note">{{.Pending}} folder{{if ne .Pending 1}}s{{end}} and file{{if ne .Pending 1}}s{{end}} can be imported into your encrypted drive, so their names and structure live encrypted on your relays. Your existing library is left untouched, so you can re-run this safely.</div>
      {{else if .CanMark}}
      <div class="modal-note">Your library is already in the drive. Mark it done so hanami won't offer to import again on your other devices.</div>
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
        <button class="btn-go" type="button" h-post="/app/migrate-private" h-target="#modal" h-swap="inner">Import {{.Pending}} item{{if ne .Pending 1}}s{{end}}</button>
      {{else if .CanMark}}
        <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Close</a>
        <button class="btn-go" type="button" h-post="/app/migrate-mark" h-target="#modal" h-swap="inner">Mark as migrated</button>
      {{else}}
        <a class="btn-go" href="/blank" h-get h-target="#modal" h-swap="inner">{{if .Status.Done}}Done{{else}}Close{{end}}</a>
      {{end}}
    </div>

    {{if and .HasDriveNodes .CanRun (not .Status.Running)}}
    <div class="modal-note" style="margin-top:14px;border-top:1px solid var(--line);padding-top:12px">Start over? <button type="button" class="menu-del" style="background:none;border:0;padding:0;font:inherit;cursor:pointer" h-post="/app/drive-reset" h-target="#modal" h-swap="inner" h-confirm="Reset the drive? This removes every folder and file from your encrypted drive so you can re-import from a clean slate. Your legacy library and your actual files are NOT touched.">Reset drive…</button></div>
    {{end}}
  {{end}}
</div>`

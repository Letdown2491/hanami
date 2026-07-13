package dashboard

// durabilityModalHTML is the durability panel. It shows HEAD-verified numbers
// once a scrub has run (else a /list-derived estimate), and while a scrub runs
// it polls itself every 2s for live progress (helm `every` trigger; the poll
// stops on its own when the re-render no longer carries the trigger).
const durabilityModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true"{{if .Scrub.Running}} h-get="/durability" h-trigger="every 2s" h-target="#modal" h-swap="inner"{{end}}>
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Durability</h2>

  {{if .Scrub.Running}}
    <div class="modal-note">Verifying every copy across your servers…</div>
    <div class="dura-prog"><div class="dura-bar" style="width:{{.Scrub.Pct}}%"></div></div>
    <div class="dura-progtext mono">{{.Scrub.Checked}} / {{.Scrub.Total}} checked · {{.Scrub.Repaired}} repaired</div>
  {{else if .Scrub.Verified}}
    <div class="dura-top">
      {{template "dura-meter" .Scrub}}
      <p class="dura-headline"><b>{{.Scrub.Healthy}}</b> of <b>{{.Scrub.Total}}</b> file{{if ne .Scrub.Total 1}}s{{end}} meet your {{.Health.Target}}-copy target.</p>
    </div>
    <div class="dura-grid">
      <div class="dura-row"><span class="hdot" style="background:var(--good)"></span><b>{{.Scrub.Healthy}}</b> healthy <span class="dura-sub">≥ {{.Health.Target}} copies</span></div>
      {{if .Scrub.AtRisk}}<div class="dura-row"><span class="hdot h-atrisk"></span><b>{{.Scrub.AtRisk}}</b> at risk</div>{{end}}
      {{if .Scrub.Critical}}<div class="dura-row"><span class="hdot h-critical"></span><b>{{.Scrub.Critical}}</b> critical <span class="dura-sub">single copy</span></div>{{end}}
      {{if .Scrub.Missing}}<div class="dura-row"><span class="hdot h-missing"></span><b>{{.Scrub.Missing}}</b> missing</div>{{end}}
      {{if .Scrub.Sunsetting}}<div class="dura-row"><span class="hdot h-atrisk"></span><b>{{.Scrub.Sunsetting}}</b> expiring soon <span class="dura-sub">server Sunset · replaced ahead of expiry</span></div>{{end}}
    </div>
    <div class="modal-note">HEAD-verified{{if .LastRunAgo}} {{.LastRunAgo}}{{end}}.{{if .Scrub.Repaired}} Added copies to {{.Scrub.Repaired}} file{{if ne .Scrub.Repaired 1}}s{{end}} last run.{{end}}</div>
  {{else}}
    <div class="dura-top">
      {{template "dura-meter" .Health}}
      <p class="dura-headline"><b>{{.Health.Healthy}}</b> of <b>{{.Health.Total}}</b> file{{if ne .Health.Total 1}}s{{end}} meet your {{.Health.Target}}-copy target.</p>
    </div>
    <div class="dura-grid">
      <div class="dura-row"><span class="hdot" style="background:var(--good)"></span><b>{{.Health.Healthy}}</b> healthy <span class="dura-sub">≥ {{.Health.Target}} copies</span></div>
      {{if .Health.AtRisk}}<div class="dura-row"><span class="hdot h-atrisk"></span><b>{{.Health.AtRisk}}</b> at risk</div>{{end}}
      {{if .Health.Critical}}<div class="dura-row"><span class="hdot h-critical"></span><b>{{.Health.Critical}}</b> critical <span class="dura-sub">single copy</span></div>{{end}}
    </div>
    <div class="modal-note">Estimated from server listings. A check verifies every copy directly (HEAD /<sha>, which works even where /list doesn't) and repairs gaps. No files are ever deleted.</div>
  {{end}}

  <div class="modal-actions">
    {{if .Scrub.Running}}
      <span class="modal-note" style="margin-right:auto">Running in the background…</span>
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Close</a>
    {{else if .CanRepair}}
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Close</a>
      <button class="btn-go" type="button" h-post="/app/repair" h-target="#modal" h-swap="inner">Check &amp; repair now</button>
    {{else}}
      <span class="modal-note" style="margin-right:auto">Sign in with a bunker to repair.</span>
      <a class="btn-go" href="/blank" h-get h-target="#modal" h-swap="inner">Close</a>
    {{end}}
  </div>
</div>`

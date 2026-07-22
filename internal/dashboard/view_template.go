package dashboard

// viewModalHTML is the file-details modal fragment helm swaps into #modal.
// The backdrop and × are hypermedia links that clear #modal (no JS).
const viewModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card{{if or (eq .MediaKind "pdf") (eq .MediaKind "text")}} modal-read{{end}}" role="dialog" aria-modal="true" aria-labelledby="view-title">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title" id="view-title">{{.Name}}</h2>
  <div class="modal-meta">
    <span><b>Size</b> {{.Size}}</span>
    <span><b>Type</b> {{.Type}}</span>
    {{if .Dim}}<span><b>Dimensions</b> {{.Dim}}</span>{{end}}
    <span><b>Where</b> {{.Where}}</span>
  </div>
  <div class="modal-hash"><b>Hash</b> <span class="mono">{{.Sha}}</span></div>
  {{range .Locations}}<div class="modal-url"><b>{{.Label}}</b> <input class="mono" readonly value="{{.URL}}"></div>{{end}}
  {{if .BlossomURI}}<div class="modal-url"><b title="Resolves across all your servers (BUD-10), not pinned to one">Blossom link</b> <input class="mono" readonly value="{{.BlossomURI}}"></div>{{end}}
  <div class="modal-preview">
    {{if eq .MediaKind "image"}}<img src="{{.MediaURL}}" alt="{{.Name}}">
    {{else if eq .MediaKind "video"}}<video controls preload="metadata" src="{{.MediaURL}}"></video>
    {{else if eq .MediaKind "audio"}}<audio controls src="{{.MediaURL}}"></audio>
    {{else if eq .MediaKind "pdf"}}<iframe class="pdf-frame" src="{{.MediaURL}}#view=FitH" title="{{.Name}}"></iframe><div class="modal-noprev pdf-fallback">No PDF viewer? · <a href="{{.MediaURL}}" target="_blank" rel="noopener">open in a new tab</a></div>
    {{else if eq .MediaKind "text"}}<iframe class="text-frame" src="/textview?sha={{.Sha}}" title="{{.Name}}" sandbox></iframe><div class="modal-noprev pdf-fallback">· <a href="{{.MediaURL}}" target="_blank" rel="noopener">open raw</a></div>
    {{else}}<div class="modal-noprev">No inline preview · <a href="{{.MediaURL}}" target="_blank" rel="noopener">open in a new tab</a></div>{{end}}
  </div>
  <div class="modal-actions"><a class="btn-go" href="{{if .Private}}{{.MediaURL}}{{else}}/download?sha={{.Sha}}{{end}}"{{if .Private}} target="_blank" rel="noopener"{{else}} download="{{.Name}}"{{end}}>Download</a><a class="btn-ghost view-close" href="/blank" h-get h-target="#modal" h-swap="inner">Close</a></div>
</div>`

package dashboard

// newFolderModalHTML — create a folder under the current location. Posts to
// /app/folder-new, which publishes a fresh kind-30000 event and opens it.
const newFolderModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">New folder</h2>
  <form class="modal-form" action="/app/folder-new" method="post" h-post h-target="#modal" h-swap="inner">
    <input type="hidden" name="path" value="{{.Parent}}">
    <input type="hidden" name="back" value="{{.Back}}">
    <label class="modal-lbl" for="nf">Folder name</label>
    <input id="nf" class="modal-input" type="text" name="name" autofocus autocomplete="off" placeholder="e.g. Vacation">
    <div class="modal-note">Created in <b>{{.ParentLabel}}</b>.</div>
    <div class="modal-actions">
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Cancel</a>
      <button class="btn-go" type="submit">Create folder</button>
    </div>
  </form>
</div>`

// renameModalHTML — edit a file's name. Saving posts to /app/rename, which
// writes the name onto the file's own reference event (kind:30065 public /
// kind:30064 private) and reloads the current view via H-Redirect. Works for any
// file, foldered or not. Pure hypermedia; no project JS.
const renameModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Rename</h2>
  <form class="modal-form" action="/app/rename" method="post" h-post h-target="#modal" h-swap="inner">
    <input type="hidden" name="sha" value="{{.Sha}}">
    <input type="hidden" name="back" value="{{.Back}}">
    <label class="modal-lbl" for="rn">Name</label>
    <input id="rn" class="modal-input" type="text" name="name" value="{{.Name}}" autofocus autocomplete="off" placeholder="e.g. sunset.jpg">
    <div class="modal-note">The bytes are addressed by hash — this only changes the file's name.{{if .Private}} It's re-encrypted into your private index.{{end}}</div>
    <div class="modal-actions">
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Cancel</a>
      <button class="btn-go" type="submit">Save name</button>
    </div>
  </form>
</div>`

// uploadModalHTML — the upload dialog: pick a file, name it, choose public or
// private, select destination servers, and optionally file it into a folder.
// Posts multipart to /app/upload (returns the transfer-result modal). The one
// line of inline JS mirrors the file's name into the Name field so it's editable
// (no-JS still works: the field just stays blank → the file's own name is used).
const uploadModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Upload</h2>
  <form class="modal-form up-form" method="post" action="/app/upload" enctype="multipart/form-data" h-post h-target="#modal" h-swap="inner">
    <input type="hidden" name="tsel" value="1">
    <input type="hidden" name="back" value="{{.Back}}">

    <label class="upbtn up-pick">{{icoUpload}} Choose a file…
      <input type="file" name="file">
    </label>
    <div class="up-fname"></div>

    <label class="modal-lbl" for="up-name">Name <span class="up-opt">(optional)</span></label>
    <input id="up-name" class="modal-input" type="text" name="name" autocomplete="off" placeholder="Keeps the file's own name">

    {{if .CanEncrypt}}
    <div class="modal-lbl">Visibility</div>
    <div class="up-vis">
      <label><input type="radio" name="private" value="0" checked> <b>Public</b> — stored as-is</label>
      <label><input type="radio" name="private" value="1"> {{icoLock}} <b>Private</b> — encrypted</label>
    </div>
    {{else}}<input type="hidden" name="private" value="0">{{end}}

    <div class="modal-lbl">Store on</div>
    <div class="up-targets">
      {{range .Targets}}<label class="up-target"><input type="checkbox" name="target" value="{{.Value}}"{{if .Checked}} checked{{end}}> {{.Label}}</label>{{end}}
    </div>

    {{if .Folders}}
    <label class="modal-lbl" for="up-folder">File into <span class="up-opt">(optional)</span></label>
    <select id="up-folder" class="modal-input" name="folder">
      <option value="">— No folder —</option>
      {{range .Folders}}<option value="{{.ID}}"{{if .Selected}} selected{{end}}>{{.Label}}</option>{{end}}
    </select>
    {{end}}

    <div class="modal-actions">
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Cancel</a>
      <button class="btn-go" type="submit">Upload</button>
    </div>
  </form>
</div>`

// moveModalHTML — file a blob into one of the user's folders. Each target posts
// to /app/move (add-to-target, remove-from-source). Reloads the view on success.
const moveModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Move “{{.Name}}”</h2>
  {{if .Targets}}
  <div class="modal-note">Choose a folder to file this into{{if .From}} — it'll be removed from the current folder{{end}}.</div>
  <div class="movelist">
    {{range .Targets}}
    <form action="/app/move" method="post" h-post h-target="#modal" h-swap="inner">
      <input type="hidden" name="sha" value="{{$.Sha}}">
      <input type="hidden" name="path" value="{{$.From}}">
      <input type="hidden" name="to" value="{{.ID}}">
      <input type="hidden" name="back" value="{{$.Back}}">
      <button class="move-row" type="submit" {{if .Here}}disabled{{end}}>
        <span class="move-ic"></span><span class="move-name">{{.Label}}</span>{{if .Here}}<span class="move-here">here</span>{{end}}
      </button>
    </form>
    {{end}}
  </div>
  {{if .From}}
  <form class="move-remove" action="/app/move" method="post" h-post h-target="#modal" h-swap="inner">
    <input type="hidden" name="sha" value="{{.Sha}}">
    <input type="hidden" name="path" value="{{.From}}">
    <input type="hidden" name="to" value="">
    <input type="hidden" name="back" value="{{.Back}}">
    <button class="btn-ghost" type="submit">Remove from this folder</button>
  </form>
  {{end}}
  {{else}}
  <div class="modal-note">You don't have any folders yet. Folder creation is coming soon.</div>
  <div class="modal-actions"><a class="btn-go" href="/blank" h-get h-target="#modal" h-swap="inner">OK</a></div>
  {{end}}
</div>`

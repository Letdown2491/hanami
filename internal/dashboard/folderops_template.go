package dashboard

// newFolderModalHTML, create a folder under the current location. Posts to
// /app/folder-new, which publishes a fresh kind-30000 event and opens it.
const newFolderModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">New folder</h2>
  <form class="modal-form" action="/app/folder-new" method="post" h-post h-target="#modal" h-swap="inner">
    <input type="hidden" name="path" value="{{.Parent}}">
    <input type="hidden" name="back" value="{{.Back}}">
    {{if .Shas}}{{range .Shas}}<input type="hidden" name="sha" value="{{.}}">{{end}}<input type="hidden" name="from" value="{{.From}}">{{end}}
    <label class="modal-lbl" for="nf">Folder name</label>
    <input id="nf" class="modal-input" type="text" name="name" autofocus autocomplete="off" placeholder="e.g. Vacation">
    <div class="modal-note">{{if .Shas}}Creates the folder and files your {{len .Shas}} file{{if ne (len .Shas) 1}}s{{end}} into it.{{else}}Created in <b>{{.ParentLabel}}</b>.{{end}}</div>
    <div class="modal-actions">
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Cancel</a>
      <button class="btn-go" type="submit">{{if .Shas}}Create &amp; move{{else}}Create folder{{end}}</button>
    </div>
  </form>
</div>`

// renameModalHTML, edit a file's name. Saving posts to /app/rename, which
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
    <div class="modal-note">The bytes are addressed by hash, this only changes the file's name.{{if .Private}} It's re-encrypted into your private index.{{end}}</div>
    <div class="modal-actions">
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Cancel</a>
      <button class="btn-go" type="submit">Save name</button>
    </div>
  </form>
</div>`

// uploadModalHTML, the upload dialog: pick a file, name it, choose public or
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
      <label><input type="radio" name="private" value="0" checked> <b>Public</b>, stored as-is</label>
      <label><input type="radio" name="private" value="1"> {{icoLock}} <b>Private</b>, encrypted</label>
    </div>
    {{else}}<input type="hidden" name="private" value="0">{{end}}

    <div class="modal-lbl">Store on</div>
    <div class="up-targets">
      {{range .Targets}}<label class="up-target"><input type="checkbox" name="target" value="{{.Value}}"{{if .Checked}} checked{{end}}> {{.Label}}</label>{{end}}
    </div>

    {{if .Folders}}
    <label class="modal-lbl" for="up-folder">File into <span class="up-opt">(optional)</span></label>
    <select id="up-folder" class="modal-input" name="folder">
      <option value="">No folder</option>
      {{range .Folders}}<option value="{{.ID}}"{{if .Selected}} selected{{end}}>{{.Label}}</option>{{end}}
    </select>
    {{end}}

    <div class="modal-actions">
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Cancel</a>
      <button class="btn-go" type="submit">Upload</button>
    </div>
  </form>
</div>`

// moveModalHTML, file a blob into one of the user's folders. Each target posts
// to /app/move (add-to-target, remove-from-source). Reloads the view on success.
const moveModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Move <em>{{.Name}}</em></h2>
  <p class="mv2-scope">{{if .From}}In {{.FromLabel}} → choose a destination{{else}}Choose a destination folder{{end}}</p>
  {{if or .Targets .From}}
  <div class="mv2-list">
    {{if .From}}
    <form action="/app/move" method="post" h-post h-target="#modal" h-swap="inner">
      <input type="hidden" name="sha" value="{{.Sha}}">
      <input type="hidden" name="path" value="{{.From}}">
      <input type="hidden" name="to" value="">
      <input type="hidden" name="back" value="{{.Back}}">
      <button class="mv2-out" type="submit"><span class="mv2-lead">↑</span><span class="mv2-name">All Files</span><span class="mv2-tag">move out</span></button>
    </form>
    {{if .Targets}}<div class="mv2-div"></div>{{end}}
    {{end}}
    {{range .Targets}}
    <form action="/app/move" method="post" h-post h-target="#modal" h-swap="inner">
      <input type="hidden" name="sha" value="{{$.Sha}}">
      <input type="hidden" name="path" value="{{$.From}}">
      <input type="hidden" name="to" value="{{.ID}}">
      <input type="hidden" name="back" value="{{$.Back}}">
      <button class="mv2-row{{if .Here}} here{{end}}" type="submit" style="padding-left:{{.PadPx}}px"{{if .Here}} disabled{{end}}>
        <span class="mv2-glyph"></span><span class="mv2-name">{{.Label}}</span>{{if .Here}}<span class="mv2-here">here</span>{{else}}<span class="mv2-count">{{.Count}}</span><span class="mv2-go">→</span>{{end}}
      </button>
    </form>
    {{end}}
  </div>
  {{else}}
  <p class="modal-note">You don't have any folders yet, make one to file this into.</p>
  {{end}}
  <div class="mv2-div"></div>
  <button class="mv2-new" type="button" h-get="{{.NewFolderHref}}" h-target="#modal" h-swap="inner"><span class="mv2-lead">＋</span><span class="mv2-name">New folder…</span></button>
</div>`

// renameFolderModalHTML, rename a folder in place. A real path-rename: the
// folder and its subtree are re-addressed under the new leaf, so path and label
// stay consistent (unlike a display-only name change).
const renameFolderModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Rename folder</h2>
  <form class="modal-form" action="/app/folder-rename" method="post" h-post h-target="#modal" h-swap="inner">
    <input type="hidden" name="id" value="{{.ID}}">
    <input type="hidden" name="back" value="{{.Back}}">
    <label class="modal-lbl" for="rnf">Name</label>
    <input id="rnf" class="modal-input" type="text" name="name" value="{{.Name}}" autofocus autocomplete="off" spellcheck="false" placeholder="e.g. Photos">
    <div class="modal-note">Renames the folder and re-addresses its subfolders. Your files aren't moved or renamed.</div>
    <div class="modal-actions">
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Cancel</a>
      <button class="btn-go" type="submit">Save name</button>
    </div>
  </form>
</div>`

// moveFolderModalHTML, relocate a folder (and its subtree) under a new parent or
// to the top level. Each target posts the destination parent path to
// /app/folder-move; the folder is re-addressed at its new path.
const moveFolderModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Move folder <em>{{.Name}}</em></h2>
  <p class="mv2-scope">Choose where to move it</p>
  {{if or .Targets .CanRoot}}
  <div class="mv2-list">
    {{if .CanRoot}}
    <form action="/app/folder-move" method="post" h-post h-target="#modal" h-swap="inner">
      <input type="hidden" name="id" value="{{.ID}}">
      <input type="hidden" name="to" value="">
      <input type="hidden" name="back" value="{{.Back}}">
      <button class="mv2-out" type="submit"><span class="mv2-lead">↑</span><span class="mv2-name">All Files</span><span class="mv2-tag">top level</span></button>
    </form>
    {{if .Targets}}<div class="mv2-div"></div>{{end}}
    {{end}}
    {{range .Targets}}
    <form action="/app/folder-move" method="post" h-post h-target="#modal" h-swap="inner">
      <input type="hidden" name="id" value="{{$.ID}}">
      <input type="hidden" name="to" value="{{.Path}}">
      <input type="hidden" name="back" value="{{$.Back}}">
      <button class="mv2-row" type="submit" style="padding-left:{{.PadPx}}px">
        <span class="mv2-glyph"></span><span class="mv2-name">{{.Label}}</span><span class="mv2-go">→</span>
      </button>
    </form>
    {{end}}
  </div>
  {{else}}
  <p class="modal-note">There's nowhere else to move this folder to yet.</p>
  {{end}}
</div>`

// mergeFolderModalHTML dissolves a folder (and its subtree) into another folder:
// the source's files and subfolders move over (same-named subfolders union) and
// the source is removed. Each target posts to /app/folder-merge. No root row —
// merging into the top level isn't offered.
const mergeFolderModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Merge folder <em>{{.Name}}</em></h2>
  <p class="mv2-scope">Its files and subfolders move into the folder you pick, then <em>{{.Name}}</em> is removed. Nothing is deleted from your servers.</p>
  {{if .Targets}}
  <div class="mv2-list">
    {{range .Targets}}
    <form action="/app/folder-merge" method="post" h-post h-target="#modal" h-swap="inner">
      <input type="hidden" name="id" value="{{$.ID}}">
      <input type="hidden" name="to" value="{{.Path}}">
      <input type="hidden" name="back" value="{{$.Back}}">
      <button class="mv2-row" type="submit" style="padding-left:{{.PadPx}}px">
        <span class="mv2-glyph"></span><span class="mv2-name">{{.Label}}</span><span class="mv2-go">→</span>
      </button>
    </form>
    {{end}}
  </div>
  {{else}}
  <p class="modal-note">There's no other folder to merge this into yet.</p>
  {{end}}
</div>`

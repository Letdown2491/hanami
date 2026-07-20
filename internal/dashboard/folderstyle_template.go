package dashboard

// customizeFolderModalHTML is the folder color + emoji picker. JS-free: colors and
// curated emojis are styled radio inputs; a free-text field (emoji_custom) overrides
// the curated pick server-side. Posts to /app/folder-style and swaps the view.
const customizeFolderModalHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Customize “{{.Name}}”</h2>
  <form class="modal-form" action="/app/folder-style" method="post" h-post h-target="#modal" h-swap="inner">
    <input type="hidden" name="id" value="{{.ID}}">
    <input type="hidden" name="back" value="{{.Back}}">

    <div class="cz-label">Color</div>
    <div class="cz-swatches">
      <label class="cz-swatch cz-none" title="None"><input type="radio" name="color" value=""{{if not .Color}} checked{{end}}><span class="cz-chip"></span></label>
      {{range .Colors}}<label class="cz-swatch tag-{{.}}" title="{{.}}"><input type="radio" name="color" value="{{.}}"{{if eq $.Color .}} checked{{end}}><span class="cz-chip"></span></label>{{end}}
    </div>

    <div class="cz-label">Icon</div>
    <div class="cz-emojis">
      <label class="cz-emoji cz-none" title="None"><input type="radio" name="emoji" value=""{{if not .Emoji}} checked{{end}}><span>∅</span></label>
      {{range .Emojis}}<label class="cz-emoji" title="{{.}}"><input type="radio" name="emoji" value="{{.}}"{{if eq $.Emoji .}} checked{{end}}><span>{{.}}</span></label>{{end}}
    </div>
    <input class="modal-input" type="text" name="emoji_custom" placeholder="…or paste any emoji" value="{{.CustomEmoji}}" autocomplete="off" maxlength="16">

    <div class="modal-actions">
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Cancel</a>
      <button class="btn-go" type="submit">Save</button>
    </div>
  </form>
</div>`

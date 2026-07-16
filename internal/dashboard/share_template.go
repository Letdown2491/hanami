package dashboard

// Share-link templates: three modals injected into the library's #modal (create
// dialog, created-link, manage list) and two standalone public pages served at
// /s/<id> (the recipient's landing page, and an expired/not-found page). The
// public pages reuse the shared sumi stylesheet plus a little share-only CSS.

const shareDialogHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Share <em>{{.Name}}</em></h2>
  <form class="modal-form" action="/app/share" method="post" h-post h-target="#modal" h-swap="inner">
    <input type="hidden" name="sha" value="{{.Sha}}">
    <input type="hidden" name="back" value="{{.Back}}">
    <div class="modal-lbl">Who can access</div>
    <div class="share-mode">
      <input class="share-mode-radio" type="radio" name="mode" value="anyone" id="sm-any" checked>
      <label class="share-mode-opt" for="sm-any"><span class="share-mode-t">Anyone with the link</span><span class="share-mode-d">Everyone you send the link to can view it.</span></label>
      <input class="share-mode-radio" type="radio" name="mode" value="npub" id="sm-npub">
      <label class="share-mode-opt" for="sm-npub"><span class="share-mode-t">A specific person</span><span class="share-mode-d">Only the npub you name, after they sign in with their Nostr key.</span></label>
      <div class="share-npub"><input class="modal-input" name="npub" type="text" placeholder="npub1…" autocomplete="off" spellcheck="false"></div>
    </div>
    <label class="modal-lbl" for="sh-exp">Link expires</label>
    <select id="sh-exp" class="modal-input" name="expiry">{{range .Options}}<option value="{{.Value}}"{{if eq .Value "7d"}} selected{{end}}>{{.Label}}</option>{{end}}</select>
    <div class="modal-note">Your server decrypts and serves the file, so the link works only while your instance is online, and stops the moment it expires or you revoke it.</div>
    <div class="modal-actions">
      <a class="btn-ghost" href="/blank" h-get h-target="#modal" h-swap="inner">Cancel</a>
      <button class="btn-go" type="submit">Create link</button>
    </div>
  </form>
</div>`

const shareCreatedHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Link ready</h2>
  <div class="share-ready-file">{{.Name}}</div>
  <div class="share-ready-meta">{{.To}} · {{.Expires}}</div>
  <div class="share-link-row">
    <input id="share-link" class="modal-input" type="text" value="{{.Link}}" readonly aria-label="Share link" spellcheck="false">
    <button type="button" class="sbtn-copy" data-copy="#share-link">Copy link</button>
  </div>
  <div class="modal-note">Manage or revoke this link later from your account menu → Shared links.</div>
  <div class="modal-actions">
    <form action="/app/share-revoke" method="post" h-post h-target="#modal" h-swap="inner"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="back" value="{{.Back}}"><button class="btn-ghost" type="submit">Revoke</button></form>
    <a class="btn-go" href="/blank" h-get h-target="#modal" h-swap="inner">Done</a>
  </div>
</div>`

// sharesPageHTML is the full "Shared links" page (its own window, like Settings),
// so the list has room to breathe and scales past a handful of shares.
var sharesPageHTML = htmlHead(styleCSS+finderCSS+settingsCSS) + wallpaperStyleBlock + `
<div class="finder" h-boost>
  <div class="toolbar">
    <a class="brand" href="/" title="hanami" aria-label="hanami, home">` + brandSVG + `</a>
    <nav class="crumbs"><a href="/">Home</a><span class="sep">/</span><span class="here">Shared links</span></nav>
    <div class="tools"><a class="tb-btn" href="/">← Library</a></div>
  </div>
  <div class="split">
    <main class="main">
      <div class="pane">
        <h2 class="pane-title">Shared links</h2>
        <div class="pane-sub">Links you've created to share private files. Each decrypts and serves through this server, so revoking one (or letting it expire) cuts off access.</div>
        {{if .Shares}}
        <div class="scard">
          {{range .Shares}}<div class="srow">
            <div class="srow-main">
              <div class="srow-label">{{.Name}}</div>
              <div class="srow-desc"><span class="share-chip{{if .Gated}} gated{{end}}">{{.To}}</span> · {{.Expires}}</div>
            </div>
            <div class="srow-ctl">
              <button type="button" class="sbtn-copy" data-copy="#sl-{{.ID}}">Copy link</button>
              <form method="post" action="/app/share-revoke" h-post><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="back" value="/shares"><button class="sbtn-del" type="submit">Revoke</button></form>
              <input id="sl-{{.ID}}" class="sr-only" type="text" value="{{.Link}}" readonly tabindex="-1" aria-hidden="true">
            </div>
          </div>{{end}}
        </div>
        {{else}}<div class="scard"><div class="share-empty">No active share links.<span class="share-empty-sub">Open a private file and choose Share to make one.</span></div></div>{{end}}
      </div>
    </main>
  </div>
</div>
` + helmFoot

// shareExtraCSS styles the standalone public share pages (on top of styleCSS).
const shareExtraCSS = `
.share-page{min-height:100dvh;display:flex;align-items:center;justify-content:center;padding:1.5rem}
.share-card{width:100%;max-width:640px;display:flex;flex-direction:column;gap:1rem;padding:1.6rem;
  background:var(--panel);border:1px solid var(--line);border-radius:16px;box-shadow:0 24px 60px -28px rgba(0,0,0,.45)}
.share-mark{font-family:var(--serif);font-weight:600;font-size:1.4rem;letter-spacing:-.01em}
.share-mark .seal{color:var(--accent);font-size:.42em;vertical-align:.5em;margin-left:.12em}
.share-name{font-family:var(--serif);font-size:1.4rem;font-weight:600;margin:0;word-break:break-word}
.share-media{display:flex;justify-content:center;background:var(--bg);border:1px solid var(--line);border-radius:10px;overflow:hidden;min-height:80px}
.share-media img,.share-media video{max-width:100%;max-height:70dvh;display:block}
.share-media audio{width:100%;margin:1rem}
.share-media iframe{width:100%;height:70dvh;border:none}
.share-noprev{color:var(--muted);padding:2rem;font-size:.9rem}
.share-actions{display:flex;gap:.6rem}
.share-fine{color:var(--muted);font-family:var(--mono);font-size:.72rem}
.share-gone{text-align:center;gap:.6rem}
.share-gone h1{font-family:var(--serif);font-weight:600;font-size:1.5rem;margin:0}
.share-gone p{color:var(--muted);margin:0}
.share-err{color:var(--accent);font-size:.85rem;margin:0}
`

var shareViewHTML = htmlHead(styleCSS+shareExtraCSS) + `
<div class="share-page"><div class="share-card">
  <div class="share-mark">hanami<span class="seal">▪</span></div>
  <h1 class="share-name">{{.Name}}</h1>
  <div class="share-media">
    {{if eq .Kind "image"}}<img src="{{.Raw}}" alt="{{.Name}}">
    {{else if eq .Kind "video"}}<video controls preload="metadata" src="{{.Raw}}"></video>
    {{else if eq .Kind "audio"}}<audio controls src="{{.Raw}}"></audio>
    {{else if eq .Kind "pdf"}}<iframe src="{{.Raw}}" title="{{.Name}}"></iframe>
    {{else}}<div class="share-noprev">No inline preview for this file type.</div>{{end}}
  </div>
  <div class="share-actions"><a class="btn-go" href="{{.Raw}}" download="{{.Name}}">Download</a></div>
  <div class="share-fine">Shared via hanami · {{.Expires}}</div>
</div></div>
</body></html>`

var shareGoneHTML = htmlHead(styleCSS+shareExtraCSS) + `
<div class="share-page"><div class="share-card share-gone">
  <div class="share-mark">hanami<span class="seal">▪</span></div>
  <h1>This link isn't available</h1>
  <p>It may have expired, been revoked, or never existed.</p>
</div></div>
</body></html>`

// shareAuthHTML is the sign-in page for an npub-gated share: the recipient proves
// they control the target npub with their NIP-07 extension (the same hextjs dance
// as member sign-in, but bound to /s/<id>/verify and issuing only a share grant).
var shareAuthHTML = htmlHead(styleCSS+shareExtraCSS) + `
<div class="share-page"><div class="share-card share-gone">
  <div class="share-mark">hanami<span class="seal">▪</span></div>
  <h1>Private share</h1>
  <p>This file was shared with a specific person. Sign in with your Nostr key to view it.</p>
  <div class="needs-ext">
    <form action="/s/{{.ID}}/challenge" method="post" h-post>
      <button class="nip07btn" type="submit">Sign in with Nostr</button>
    </form>
    <div class="signin-status nip07-status" aria-live="polite"><span class="spin"></span>Waiting for your extension…</div>
  </div>
  <p class="share-fine">Requires a NIP-07 browser extension (Alby, nos2x, …).</p>
  {{if .Err}}<p class="share-err">That key isn't the one this file was shared with.</p>{{end}}
</div></div>
<script src="/helm.js" defer></script>
<script type="module" src="/hext.js"></script>
</body></html>`

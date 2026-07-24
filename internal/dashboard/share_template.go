package dashboard

// Share-link templates: three modals injected into the library's #modal (create
// dialog, created-link, manage list) and two standalone public pages served at
// /s/<id> (the recipient's landing page, and an expired/not-found page). The
// public pages reuse the shared sumi stylesheet plus a little share-only CSS.

const shareDialogHTML = `
<a class="modal-backdrop" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close"></a>
<div class="modal-card modal-sm" role="dialog" aria-modal="true">
  <a class="modal-x" href="/blank" h-get h-target="#modal" h-swap="inner" aria-label="Close" title="Close">×</a>
  <h2 class="modal-title">Share <em>{{.Title}}</em></h2>
  <form class="modal-form" action="{{.Action}}" method="post" h-post h-target="#modal" h-swap="inner">
    <input type="hidden" name="{{.TargetName}}" value="{{.TargetValue}}">
    <input type="hidden" name="back" value="{{.Back}}">
    <div class="modal-lbl">Who can access</div>
    <div class="share-mode">
      <input class="share-mode-radio" type="radio" name="mode" value="anyone" id="sm-any"{{if ne .DefaultMode "npub"}} checked{{end}}>
      <label class="share-mode-opt" for="sm-any"><span class="share-mode-t">Anyone with the link</span><span class="share-mode-d">Everyone you send the link to can view it.</span></label>
      <input class="share-mode-radio" type="radio" name="mode" value="npub" id="sm-npub"{{if eq .DefaultMode "npub"}} checked{{end}}>
      <label class="share-mode-opt" for="sm-npub"><span class="share-mode-t">A specific person</span><span class="share-mode-d">Only the npub you name, after they sign in with their Nostr key.</span></label>
      <div class="share-npub"><input class="modal-input" name="npub" type="text" placeholder="npub1…" autocomplete="off" spellcheck="false"></div>
    </div>
    <label class="modal-lbl" for="sh-exp">Link expires</label>
    <select id="sh-exp" class="modal-input" name="expiry">{{$e := .DefaultExp}}{{range .Options}}<option value="{{.Value}}"{{if eq .Value $e}} selected{{end}}>{{.Label}}</option>{{end}}</select>
    <div class="modal-note">{{.Note}} The link works only while your instance is online, and stops the moment it expires or you revoke it.</div>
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
  <div class="modal-note">Manage or revoke this link later from <b>Shared</b> in the sidebar.</div>
  <div class="modal-actions">
    <form action="/app/share-revoke" method="post" h-post h-target="#modal" h-swap="inner" h-confirm="Revoke this link? Anyone you already sent it to will lose access."><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="back" value="{{.Back}}"><button class="btn-ghost" type="submit">Revoke</button></form>
    <a class="btn-go" href="/blank" h-get h-target="#modal" h-swap="inner">Done</a>
  </div>
</div>`

// sharesPaneDefine is the "Shared links" content rendered in the library shell's
// main pane (when .SharedActive). Parsed into the library template alongside
// duraMeterDefine, so /shares reuses the sidebar + chrome instead of a standalone
// page. Link-centric: each active share with its audience, expiry, and revoke.
const sharesPaneDefine = `{{define "shares-pane"}}<div class="pane pane-wide" id="shares-pane">{{template "shares-pane-inner" .}}</div>{{end}}
{{define "shares-pane-oob"}}<div id="shares-pane" h-oob="inner">{{template "shares-pane-inner" .}}</div>{{end}}
{{define "shares-pane-inner"}}
  {{if .Shares}}
  <div class="pane-sub pane-sub-top">{{len .Shares}} active link{{if ne (len .Shares) 1}}s{{end}}, each served through this server. Revoking one or letting it expire stops it, though a public file stays reachable by anyone who already has its hash.</div>
  <table class="list share-tbl">
    <thead><tr><th>File</th><th>Who can access</th><th>Expires</th><th>Created</th><th class="act"></th></tr></thead>
    <tbody>
    {{range .Shares}}<tr>
      <td class="share-c-name"><span class="nm"><span class="share-ic k-{{.Kind}}">` + kindGlyphSVG + `</span><span class="nm-t">{{.Name}}</span></span></td>
      <td><span class="share-aud{{if .Gated}} gated{{end}}">{{if .Gated}}<img class="share-av" src="/avatar?pk={{.RecipientPK}}" width="20" height="20" alt="" loading="lazy">{{else}}<svg class="aud-i" viewBox="0 0 16 16" aria-hidden="true"><path d="M6.4 9.6 9.6 6.4"/><path d="M7.1 4.6 8.3 3.4a2.6 2.6 0 0 1 3.7 3.7l-1.2 1.2"/><path d="M8.9 11.4 7.7 12.6a2.6 2.6 0 0 1-3.7-3.7l1.2-1.2"/></svg>{{end}}<span class="share-aud-t">{{.Audience}}</span></span></td>
      <td class="share-c-exp{{if .Soon}} share-soon{{end}}">{{.Expires}}</td>
      <td class="share-c-created">{{.Created}}</td>
      <td class="act"><div class="share-r-acts">
        <button type="button" class="sbtn-copy" data-copy="#sl-{{.ID}}">Copy link</button>
        <form method="post" action="/app/share-revoke" h-post h-confirm="Revoke this link? Anyone you already sent it to will lose access."><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="back" value="/shares"><button class="sbtn-del" type="submit">Revoke</button></form>
        <input id="sl-{{.ID}}" class="sr-only" type="text" value="{{.Link}}" readonly tabindex="-1" aria-hidden="true">
      </div></td>
    </tr>{{end}}
    </tbody>
  </table>
  {{else}}
  <div class="share-empty-page">
    <span class="empty-mark" aria-hidden="true">{{icoBloom}}</span>
    <div class="big">No shared links yet</div>
    <p class="empty-sub">Open any file or folder's ⋯ menu and choose <b>Share</b> to create a link. Your links appear here to copy or revoke.</p>
  </div>
  {{end}}
  {{if .SharesPending}}<span h-get="/shares/poll" h-trigger="load delay:2s" h-target="this" h-swap="none" style="display:none" aria-hidden="true"></span>{{end}}
{{end}}`

// kindGlyphSVG is a clean per-file-type glyph (no text), keyed on the current
// context's .Kind. Reused wherever a share renders a file row.
const kindGlyphSVG = `{{if eq .Kind "folder"}}<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M1.8 4.4h4l1.3 1.5h7.1v6.7a1 1 0 0 1-1 1H2.8a1 1 0 0 1-1-1z"/></svg>{{else if eq .Kind "image"}}<svg viewBox="0 0 16 16" aria-hidden="true"><rect x="2" y="3" width="12" height="10" rx="1.5"/><circle cx="5.6" cy="6.4" r="1.1"/><path d="M2.6 11.4 6 8.6l2.4 2 2.2-1.7 2.8 2.6"/></svg>{{else if eq .Kind "video"}}<svg viewBox="0 0 16 16" aria-hidden="true"><rect x="2" y="3.5" width="12" height="9" rx="1.6"/><path d="M6.6 6.1v3.8l3.2-1.9z"/></svg>{{else if eq .Kind "audio"}}<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M6 10.2V3.8l6-1.3v6.4"/><circle cx="4.5" cy="10.6" r="1.5"/><circle cx="10.5" cy="8.9" r="1.5"/></svg>{{else}}<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M4 1.6h5l3 3v9.8H4z"/><path d="M9 1.6v3h3"/><path d="M6 8.4h4M6 10.6h4"/></svg>{{end}}`

// shareFolderViewHTML is the public landing for a folder share: a read-only list
// of the bundled files, each a download link (private files decrypt on the way).
var shareFolderViewHTML = htmlHead(styleCSS+shareExtraCSS) + `
<div class="share-page"><div class="share-card share-folder">
  <div class="share-mark">hanami<span class="seal">▪</span></div>
  <h1 class="share-name">{{.Name}}</h1>
  <div class="share-fine">{{.Count}} · shared via hanami</div>
  <div class="sf-list">
    {{range .Rows}}<a class="sf-row" href="{{.Raw}}" download="{{.Name}}"><span class="sf-ic k-{{.Kind}}">` + kindGlyphSVG + `</span><span class="sf-name">{{.Name}}</span><span class="sf-dl">Download</span></a>{{end}}
  </div>
  <div class="share-fine">{{.Expires}}</div>
</div></div>
</body></html>`

// shareExtraCSS styles the standalone public share pages (on top of styleCSS).
const shareExtraCSS = `
html,body{overflow-x:hidden}
.share-folder{max-width:560px}
.sf-list{display:flex;flex-direction:column;border:1px solid var(--line);border-radius:10px;overflow:hidden}
.sf-row{display:flex;align-items:center;gap:.7rem;padding:.62rem .8rem;border-top:1px solid var(--line);color:var(--text)}
.sf-row:first-child{border-top:none}
.sf-row:hover{background:var(--panel-2);text-decoration:none}
.sf-ic{width:20px;height:24px;flex:0 0 auto;display:flex;align-items:center;justify-content:center;color:var(--muted)}
.sf-ic svg{width:18px;height:18px;fill:none;stroke:currentColor;stroke-width:1.3;stroke-linecap:round;stroke-linejoin:round}
.sf-ic.k-image,.sf-ic.k-audio{color:var(--good)} .sf-ic.k-video{color:var(--accent)}
.sf-name{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:.92rem}
.sf-dl{flex:0 0 auto;font-size:.75rem;color:var(--accent);font-family:var(--mono)}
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
.share-actions{display:flex;flex-direction:column;gap:.6rem}
/* the share pages don't load finderCSS, so the Download CTA needs its own button chrome here */
.share-actions .btn-go{display:inline-flex;align-items:center;justify-content:center;width:100%;min-height:48px;
  font:inherit;font-weight:600;font-size:1rem;padding:.7rem 1.1rem;border:1px solid var(--accent);border-radius:10px;
  background:var(--accent);color:#fff;cursor:pointer;text-decoration:none}
.share-actions .btn-go:hover{filter:brightness(1.07);text-decoration:none}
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
    <p class="share-fine">Requires a NIP-07 browser extension (Alby, nos2x, …).</p>
  </div>
  <div class="no-ext">
    <p class="share-fine">To open a private share you need a Nostr signer. On desktop, use a NIP-07 extension (Alby, nos2x). On a phone, open this link in a browser that has one, or use a signer app such as Amber (NIP-55) on Android.</p>
  </div>
  {{if .Err}}<p class="share-err">That key isn't the one this file was shared with.</p>{{end}}
</div></div>
<script src="/helm.js" defer></script>
<script type="module" src="/hext.js"></script>
</body></html>`

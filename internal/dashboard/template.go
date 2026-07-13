package dashboard

// Shared sumi-e stylesheet: warm parchment, ink text, a single cinnabar seal,
// serif + mono, light/dark aware. Kept as one const the sign-in, settings, and
// upload-result pages inline. The library layers finderCSS on top of this.
const styleCSS = `
:root{
  --bg:#e3dac4;--panel:#d9cfb5;--panel-2:#cec2a4;--text:#191714;--muted:#8b8275;
  --line:#c9bd9f;--accent:#b23a26;--good:#6f7d5e;--warn:#b07a1e;
  --serif:"Iowan Old Style","Palatino Linotype",Palatino,Georgia,serif;
  --mono:ui-monospace,"SF Mono",Menlo,Consolas,monospace;
  --sans:system-ui,-apple-system,"Segoe UI",Roboto,Helvetica,sans-serif;
}
@media (prefers-color-scheme:dark){:root{
  --bg:#15140f;--panel:#1e1c16;--panel-2:#26241c;--text:#e9e3d6;--muted:#6e695f;
  --line:#322e25;--accent:#df6a4f;--good:#8a9a7b;--warn:#d0a03f;
}}
:root[data-theme="dark"]{
  --bg:#15140f;--panel:#1e1c16;--panel-2:#26241c;--text:#e9e3d6;--muted:#6e695f;
  --line:#322e25;--accent:#df6a4f;--good:#8a9a7b;--warn:#d0a03f;
}
/* Explicit light — beats the prefers-color-scheme:dark block so a user on a dark
   OS can still force the parchment theme. */
:root[data-theme="light"]{
  --bg:#e3dac4;--panel:#d9cfb5;--panel-2:#cec2a4;--text:#191714;--muted:#8b8275;
  --line:#c9bd9f;--accent:#b23a26;--good:#6f7d5e;--warn:#b07a1e;
}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--text);font-family:var(--sans);line-height:1.5;
  -webkit-font-smoothing:antialiased;text-rendering:optimizeLegibility}
a{color:var(--accent);text-decoration:none}a:hover{text-decoration:underline}
.wrap{max-width:1000px;margin:0 auto;padding:2.2rem 1.3rem 5rem}
.mono{font-family:var(--mono)}
.top{display:flex;justify-content:space-between;align-items:flex-start;gap:1rem;flex-wrap:wrap;margin-bottom:1.4rem}
h1{font-family:var(--serif);font-weight:600;font-size:2rem;letter-spacing:-.01em;margin:0}
h1 .seal{color:var(--accent);font-size:.42em;vertical-align:.45em;margin-left:.18em}
.sub{color:var(--muted);font-size:.82rem;margin:.3rem 0 0;font-family:var(--mono)}
.section-label{font-family:var(--mono);font-size:.76rem;color:var(--muted);text-transform:uppercase;
  letter-spacing:.06em;margin:0 0 .7rem;border-bottom:1px solid var(--line);padding-bottom:.4rem}
.section-label .mono{color:var(--accent)}
.empty{color:var(--muted);font-style:italic;padding:1.5rem 0}
.who{text-align:right;font-family:var(--mono);font-size:.78rem;color:var(--muted)}
.who a{color:var(--accent)}
footer{margin-top:2.5rem;color:var(--muted);font-family:var(--mono);font-size:.72rem;
  border-top:1px solid var(--line);padding-top:.8rem}

/* sign-in */
.login{min-height:100dvh;display:flex;align-items:center;justify-content:center;padding:1.5rem}
.login-card{width:100%;max-width:400px;display:flex;flex-direction:column;gap:1rem}
.login-mark{font-family:var(--serif);font-weight:600;font-size:2.1rem;letter-spacing:-.01em}
.login-mark .seal{color:var(--accent);font-size:.42em;vertical-align:.5em;margin-left:.12em}
.login-sub{color:var(--muted);font-family:var(--mono);font-size:.8rem;margin-top:.15rem}
.nip07btn{font:inherit;font-weight:600;font-size:.95rem;padding:.72rem 1rem;border:1px solid var(--accent);
  border-radius:9px;background:var(--accent);color:#fff;cursor:pointer;transition:opacity .12s}
.nip07btn:hover{opacity:.9}
.nip07btn:disabled{opacity:.6;cursor:default}
.or{display:flex;align-items:center;gap:.7rem;color:var(--muted);font-size:.72rem;font-family:var(--mono)}
.or::before,.or::after{content:"";flex:1;height:1px;background:var(--line)}
.bunker{display:flex;gap:.5rem}
.bunker input{flex:1;min-width:0;font:inherit;font-size:.88rem;padding:.55rem .7rem;border:1px solid var(--line);
  border-radius:8px;background:var(--panel);color:var(--text)}
.bunker input::placeholder{color:var(--muted)}
.bunker button{font:inherit;font-weight:600;padding:.55rem .95rem;border:1px solid var(--line);border-radius:8px;
  background:var(--panel);color:var(--text);cursor:pointer}
.bunker button:hover{background:var(--accent);color:#fff;border-color:var(--accent)}
.login-err{color:var(--accent);font-size:.85rem;min-height:1.1em}
.login-fine{color:var(--muted);font-size:.74rem;line-height:1.55}
/* hext.js reveals .needs-ext only when a NIP-07 extension is present */
.needs-ext{display:none;flex-direction:column;gap:1rem}
html[data-nip07] .needs-ext{display:flex}
/* signing busy state (hext sets data-nostr-busy on <html>) */
html[data-nostr-busy] .nip07btn{opacity:.6;pointer-events:none}
`

// signInHTML: minimal, torii-style — a NIP-07 "Sign in with Nostr" button and a
// bunker fallback. No read-only npub. No server stats.
// htmlHead is the shared document head (doctype → open <body>) for every page.
// Callers pass the CSS bundle their page needs; all pages share the same title,
// favicon, viewport, and theme-attribute wiring (every page-data struct carries a
// Theme field). Keeping this in one place means the three templates can't drift.
func htmlHead(css string) string {
	return `<!doctype html>
<html lang="en"{{if .Theme}} data-theme="{{.Theme}}"{{end}}><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Hanami</title>
<link rel="icon" type="image/svg+xml" href="/favicon.svg">
<style>` + css + `</style>
<script src="/enhance.js" defer></script>
</head><body>`
}

// helmFoot closes a page that only needs the helm runtime (library, settings).
// The sign-in page has its own foot because it also loads hext.js.
const helmFoot = `<script src="/helm.js" defer></script>
<script src="/signer.js" defer></script>
</body></html>`

var signInHTML = htmlHead(styleCSS) + `
<div class="login"><div class="login-card">
  <div>
    <div class="login-mark">hanami<span class="seal">▪</span></div>
    <div class="login-sub">self-hosted blossom</div>
  </div>

  <!-- NIP-07: a plain helm h-post. hext.js reveals it (window.nostr present),
       turns the H-Nostr-Sign response into a window.nostr.signEvent call, and
       posts the signed event to /nip07/verify. Zero project JavaScript. -->
  <div class="needs-ext">
    <form action="/nip07" method="post" h-post>
      <button class="nip07btn" type="submit">Sign in with Nostr</button>
    </form>
    <div class="or">or a bunker</div>
  </div>

  <!-- Bunker: the zero-JS baseline — a plain POST, works with scripts off. -->
  <form class="bunker" method="post" action="/connect">
    <input name="id" placeholder="bunker://…" autocomplete="off" spellcheck="false">
    <button type="submit">Connect</button>
  </form>

  <div class="login-err">{{if .Error}}{{.Error}}{{end}}</div>
  <div class="login-fine">Sign in with your NIP-07 extension (Alby, nos2x, …) or a NIP-46 bunker. Only members of this server can sign in.</div>
</div></div>
<script src="/helm.js" defer></script>
<script type="module" src="/hext.js"></script>
</body></html>`

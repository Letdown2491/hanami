package dashboard

// Shared sumi-e stylesheet: warm parchment, ink text, a single cinnabar seal,
// serif + mono, light/dark aware. Kept as one const the sign-in, settings, and
// upload-result pages inline. The library layers finderCSS on top of this.
const styleCSS = `
:root{
  --bg:#e3dac4;--panel:#d9cfb5;--panel-2:#cec2a4;--text:#191714;--muted:#6b6355;
  --line:#c9bd9f;--accent:#b23a26;--good:#6f7d5e;--warn:#b07a1e;
  /* The single cinnabar wash used for selections + primary buttons (theme-agnostic:
     var(--accent) resolves per theme at use). No solid accent fill anywhere. */
  --accent-soft:color-mix(in srgb,var(--accent) 13%,transparent);
  --accent-soft-hi:color-mix(in srgb,var(--accent) 20%,transparent);
  --accent-line:color-mix(in srgb,var(--accent) 55%,transparent);
  --serif:"Iowan Old Style","Palatino Linotype",Palatino,Georgia,serif;
  --mono:ui-monospace,"SF Mono",Menlo,Consolas,monospace;
  --sans:system-ui,-apple-system,"Segoe UI",Roboto,Helvetica,sans-serif;
}
@media (prefers-color-scheme:dark){:root{
  --bg:#15140f;--panel:#1e1c16;--panel-2:#26241c;--text:#e9e3d6;--muted:#9a9282;
  --line:#322e25;--accent:#df6a4f;--good:#8a9a7b;--warn:#d0a03f;
}}
:root[data-theme="dark"]{
  --bg:#15140f;--panel:#1e1c16;--panel-2:#26241c;--text:#e9e3d6;--muted:#9a9282;
  --line:#322e25;--accent:#df6a4f;--good:#8a9a7b;--warn:#d0a03f;
}
/* Explicit light, beats the prefers-color-scheme:dark block so a user on a dark
   OS can still force the parchment theme. */
:root[data-theme="light"]{
  --bg:#e3dac4;--panel:#d9cfb5;--panel-2:#cec2a4;--text:#191714;--muted:#6b6355;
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
.login-card{width:100%;max-width:380px;display:flex;flex-direction:column;gap:1.05rem;
  padding:2.1rem 1.9rem;background:var(--panel);border:1px solid var(--line);border-radius:16px;
  overflow:hidden;box-shadow:0 24px 60px -28px rgba(0,0,0,.45)}
.login-banner{height:120px;margin:-2.1rem -1.9rem 0;
  background:linear-gradient(to bottom,transparent 58%,var(--panel)),var(--line) url(/banner) center/cover no-repeat}
.login-head{margin-bottom:.15rem}
.login-mark{font-family:var(--serif);font-weight:600;font-size:2.1rem;letter-spacing:-.01em}
.login-mark .seal{color:var(--accent);font-size:.42em;vertical-align:.5em;margin-left:.12em}
.login-sub{color:var(--muted);font-family:var(--sans);font-size:.85rem;margin-top:.25rem;line-height:1.45}
.nip07btn{width:100%;font:inherit;font-weight:600;font-size:.95rem;padding:.72rem 1rem;border:1px solid var(--accent);
  border-radius:9px;background:var(--accent);color:#fff;cursor:pointer;transition:filter .12s,opacity .12s}
.nip07btn:hover{filter:brightness(1.07)}
.nip07btn:disabled{opacity:.6;cursor:default}
.or{display:flex;align-items:center;gap:.7rem;color:var(--muted);font-size:.72rem;font-family:var(--mono)}
.or::before,.or::after{content:"";flex:1;height:1px;background:var(--line)}
.bunker{display:flex;gap:.5rem}
.bunker input{flex:1;min-width:0;font:inherit;font-size:.88rem;padding:.55rem .7rem;border:1px solid var(--line);
  border-radius:8px;background:var(--bg);color:var(--text)}
.bunker input:focus{outline:2px solid var(--accent);outline-offset:1px;border-color:var(--accent)}
.bunker input::placeholder{color:var(--muted)}
.bunker button{font:inherit;font-weight:600;padding:.55rem .95rem;border:1px solid var(--line);border-radius:8px;
  background:var(--bg);color:var(--text);cursor:pointer;white-space:nowrap}
.bunker button:hover{background:var(--accent);color:#fff;border-color:var(--accent)}
.bunker button:disabled{opacity:.7;cursor:default;background:var(--panel);color:var(--muted);border-color:var(--line)}
.login-err{color:var(--accent);font-size:.85rem;line-height:1.45;padding:.55rem .7rem;border-radius:8px;
  background:color-mix(in srgb,var(--accent) 12%,transparent);border:1px solid color-mix(in srgb,var(--accent) 30%,transparent)}
.login-fine{color:var(--muted);font-size:.74rem;line-height:1.55}
.login-err:empty{display:none}
.login-help summary{color:var(--muted);cursor:pointer;font-family:var(--mono);font-size:.72rem}
.login-help summary:hover{color:var(--accent)}
.login-help p{color:var(--muted);font-size:.74rem;line-height:1.55;margin:.5rem 0 0}
.login-help a{color:var(--accent)}
/* hext.js reveals .needs-ext only when a NIP-07 extension is present */
.needs-ext{display:none;flex-direction:column;gap:1rem}
html[data-nip07] .needs-ext{display:flex}
/* connecting captions: NIP-07 shows while hext signs (data-nostr-busy on <html>);
   the bunker one is revealed by enhance.js on submit. No-JS: it never shows and
   the plain POST still works. */
.signin-status{display:none;align-items:center;color:var(--muted);font-size:.8rem;font-family:var(--mono);line-height:1.4}
html[data-nostr-busy] .nip07-status{display:flex}
.bunker-status:not([hidden]){display:flex}
html[data-nostr-busy] .nip07btn{opacity:.6;pointer-events:none}
.spin{flex:0 0 auto;display:inline-block;width:13px;height:13px;margin-right:.5rem;border-radius:50%;
  border:2px solid color-mix(in srgb,var(--accent) 28%,transparent);border-top-color:var(--accent);
  animation:spin .7s linear infinite}
@keyframes spin{to{transform:rotate(360deg)}}
@media (prefers-reduced-motion:reduce){.spin{animation:none}}
/* .no-ext is the inverse of .needs-ext: shown only when NO NIP-07 extension is present
   (a phone browser), so a signer-less visitor gets a real message instead of a hidden control. */
.no-ext{display:block}
html[data-nip07] .no-ext{display:none}
/* 0.9.5 mobile: 16px form controls stop iOS Safari from auto-zooming on focus (and never
   zooming back); applies to every page since styleCSS is the shared base. */
@media(max-width:640px){
  input,select,textarea{font-size:16px}
  .bunker input,.bunker button{min-height:44px}
}
`

// signInHTML: minimal, torii-style, a NIP-07 "Sign in with Nostr" button and a
// bunker fallback. No read-only npub. No server stats.

// pageCSS is the ONE bundle every finder page (library, settings, help) inlines.
//
// They must share it, because helm's boosted navigation swaps only <body>: the
// <style> block in <head> stays whatever the first page load put there. When these
// pages carried different bundles, navigating between them by swap rendered the
// new markup against the old page's CSS, which is why the Settings and Help links
// used to opt out of boosting with h-boost="false" and did a full page load
// instead. A full load also tears down the JS realm, which stopped audio playback
// (see player.js), so one bundle is what lets those links boost.
//
// The cost is ~8.6 KB of extra inline CSS on the library page, against the ~62 KB
// it already inlines, and a browsing session transfers less overall now that
// moving between these pages is a swap rather than a reload. Safe to merge because
// settingsCSS and helpCSS are entirely class- and id-scoped: neither has a single
// element-only selector that could reach into library markup.
const pageCSS = styleCSS + finderCSS + settingsCSS + helpCSS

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
// The player bar ships in the shared foot so it exists on every helm page: playback
// survives navigation, so wherever you land has to be able to draw it. It starts
// [hidden] and player.js reveals it once a track is loaded.
const helmFoot = `<div id="player" class="player" data-user="{{.AcctNpub}}" hidden>
  <button class="pl-prev" type="button" aria-label="Previous track" hidden>&#8249;</button>
  <button class="pl-toggle" type="button" aria-label="Play"></button>
  <button class="pl-next" type="button" aria-label="Next track" hidden>&#8250;</button>
  <div class="pl-meta"><span class="pl-name"></span><span class="pl-time"></span></div>
  <input class="pl-seek" type="range" min="0" max="0" value="0" step="0.1" aria-label="Seek">
  <button class="pl-close" type="button" aria-label="Close player">&times;</button>
</div>
<script src="/helm.js" defer></script>
<script src="/signer.js" defer></script>
<script src="/player.js" defer></script>
</body></html>`

var signInHTML = htmlHead(styleCSS) + `
<div class="login"><div class="login-card">
  <div class="login-banner" aria-hidden="true"></div>
  <div class="login-head">
    <div class="login-mark">hanami<span class="seal">▪</span></div>
    <div class="login-sub">your private media library, on servers you control</div>
  </div>

  <!-- NIP-07: a plain helm h-post. hext.js reveals it (window.nostr present),
       turns the H-Nostr-Sign response into a window.nostr.signEvent call, and
       posts the signed event to /nip07/verify. Zero project JavaScript. -->
  <div class="needs-ext">
    <form action="/nip07" method="post" h-post>
      <button class="nip07btn" type="submit">Sign in with Nostr</button>
    </form>
    <div class="signin-status nip07-status" aria-live="polite"><span class="spin"></span>Waiting for your extension…</div>
    <div class="or">or connect a bunker</div>
  </div>

  <!-- Bunker: the zero-JS baseline, a plain POST, works with scripts off.
       enhance.js reveals a connecting caption on submit; without JS it just
       navigates. On a phone (no extension) this IS the sign-in path, so label it. -->
  <div class="no-ext login-sub">Connect your Nostr signer (bunker) to sign in</div>
  <form class="bunker" method="post" action="/connect">
    <input name="id" placeholder="bunker://…" autocomplete="off" spellcheck="false">
    <button type="submit">Connect</button>
  </form>
  <div class="signin-status bunker-status" aria-live="polite" hidden><span class="spin"></span>Connecting, approve the request in your signer app…</div>

  <div class="login-err" role="alert" h-error>{{.Error}}</div>
  <div class="login-fine">Only members of this server can sign in.</div>
  <details class="login-help"><summary>New to Nostr? How to sign in</summary>
    <p>hanami never sees your key, a Nostr signer holds it and signs for you. No signer yet? Set one up with <a href="https://github.com/letdown2491/signet" target="_blank" rel="noopener noreferrer">Signet</a>, or use Amber, Alby, or nos2x. Create or import your key there, then sign in here with the same signer.</p>
  </details>
</div></div>
<script src="/helm.js" defer></script>
<script type="module" src="/hext.js"></script>
</body></html>`

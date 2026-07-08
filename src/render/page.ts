// Server-rendered pages. Sumi-e identity shared with Satori: warm parchment, ink
// text, a single cinnabar-seal accent, serif + mono. A thumbnail grid with folder
// breadcrumb navigation, pagination, and a lightbox.
import { html, Html } from "../html.ts";
import type { UploadResult } from "../blossom/upload.ts";
import type { Profile } from "../nostr/profile.ts";

export type Crumb = { label: string; href: string };
export type FolderCard = {
  name: string;
  href: string;
  path: string;
  count: number;
  isPrivate: boolean;
};
export type FileItem = {
  sha: string;
  name: string;
  type: string;
  size?: number;
  url?: string;
  locked?: boolean;
};
export type PageNav = { prevHref?: string; nextHref?: string; label: string };

const STYLE = `
  :root{
    --bg:#e3dac4; --panel:#d9cfb5; --panel-2:#cec2a4; --text:#191714; --muted:#8b8275;
    --line:#c9bd9f; --accent:#b23a26; --accent-soft:#e9d3c4; --good:#6f7d5e; --err:#9e2b1c;
    --serif:"Iowan Old Style","Palatino Linotype",Palatino,Georgia,"Times New Roman",serif;
    --mono:ui-monospace,"SF Mono",Menlo,Consolas,monospace;
    --sans:system-ui,-apple-system,"Segoe UI",Roboto,Helvetica,sans-serif;
  }
  @media (prefers-color-scheme:dark){:root{
    --bg:#15140f; --panel:#1e1c16; --panel-2:#26241c; --text:#e9e3d6; --muted:#6e695f;
    --line:#322e25; --accent:#df6a4f; --accent-soft:#2e2119; --good:#8a9a7b; --err:#d9543a;
  }}
  :root[data-theme="dark"]{
    --bg:#15140f; --panel:#1e1c16; --panel-2:#26241c; --text:#e9e3d6; --muted:#6e695f;
    --line:#322e25; --accent:#df6a4f; --accent-soft:#2e2119; --good:#8a9a7b; --err:#d9543a;
  }
  :root[data-theme="light"]{
    --bg:#e3dac4; --panel:#d9cfb5; --panel-2:#cec2a4; --text:#191714; --muted:#8b8275;
    --line:#c9bd9f; --accent:#b23a26; --accent-soft:#e9d3c4; --good:#6f7d5e; --err:#9e2b1c;
  }
  *{box-sizing:border-box}
  body{margin:0;background:var(--bg);color:var(--text);font-family:var(--sans);line-height:1.5;
    -webkit-font-smoothing:antialiased;text-rendering:optimizeLegibility}
  a{color:var(--accent);text-decoration:none}
  a:hover{text-decoration:underline}
  .wrap{max-width:1120px;margin:0 auto;padding:2rem 1.3rem 5rem}
  .mono{font-family:var(--mono)}

  .top{display:flex;justify-content:space-between;align-items:flex-start;gap:1rem;flex-wrap:wrap;
    padding-bottom:.3rem;margin-bottom:1.1rem}
  h1{font-family:var(--serif);font-weight:600;font-size:2rem;letter-spacing:-.01em;margin:0}
  h1 .seal{color:var(--accent);font-size:.42em;vertical-align:.45em;margin-left:.18em}
  .sub{color:var(--muted);font-size:.82rem;margin:.25rem 0 0;font-family:var(--mono)}
  .usermenu{position:relative}
  .avatar-btn{list-style:none;cursor:pointer;display:inline-flex;border-radius:50%}
  .avatar-btn::-webkit-details-marker{display:none}
  .avatar-btn:focus-visible{outline:2px solid var(--accent);outline-offset:2px}
  .avatar{width:40px;height:40px;border-radius:50%;object-fit:cover;border:1px solid var(--line);display:block}
  .avatar-fallback{display:flex;align-items:center;justify-content:center;background:var(--panel);
    font-family:var(--serif);font-weight:600;color:var(--muted)}
  .dropdown{position:absolute;right:0;top:calc(100% + .45rem);min-width:172px;background:var(--panel);
    border:1px solid var(--line);border-radius:10px;padding:.75rem .9rem;text-align:right;z-index:30;
    box-shadow:0 8px 24px rgba(0,0,0,.28)}
  .dd-name{font-family:var(--serif);font-weight:600}
  .dd-meta{font-family:var(--mono);font-size:.72rem;color:var(--muted);margin-bottom:.55rem}
  .dd-signout{display:block;font-family:var(--mono);font-size:.78rem;color:var(--accent)}

  .search{display:flex;gap:.5rem;margin:0 0 1.1rem}
  .search input{flex:1;font:inherit;font-size:.9rem;padding:.55rem .8rem;border:1px solid var(--line);
    border-radius:8px;background:var(--panel);color:var(--text)}
  .search input::placeholder{color:var(--muted)}
  .search button{font:inherit;font-weight:600;font-size:.85rem;padding:.55rem 1rem;border:1px solid var(--line);
    border-radius:8px;background:var(--panel);color:var(--text);cursor:pointer}

  .bar{display:flex;justify-content:space-between;align-items:center;gap:1rem;margin:.2rem 0 1rem}
  .crumbs{display:flex;flex-wrap:wrap;align-items:center;gap:.35rem;font-family:var(--serif);
    font-size:1.05rem;margin:0}
  .upload-btn{font-family:var(--mono);font-size:.8rem;color:var(--accent);cursor:pointer;white-space:nowrap;
    padding:.4rem .85rem;border:1px solid var(--line);border-radius:8px;background:var(--panel)}
  .upload-btn:hover{background:var(--accent);color:#fff}
  .upfile-input{display:none}
  .crumbs .sep{color:var(--muted)}
  .crumbs .here{color:var(--text);font-weight:600}
  .crumbs a{color:var(--muted)}
  .crumbs a:hover{color:var(--accent)}

  .up-result:not(:empty){margin:0 0 1rem}
  .up-bar{height:5px;background:var(--panel-2);border-radius:3px;overflow:hidden;margin-bottom:.35rem}
  .up-bar-fill{height:100%;background:var(--accent);transition:width .15s}
  .up-status{color:var(--muted);font-size:.82rem;margin:0}
  .up-error{color:var(--err);font-size:.82rem;margin:0}
  .up-readonly{color:var(--muted);font-size:.85rem;margin:0 0 1.1rem;font-style:italic}
  .up-summary{font-size:.82rem;margin:0 0 .3rem}
  .up-list{margin:0;padding-left:1.1rem;font-size:.8rem;font-family:var(--mono)}
  .up-list li.ok{color:var(--good)}
  .up-list li.bad{color:var(--err)}

  .grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(150px,1fr));gap:.9rem;margin:.3rem 0 1.5rem}
  .card{position:relative}
  .card-link{display:block;color:var(--text)}
  .card-link:hover{text-decoration:none}
  .card-link:hover .card-name{color:var(--accent)}
  .thumb,.glyph{width:100%;aspect-ratio:1;border-radius:9px;border:1px solid var(--line);
    background:var(--panel);display:block;object-fit:cover}
  .glyph{display:flex;align-items:center;justify-content:center;font-family:var(--serif);
    font-weight:600;font-size:1.15rem;color:var(--muted);letter-spacing:.02em}
  .folder-thumb{display:flex;align-items:center;justify-content:center;font-size:2rem;color:var(--accent);
    background:var(--panel-2)}
  .card-name{font-family:var(--serif);font-size:.9rem;margin:.4rem 0 0;line-height:1.25;
    overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
  .card-meta{font-family:var(--mono);font-size:.68rem;color:var(--muted);margin:.1rem 0 0}
  .card .del{position:absolute;top:7px;right:7px;width:22px;height:22px;border:none;border-radius:6px;
    background:rgba(0,0,0,.5);color:#fff;cursor:pointer;font-size:.8rem;line-height:1;opacity:0;
    display:flex;align-items:center;justify-content:center}
  .card:hover .del{opacity:1}
  .card .del:hover{background:var(--err)}

  .card.locked .glyph{color:var(--accent);opacity:.9;background:var(--panel-2)}
  .lock-glyph{font-size:1.5rem}
  .locked-note{color:var(--muted);font-size:.8rem;font-style:italic;margin:-.3rem 0 1rem}
  .unlock{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap;background:var(--panel);
    border:1px solid var(--line);border-radius:9px;padding:.55rem .7rem;margin:0 0 1rem}
  .unlock-icon{font-size:.95rem}
  .unlock input{flex:1;min-width:140px;font:inherit;font-size:.85rem;padding:.4rem .6rem;
    border:1px solid var(--line);border-radius:7px;background:var(--bg);color:var(--text)}
  .unlock button{font:inherit;font-weight:600;font-size:.82rem;padding:.42rem .9rem;border:none;
    border-radius:7px;background:var(--accent);color:#fff;cursor:pointer}
  .unlock-err{color:var(--err);font-size:.8rem;font-family:var(--mono)}
  .section-label{font-family:var(--mono);font-size:.7rem;letter-spacing:.14em;text-transform:uppercase;
    color:var(--accent);margin:1.4rem 0 .6rem;display:flex;align-items:center;gap:.6rem}
  .empty{color:var(--muted);font-style:italic;padding:2rem 0;text-align:center}

  .pager{display:flex;justify-content:center;align-items:center;gap:1rem;margin:1rem 0 0;
    font-family:var(--mono);font-size:.82rem;color:var(--muted)}
  .pager a{padding:.35rem .8rem;border:1px solid var(--line);border-radius:7px;background:var(--panel);color:var(--text)}

  footer{margin-top:2.5rem;padding-top:1.1rem;border-top:1px solid var(--line);
    font-family:var(--mono);font-size:.72rem;color:var(--muted);line-height:1.7}
  footer a{color:var(--muted)}

  #lightbox:empty{display:none}
  #lightbox{position:fixed;inset:0;background:rgba(10,8,4,.86);display:flex;align-items:center;
    justify-content:center;z-index:100;padding:clamp(1rem,4vw,3rem)}
  .lb-inner{background:var(--bg);border:1px solid var(--line);border-radius:12px;padding:1rem;
    max-width:min(900px,95vw);max-height:90vh;display:flex;flex-direction:column;gap:.7rem;position:relative}
  .lb-media{max-width:100%;max-height:78vh;border-radius:8px;display:block;margin:0 auto}
  audio.lb-media{width:min(560px,80vw)}
  .lb-head{display:flex;justify-content:space-between;align-items:center;gap:1rem}
  .lb-name{font-family:var(--serif);font-size:1rem;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
  .lb-close{width:30px;height:30px;border-radius:7px;border:1px solid var(--line);background:var(--panel);
    color:var(--text);display:flex;align-items:center;justify-content:center;flex-shrink:0}
  .lb-close:hover{background:var(--accent);color:#fff;text-decoration:none}
  .lb-none{color:var(--muted);font-style:italic;padding:2rem}

  /* sign in */
  .signin-wrap{min-height:70vh;display:flex;flex-direction:column;align-items:center;justify-content:center;gap:1.4rem;text-align:center}
  .signin-wrap h1{font-size:2.6rem}
  .card-form{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:1.5rem;
    display:flex;flex-direction:column;gap:.9rem;width:min(440px,92vw)}
  .card-form label{font-family:var(--mono);font-size:.7rem;letter-spacing:.13em;text-transform:uppercase;color:var(--muted);text-align:left}
  .card-form input{font-family:var(--mono);font-size:.9rem;padding:.7rem .8rem;border:1px solid var(--line);border-radius:8px;background:var(--bg);color:var(--text)}
  .card-form button{font:inherit;font-weight:600;padding:.65rem;border:none;border-radius:8px;background:var(--accent);color:#fff;cursor:pointer}
  .hint{font-size:.8rem;color:var(--muted);margin:0;text-align:left}
  .hint code{font-family:var(--mono)}
  .err-msg{color:var(--err);font-size:.85rem;margin:0}
  @media (max-width:520px){.grid{grid-template-columns:repeat(auto-fill,minmax(120px,1fr))}}
`;

function head(title: string): string {
  return `<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>${title}</title><style>${STYLE}</style></head>`;
}

const scripts = `<div id="lightbox"></div>
<script src="/helm.js" defer></script>
<script src="/upload.js" defer></script>
<script src="/lightbox.js" defer></script>`;

export function signInPage(error?: string): string {
  const body = html`
    <div class="signin-wrap">
      <div>
        <h1>bloom<span class="seal">▪</span></h1>
        <p class="sub">your files, across your servers</p>
      </div>
      <form method="post" action="/signin" class="card-form">
        <label for="id">Sign in</label>
        <input id="id" name="id" placeholder="bunker://…   or   npub1…" autocomplete="off" autofocus />
        <button type="submit">Connect</button>
        ${error ? html`<p class="err-msg">${error}</p>` : ""}
        <p class="hint">Paste a <code>bunker://</code> URI (server-side signer) or an <code>npub</code> for read-only.</p>
      </form>
    </div>`;
  return `${head("bloom · sign in")}<body><div class="wrap">${body.value}</div></body></html>`;
}

export function libraryPage(opts: {
  npub: string;
  profile: Profile;
  query: string;
  canUpload: boolean;
  crumbs: Crumb[];
  folders: FolderCard[];
  files: FileItem[];
  allFilesHref?: string;
  allFilesCount?: number;
  totalBlobs: number;
  serverCount: number;
  relays: string[];
  nav?: PageNav;
  privateLocked?: boolean;
  unlockError?: boolean;
}): string {
  const body = html`
    <header class="top">
      <div>
        <h1>bloom<span class="seal">▪</span></h1>
        <p class="sub">${opts.totalBlobs} blobs · ${opts.serverCount} server${opts.serverCount === 1 ? "" : "s"}</p>
      </div>
      <details class="usermenu" h-dismiss>
        <summary class="avatar-btn" title="Account">
          ${opts.profile.picture
            ? html`<img class="avatar" src="/blob?u=${encodeURIComponent(opts.profile.picture)}" alt="Account" />`
            : html`<span class="avatar avatar-fallback">${(opts.profile.name ?? "?").trim().charAt(0).toUpperCase() || "?"}</span>`}
        </summary>
        <div class="dropdown">
          <div class="dd-name">${opts.profile.name ?? shortNpub(opts.npub)}</div>
          <div class="dd-meta">${opts.profile.nip05 ?? shortNpub(opts.npub)}</div>
          <a class="dd-signout" href="/logout">sign out</a>
        </div>
      </details>
    </header>

    <form class="search" method="get" action="/library">
      <input type="hidden" name="view" value="all" />
      <input name="q" value="${opts.query}" placeholder="Search — is:image · type:pdf · text · -is:video" autocomplete="off" />
      <button type="submit">Search</button>
    </form>

    <div class="bar">
      <nav class="crumbs">${renderCrumbs(opts.crumbs)}</nav>
      ${opts.canUpload
        ? html`<label class="upload-btn" for="upfile" title="Upload to all servers">Upload</label>`
        : ""}
    </div>
    ${opts.canUpload
      ? html`<input id="upfile" type="file" class="upfile-input" /><div id="upload-result" class="up-result"></div>`
      : ""}
    ${opts.privateLocked
      ? html`<form class="unlock" method="post" action="/unlock">
          <span class="unlock-icon">🔒</span>
          <input type="password" name="passphrase" placeholder="Private-list passphrase" autocomplete="off" autofocus />
          <button type="submit">Unlock private files</button>
          ${opts.unlockError ? html`<span class="unlock-err">Incorrect passphrase</span>` : ""}
        </form>`
      : ""}

    ${opts.folders.length > 0 || opts.allFilesHref
      ? html`<div class="section-label">${opts.folders.length > 0
            ? html`Folders <span class="mono">${opts.folders.length}</span>`
            : "Library"}</div>
          <div class="grid">${opts.folders.map(f => renderFolderCard(f, opts.canUpload))}${opts.allFilesHref
            ? html`<a class="card-link" href="${opts.allFilesHref}"><div class="glyph folder-thumb">▤</div><p class="card-name">All files</p><p class="card-meta">${opts.allFilesCount ?? opts.totalBlobs} blobs</p></a>`
            : ""}</div>`
      : ""}

    ${opts.files.length > 0
      ? html`<div class="section-label">Files <span class="mono">${opts.files.length}${opts.nav ? ` · ${opts.nav.label}` : ""}</span></div>
          <div class="grid">${opts.files.map(f => renderFileCard(f, opts.canUpload))}</div>
          ${renderPager(opts.nav)}`
      : opts.folders.length === 0 && !opts.allFilesHref
        ? html`<p class="empty">${opts.query ? "Nothing matches that search." : "Nothing here yet."}</p>`
        : ""}

    <footer>
      via ${opts.relays.length} relay${opts.relays.length === 1 ? "" : "s"} · ${opts.relays.map(hostOf).join(" · ")}
    </footer>`;
  return `${head("bloom · library")}<body><div class="wrap">${body.value}</div>${scripts}</body></html>`;
}

function renderCrumbs(crumbs: Crumb[]): Html {
  return html`${crumbs.map((c, i) =>
    html`${i > 0 ? html`<span class="sep">/</span>` : ""}${i === crumbs.length - 1
      ? html`<span class="here">${c.label}</span>`
      : html`<a href="${c.href}">${c.label}</a>`}`,
  )}`;
}

function renderFolderCard(folder: FolderCard, canWrite: boolean): Html {
  return html`<div class="card">
    <a class="card-link" href="${folder.href}">
      <div class="glyph folder-thumb">🗀</div>
      <p class="card-name">${folder.name}</p>
      <p class="card-meta">${folder.count} file${folder.count === 1 ? "" : "s"}${folder.isPrivate ? "" : " · public"}</p>
    </a>
    ${canWrite
      ? html`<button class="del" title="Delete folder" h-delete="/folder-delete?path=${encodeURIComponent(folder.path)}" h-confirm="Delete “${folder.name}” and any subfolders? Your files aren’t deleted.">✕</button>`
      : ""}
  </div>`;
}

function renderFileCard(file: FileItem, canWrite: boolean): Html {
  if (file.locked) {
    const previewUrl = `/preview?sha=${file.sha}&type=${encodeURIComponent(file.type)}&name=${encodeURIComponent(file.name)}`;
    return html`<div class="card locked">
      <a class="card-link" href="${previewUrl}" h-get h-target="#lightbox" h-swap="inner" h-push-url="false">
        <div class="glyph lock-glyph">🔒</div>
        <p class="card-name" title="${file.name}">${file.name}</p>
        <p class="card-meta">${file.size != null ? fmtBytes(file.size) : "encrypted"} · private</p>
      </a>
      ${canWrite
        ? html`<button class="del" title="Remove reference" h-delete="/reference-delete?sha=${file.sha}" h-confirm="Remove “${file.name}” from your private list?">✕</button>`
        : ""}
    </div>`;
  }
  const isImage = file.type.startsWith("image/");
  const proxied = file.url ? `/blob?u=${encodeURIComponent(file.url)}` : "";
  const previewUrl = file.url
    ? `/preview?u=${encodeURIComponent(file.url)}&type=${encodeURIComponent(file.type)}&name=${encodeURIComponent(file.name)}`
    : "#";
  const media = isImage && proxied
    ? html`<img class="thumb" loading="lazy" src="${proxied}" alt="${file.name}" />`
    : html`<div class="glyph">${glyphFor(file)}</div>`;
  return html`<div class="card">
    <a class="card-link" href="${previewUrl}" h-get h-target="#lightbox" h-swap="inner" h-push-url="false">
      ${media}
      <p class="card-name" title="${file.name}">${file.name}</p>
      <p class="card-meta">${file.size != null ? fmtBytes(file.size) : file.type}</p>
    </a>
    ${canWrite
      ? html`<button class="del" title="Delete from all servers" h-delete="/delete?sha=${file.sha}" h-confirm="Delete “${file.name}” from all your servers?">✕</button>`
      : ""}
  </div>`;
}

function renderPager(nav?: PageNav): Html {
  if (!nav || (!nav.prevHref && !nav.nextHref)) return html``;
  return html`<div class="pager">
    ${nav.prevHref ? html`<a href="${nav.prevHref}">‹ prev</a>` : html`<span></span>`}
    <span>${nav.label}</span>
    ${nav.nextHref ? html`<a href="${nav.nextHref}">next ›</a>` : html`<span></span>`}
  </div>`;
}

export function uploadResultFragment(opts: {
  name?: string;
  sha256?: string;
  results?: UploadResult[];
  error?: string;
}): string {
  if (opts.error) return html`<p class="up-error">${opts.error}</p>`.value;
  const results = opts.results ?? [];
  const ok = results.filter(r => r.ok).length;
  return html`<div>
    <p class="up-summary"><strong>${opts.name ?? "file"}</strong> → ${ok}/${results.length} servers</p>
    <ul class="up-list">${results.map(
      r => html`<li class="${r.ok ? "ok" : "bad"}">${hostOf(r.server)} — ${r.ok ? "stored" : r.error}</li>`,
    )}</ul>
  </div>`.value;
}

export function previewFragment(opts: { src: string; type: string; name: string }): string {
  const proxied = opts.src;
  const t = opts.type;
  let media: Html;
  if (t.startsWith("image/")) media = html`<img class="lb-media" src="${proxied}" alt="${opts.name}" />`;
  else if (t.startsWith("audio/")) media = html`<audio class="lb-media" controls src="${proxied}"></audio>`;
  else if (t.startsWith("video/")) media = html`<video class="lb-media" controls src="${proxied}"></video>`;
  else media = html`<p class="lb-none">No inline preview for <span class="mono">${t || "this type"}</span>.</p>`;
  return html`<div class="lb-inner">
    <div class="lb-head">
      <span class="lb-name">${opts.name}</span>
      <a class="lb-close" href="/blank" h-get h-target="#lightbox" h-swap="inner" h-push-url="false" title="Close">✕</a>
    </div>
    ${media}
    <div class="lb-head"><a class="mono" href="${proxied}" download="${opts.name}">download ↓</a><span></span></div>
  </div>`.value;
}

function glyphFor(file: FileItem): string {
  const t = file.type;
  if (t.startsWith("audio/")) return "♪";
  if (t.startsWith("video/")) return "▶";
  if (t === "application/pdf") return "PDF";
  if (t.startsWith("text/")) return "TXT";
  if (t.includes("javascript") || t.includes("json")) return "{ }";
  if (t.includes("zip") || t.includes("tar") || t.includes("compress")) return "ZIP";
  const dot = file.name.lastIndexOf(".");
  const ext = dot >= 0 ? file.name.slice(dot + 1).toUpperCase().slice(0, 4) : "";
  return ext || "FILE";
}

function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

function shortNpub(npub: string): string {
  return npub.length > 20 ? `${npub.slice(0, 12)}…${npub.slice(-6)}` : npub;
}

function fmtBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let value = bytes / 1024;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return `${value.toFixed(value < 10 ? 1 : 0)} ${units[unit]}`;
}

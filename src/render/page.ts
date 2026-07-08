// Server-rendered pages. Plain HTML for the pilot; helm.js fragment enhancement
// arrives in Phase 2. Ink-on-paper with a plum accent, echoing the design doc.
import { html, Html } from "../html.ts";
import type { ServerListing, BlobDescriptor } from "../blossom/list.ts";
import type { UploadResult } from "../blossom/upload.ts";
import type { Folder } from "../nostr/folders.ts";
import type { Profile } from "../nostr/profile.ts";

const STYLE = `
  :root {
    --paper:#f7f6f9; --surface:#fff; --ink:#1c1a24; --soft:#4a4654; --faint:#736e80;
    --line:#e4e1ea; --accent:#7a4d76; --good:#3f7a55; --risk:#a24438;
    --mono:"SF Mono","JetBrains Mono",ui-monospace,Menlo,monospace;
    --body:system-ui,-apple-system,"Segoe UI",Roboto,sans-serif;
  }
  @media (prefers-color-scheme:dark){:root{
    --paper:#141319; --surface:#1c1a23; --ink:#e9e6ef; --soft:#b7b2c4; --faint:#8b8599;
    --line:#2d2a37; --accent:#cb9fc6; --good:#74b78d; --risk:#dc8f85;
  }}
  *{box-sizing:border-box}
  body{margin:0;background:var(--paper);color:var(--ink);font-family:var(--body);line-height:1.55;
    -webkit-font-smoothing:antialiased}
  .wrap{max-width:920px;margin:0 auto;padding:2.5rem 1.2rem 5rem}
  .top{border-bottom:2px solid var(--ink);padding-bottom:1rem;margin-bottom:1.6rem;
    display:flex;justify-content:space-between;align-items:flex-end;gap:1rem;flex-wrap:wrap}
  h1{font-size:1.9rem;margin:0;letter-spacing:-.02em}
  h1 span{color:var(--accent)}
  .sub{color:var(--faint);margin:.3rem 0 0;font-size:.9rem}
  .idbar{font-family:var(--mono);font-size:.75rem;color:var(--faint);text-align:right}
  .idbar a{color:var(--accent)}
  .card{background:var(--surface);border:1px solid var(--line);border-radius:12px;
    padding:1.4rem;margin:0 auto;max-width:460px;display:flex;flex-direction:column;gap:.8rem}
  .card label{font-family:var(--mono);font-size:.7rem;letter-spacing:.12em;text-transform:uppercase;
    color:var(--faint)}
  .card input{font-family:var(--mono);font-size:.9rem;padding:.7rem .8rem;border:1px solid var(--line);
    border-radius:8px;background:var(--paper);color:var(--ink)}
  .card button{font:inherit;font-weight:600;padding:.65rem;border:none;border-radius:8px;
    background:var(--accent);color:#fff;cursor:pointer}
  .hint{font-size:.8rem;color:var(--faint);margin:0}
  .hint code{font-family:var(--mono);font-size:.85em}
  .err{color:var(--risk);font-size:.85rem;margin:0}
  .server{background:var(--surface);border:1px solid var(--line);border-radius:12px;
    margin-bottom:1rem;overflow:hidden}
  .server-head{display:flex;justify-content:space-between;align-items:baseline;gap:1rem;
    padding:.9rem 1.1rem;border-bottom:1px solid var(--line);flex-wrap:wrap}
  .server-host{font-weight:600}
  .count{font-family:var(--mono);font-size:.78rem;color:var(--faint)}
  .count.bad{color:var(--risk)}
  table{width:100%;border-collapse:collapse;font-size:.82rem}
  td{padding:.5rem 1.1rem;border-bottom:1px solid var(--line);vertical-align:top}
  tr:last-child td{border-bottom:none}
  .hash{font-family:var(--mono);color:var(--soft)}
  .hash a{color:var(--accent);text-decoration:none}
  .meta{font-family:var(--mono);color:var(--faint);white-space:nowrap;text-align:right;
    font-variant-numeric:tabular-nums}
  .empty{padding:1.1rem;color:var(--faint);font-size:.85rem}
  .relays{font-family:var(--mono);font-size:.72rem;color:var(--faint);margin:.4rem 0 1.4rem}
  .blob-link{color:var(--accent);text-decoration:none;cursor:pointer}
  .blob-link:hover{text-decoration:underline}
  .preview{background:var(--surface);border:1px solid var(--line);border-radius:12px;
    padding:1rem;margin-bottom:1.4rem;min-height:56px}
  .preview[data-h-busy]{opacity:.55}
  .pv-hint{color:var(--faint);font-size:.85rem;margin:0}
  .pv-inner{display:flex;flex-direction:column;gap:.7rem}
  .pv-head{display:flex;justify-content:space-between;align-items:center;gap:1rem}
  .pv-sha{font-family:var(--mono);font-size:.78rem;color:var(--soft)}
  .pv-dl{font-family:var(--mono);font-size:.75rem;color:var(--accent);text-decoration:none}
  .pv-media{max-width:100%;max-height:70vh;border-radius:8px;display:block}
  audio.pv-media{width:100%}
  .pv-none{color:var(--faint);font-size:.85rem;margin:0}
  .folders{margin-bottom:1.6rem}
  .folders-head{font-family:var(--mono);font-size:.72rem;letter-spacing:.13em;text-transform:uppercase;
    color:var(--accent);margin:0 0 .6rem;display:flex;gap:.6rem;align-items:center}
  .folder{background:var(--surface);border:1px solid var(--line);border-radius:10px;margin-bottom:.5rem;overflow:hidden}
  .folder-sum{cursor:pointer;padding:.65rem 1rem;display:flex;align-items:center;gap:.5rem;list-style:none}
  .folder-sum::-webkit-details-marker{display:none}
  .folder-sum::before{content:"▸";color:var(--faint);font-size:.75rem}
  .folder[open]>.folder-sum::before{content:"▾"}
  .folder-name{font-weight:600}
  .folder-sum .count{margin-left:auto}
  .folder-missing{color:var(--faint);font-size:.78rem;padding:.2rem 1rem .7rem;margin:0}
  .upload{background:var(--surface);border:1px solid var(--line);border-radius:12px;padding:1rem;margin-bottom:1.4rem}
  .up-form{display:flex;gap:.7rem;align-items:center;flex-wrap:wrap}
  .up-form input[type=file]{font:inherit;font-size:.85rem;color:var(--soft);min-width:0;flex:1}
  .up-form button{font:inherit;font-weight:600;padding:.5rem .9rem;border:none;border-radius:8px;background:var(--accent);color:#fff;cursor:pointer}
  .up-result:not(:empty){margin-top:.8rem}
  .up-status{color:var(--faint);font-size:.85rem;margin:0}
  .up-error{color:var(--risk);font-size:.85rem;margin:0}
  .up-readonly{color:var(--faint);font-size:.85rem;margin:0 0 1.4rem}
  .up-summary{font-size:.85rem;margin:0 0 .4rem}
  .up-list{margin:0;padding-left:1.1rem;font-size:.82rem}
  .up-list li.ok{color:var(--good)}
  .up-list li.bad{color:var(--risk)}
  .up-bar{height:6px;background:var(--surface-2);border-radius:3px;overflow:hidden;margin-bottom:.4rem}
  .up-bar-fill{height:100%;background:var(--accent);transition:width .15s}
  .del-cell{width:1%;text-align:right}
  .del-btn{background:none;border:none;color:var(--faint);cursor:pointer;font-size:.9rem;padding:.1rem .3rem;border-radius:4px}
  .del-btn:hover{color:var(--risk);background:var(--risk-soft)}
  .search{display:flex;gap:.5rem;margin:.2rem 0 1rem}
  .search input{flex:1;font:inherit;font-size:.85rem;padding:.45rem .7rem;border:1px solid var(--line);border-radius:8px;background:var(--surface);color:var(--ink)}
  .search button{font:inherit;font-size:.85rem;padding:.45rem .8rem;border:1px solid var(--line);border-radius:8px;background:var(--surface);color:var(--ink);cursor:pointer}
  .avatar{width:34px;height:34px;border-radius:50%;object-fit:cover;vertical-align:middle;margin-right:.5rem;border:1px solid var(--line)}
  .idname{font-weight:600}
`;

export function layout(title: string, body: Html): string {
  return `<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>${title}</title><style>${STYLE}</style></head>
<body><div class="wrap">${body.value}</div>
<script src="/helm.js" defer></script>
<script src="/upload.js" defer></script></body></html>`;
}

export function signInPage(error?: string): string {
  const body = html`
    <header class="top">
      <div><h1>bloom<span>·daemon</span></h1><p class="sub">pilot — your blobs, across your servers</p></div>
    </header>
    <form method="post" action="/signin" class="card">
      <label for="id">Sign in</label>
      <input id="id" name="id" placeholder="bunker://…   or   npub1…" autocomplete="off" autofocus />
      <button type="submit">Connect</button>
      ${error ? html`<p class="err">${error}</p>` : ""}
      <p class="hint">
        Paste a <code>bunker://</code> URI (server-side NIP-46 signer) or an <code>npub</code> for read-only.
      </p>
    </form>`;
  return layout("bloom-daemon · sign in", body);
}

export function libraryPage(opts: {
  npub: string;
  relays: string[];
  servers: ServerListing[];
  folders: Folder[];
  blobBySha: Map<string, BlobDescriptor>;
  profile: Profile;
  query: string;
  canUpload: boolean;
}): string {
  const totalBlobs = opts.servers.reduce((n, s) => n + (s.ok ? s.blobs.length : 0), 0);
  const body = html`
    <header class="top">
      <div>
        <h1>bloom<span>·daemon</span></h1>
        <p class="sub">${totalBlobs} blob${totalBlobs === 1 ? "" : "s"} across ${opts.servers.length} server${opts.servers.length === 1 ? "" : "s"}</p>
      </div>
      <div class="idbar">
        ${opts.profile.picture
          ? html`<img class="avatar" src="/blob?u=${encodeURIComponent(opts.profile.picture)}" alt="" />`
          : ""}
        <span class="idname">${opts.profile.name ?? shortNpub(opts.npub)}</span><br />
        ${opts.profile.nip05 ? html`${opts.profile.nip05} · ` : ""}<a href="/logout">sign out</a>
      </div>
    </header>
    <form class="search" method="get" action="/library">
      <input name="q" value="${opts.query}" placeholder="Search — is:image · type:pdf · text…" autocomplete="off" />
      <button type="submit">Search</button>
    </form>
    <p class="relays">via ${opts.relays.length} relay${opts.relays.length === 1 ? "" : "s"}: ${opts.relays.join("  ·  ")}</p>
    ${renderUpload(opts.canUpload)}
    <div id="preview" class="preview"><p class="pv-hint">Select a file to preview it here.</p></div>
    ${renderFolders(opts.folders, opts.blobBySha, opts.canUpload)}
    ${opts.servers.length === 0
      ? html`<div class="server"><p class="empty">No Blossom servers found in your kind-10063 list.</p></div>`
      : opts.servers.map(s => renderServer(s, opts.canUpload))}`;
  return layout("bloom-daemon · library", body);
}

function renderServer(listing: ServerListing, canWrite: boolean): Html {
  const host = hostOf(listing.server);
  if (!listing.ok) {
    return html`
      <section class="server">
        <div class="server-head"><span class="server-host">${host}</span><span class="count bad">error · ${listing.error}</span></div>
      </section>`;
  }
  return html`
    <section class="server">
      <div class="server-head">
        <span class="server-host">${host}</span>
        <span class="count">${listing.blobs.length} blob${listing.blobs.length === 1 ? "" : "s"}</span>
      </div>
      ${listing.blobs.length === 0
        ? html`<p class="empty">Empty.</p>`
        : html`<table><tbody>${listing.blobs.map(b => renderBlobRow(b, canWrite))}</tbody></table>`}
    </section>`;
}

function renderUpload(canUpload: boolean): Html {
  if (!canUpload) {
    return html`<p class="up-readonly">Sign in with a bunker to upload files.</p>`;
  }
  return html`
    <section class="upload">
      <form id="upload-form" class="up-form">
        <input type="file" name="file" />
        <button type="submit">Upload to all servers</button>
      </form>
      <div id="upload-result" class="up-result"></div>
    </section>`;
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
  return html`<div class="up-done">
    <p class="up-summary"><strong>${opts.name ?? "file"}</strong> → ${ok}/${results.length} servers · <span class="hash">${(opts.sha256 ?? "").slice(0, 16)}…</span></p>
    <ul class="up-list">
      ${results.map(
        r => html`<li class="${r.ok ? "ok" : "bad"}">${hostOf(r.server)} — ${r.ok
          ? html`<a href="/blob?u=${encodeURIComponent(r.url ?? "")}" target="_blank" rel="noopener">stored</a>`
          : r.error}</li>`,
      )}
    </ul>
  </div>`.value;
}

function renderFolders(
  folders: Folder[],
  blobBySha: Map<string, BlobDescriptor>,
  canWrite: boolean,
): Html {
  if (!folders || folders.length === 0) return html``;
  return html`
    <section class="folders">
      <div class="folders-head">Folders <span class="count">${folders.length}</span></div>
      ${folders.map(folder => renderFolder(folder, blobBySha, canWrite))}
    </section>`;
}

function renderFolder(
  folder: Folder,
  blobBySha: Map<string, BlobDescriptor>,
  canWrite: boolean,
): Html {
  const depth = folder.path ? folder.path.split("/").filter(Boolean).length - 1 : 0;
  const resolved = folder.shas
    .map(sha => blobBySha.get(sha))
    .filter((blob): blob is BlobDescriptor => blob !== undefined);
  const missing = folder.shas.length - resolved.length;
  const count = `${folder.shas.length} file${folder.shas.length === 1 ? "" : "s"}${folder.visibility === "private" ? " · private" : ""}`;
  return html`<details class="folder" style="margin-left:${depth * 18}px">
    <summary class="folder-sum">
      <span class="folder-name">${folder.name}</span>
      <span class="count">${count}</span>
    </summary>
    ${resolved.length > 0
      ? html`<table><tbody>${resolved.map(b => renderBlobRow(b, canWrite))}</tbody></table>`
      : html`<p class="empty">No files from your listed servers.</p>`}
    ${missing > 0
      ? html`<p class="folder-missing">${missing} file${missing === 1 ? "" : "s"} not found on a listed server.</p>`
      : ""}
  </details>`;
}

function renderBlobRow(blob: BlobDescriptor, canWrite: boolean): Html {
  const shortSha = `${blob.sha256.slice(0, 12)}…`;
  const del = canWrite
    ? html`<td class="del-cell"><button class="del-btn" title="Delete from all servers" h-delete="/delete?sha=${blob.sha256}" h-confirm="Delete this file from all your servers?">✕</button></td>`
    : html``;
  if (!blob.url) {
    return html`<tr>
      <td class="hash">${shortSha}</td>
      <td class="meta">${blob.type ?? "—"}</td>
      <td class="meta">${blob.size != null ? fmtBytes(blob.size) : "—"}</td>
      ${del}
    </tr>`;
  }
  const enc = encodeURIComponent(blob.url);
  const previewUrl = `/preview?u=${enc}&type=${encodeURIComponent(blob.type ?? "")}&sha=${blob.sha256}`;
  // helm.js reads the URL from href on an <a>; h-get is just the "boost me" marker.
  // With JS: click → fetch /preview → swap into #preview. Without JS: navigate to
  // the preview fragment. (Download stays available inside the preview.)
  return html`<tr>
    <td class="hash"><a class="blob-link" href="${previewUrl}" h-get
      h-target="#preview" h-swap="inner" h-push-url="false">${shortSha}</a></td>
    <td class="meta">${blob.type ?? "—"}</td>
    <td class="meta">${blob.size != null ? fmtBytes(blob.size) : "—"}</td>
    ${del}
  </tr>`;
}

/** Fragment swapped into #preview when a blob is clicked. Media loads via the proxy. */
export function previewFragment(opts: { url: string; type: string; sha: string }): string {
  const proxied = `/blob?u=${encodeURIComponent(opts.url)}`;
  const t = opts.type;
  let media: Html;
  if (t.startsWith("image/")) {
    media = html`<img class="pv-media" src="${proxied}" alt="${opts.sha}" />`;
  } else if (t.startsWith("audio/")) {
    media = html`<audio class="pv-media" controls src="${proxied}"></audio>`;
  } else if (t.startsWith("video/")) {
    media = html`<video class="pv-media" controls src="${proxied}"></video>`;
  } else {
    media = html`<p class="pv-none">No inline preview for <code>${t || "unknown type"}</code>.</p>`;
  }
  return html`<div class="pv-inner">
    <div class="pv-head">
      <span class="pv-sha">${opts.sha.slice(0, 16)}…</span>
      <a class="pv-dl" href="${proxied}" download>download ↓</a>
    </div>
    ${media}
  </div>`.value;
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

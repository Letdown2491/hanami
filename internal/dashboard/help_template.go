package dashboard

// The Help page: same two-pane window as Settings (category nav + content pane),
// so it inherits the mobile hamburger drawer and the logo-as-home toolbar for
// free. Content is concise and task-focused ("how do I ..."), static prose with
// a few collapsible FAQ entries; no client JS beyond native <details>.

// Help-nav icons (16px line-art, currentColor). The panes that overlap Settings
// reuse its icon constants (icGeneral / icSharing / icStorage / icRelays /
// icPeers); these cover the help-only panes.
const (
	icHelpKey   = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"><circle cx="5.4" cy="10.6" r="2.8"/><path d="M7.4 8.6 12.8 3.2M10.8 5.2l1.4 1.4M9.4 6.6l1.2 1.2"/></svg>`
	icHelpFiles = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"><path d="M1.9 4.4a1 1 0 0 1 1-1h3l1.4 1.6h4.8a1 1 0 0 1 1 1v5.6a1 1 0 0 1-1 1H2.9a1 1 0 0 1-1-1Z"/></svg>`
	icHelpLock  = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"><rect x="3.2" y="7.1" width="9.6" height="6.4" rx="1.4"/><path d="M5.3 7.1V5.3a2.7 2.7 0 0 1 5.4 0v1.8"/></svg>`
	icHelpQ     = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="6"/><path d="M6.3 6.2a1.8 1.8 0 0 1 3.4.6c0 1.2-1.7 1.5-1.7 2.6"/><circle cx="8" cy="11.5" r=".55" fill="currentColor" stroke="none"/></svg>`
)

// helpCSS: prose blocks + a collapsible FAQ, layered on the Settings card styles.
const helpCSS = `
.help-pane{max-width:720px}
.hrow{padding:.85rem 1.05rem;border-top:1px solid var(--line);font-size:.88rem;line-height:1.6;color:var(--text)}
.hrow:first-child{border-top:none}
.hrow p{margin:0}
.hrow p+p{margin-top:.5rem}
.hrow b{font-weight:600}
.hrow .muted{color:var(--muted)}
.hlead{font-weight:600;display:block;margin-bottom:.15rem}
.hsteps{margin:.45rem 0 0;padding-left:1.15rem;display:flex;flex-direction:column;gap:.4rem}
.hsteps li{padding-left:.15rem}
.scard-note{padding:.7rem 1.05rem;border-top:1px solid var(--line);color:var(--muted);font-size:.8rem;line-height:1.55}
.scard-note b{color:var(--text);font-weight:600}
.hq{border-top:1px solid var(--line)}
.hq>summary{padding:.78rem 1.05rem;cursor:pointer;font-size:.88rem;font-weight:600;list-style:none;
  display:flex;justify-content:space-between;align-items:center;gap:1rem}
.hq>summary::-webkit-details-marker{display:none}
.hq>summary::after{content:"+";color:var(--muted);font-size:1.15rem;line-height:1;font-weight:400}
.hq[open]>summary::after{content:"\2212"}
.hq>summary:hover{color:var(--accent)}
.hq-body{padding:0 1.05rem .85rem;font-size:.85rem;line-height:1.6;color:var(--muted)}
.hq-body b{color:var(--text);font-weight:600}
`

var helpHTML = htmlHead(styleCSS+finderCSS+settingsCSS+helpCSS) + wallpaperStyleBlock + `{{if .BrowserSign}}<meta name="hanami-browser-signer" content="1">{{end}}
<div class="finder" h-boost>
  <input type="checkbox" id="nav-open" class="nav-toggle" hidden aria-hidden="true">
  <label for="nav-open" class="nav-scrim" aria-hidden="true"></label>
  <div class="toolbar">
    <label for="nav-open" class="hamburger" title="Menu" aria-label="Open help navigation">{{icoMenu}}</label>
    <a class="brand" href="/" title="hanami" aria-label="hanami, home">` + brandSVG + `</a>
    <nav class="crumbs"><span class="here">Help</span></nav>
    <div class="tools">` + acctMenuHTML + `</div>
  </div>

  <div class="split">
    <aside class="sidebar settings-nav">
      <div class="sb-sec">Help</div>
      <a class="sb-item {{if eq .Pane "getting-started"}}on{{end}}" href="/help?p=getting-started"><span class="gi">` + icGeneral + `</span>Getting started</a>
      <a class="sb-item {{if eq .Pane "signin"}}on{{end}}" href="/help?p=signin"><span class="gi">` + icHelpKey + `</span>Signing in</a>
      <a class="sb-item {{if eq .Pane "files"}}on{{end}}" href="/help?p=files"><span class="gi">` + icHelpFiles + `</span>Files &amp; folders</a>
      <a class="sb-item {{if eq .Pane "sharing"}}on{{end}}" href="/help?p=sharing"><span class="gi">` + icSharing + `</span>Sharing</a>
      <a class="sb-item {{if eq .Pane "private"}}on{{end}}" href="/help?p=private"><span class="gi">` + icHelpLock + `</span>Private files</a>
      <a class="sb-item {{if eq .Pane "storage"}}on{{end}}" href="/help?p=storage"><span class="gi">` + icStorage + `</span>Storage &amp; backups</a>
      {{if .IsAdmin}}<a class="sb-item {{if eq .Pane "peers"}}on{{end}}" href="/help?p=peers"><span class="gi">` + icPeers + `</span>Peers</a>{{end}}
      <a class="sb-item {{if eq .Pane "relays"}}on{{end}}" href="/help?p=relays"><span class="gi">` + icRelays + `</span>Relays</a>
      <a class="sb-item {{if eq .Pane "troubleshooting"}}on{{end}}" href="/help?p=troubleshooting"><span class="gi">` + icHelpQ + `</span>Troubleshooting</a>
    </aside>

    <main class="main">
      <div class="pane help-pane">
      {{if eq .Pane "getting-started"}}
        <h2 class="pane-title">Getting started</h2>
        <div class="pane-sub">hanami is your own media library. Files live on Blossom servers you control and are indexed by your Nostr identity, so you can reach them from any hanami instance by signing in with the same key.</div>
        <div class="scard">
          <div class="scard-h">Three steps</div>
          <div class="hrow"><ol class="hsteps">
            <li><b>Sign in</b> with your Nostr key (see Signing in).</li>
            <li><b>Upload</b> a file with the Upload button and confirm.</li>
            <li>It's stored on your servers and shows up in your library, organized however you like.</li>
          </ol></div>
        </div>
        <div class="scard">
          <div class="scard-h">Good to know</div>
          <div class="hrow"><p>hanami never holds your secret key. Your signer keeps it and approves each action.</p></div>
          <div class="hrow"><p>Your drive, the encrypted index of your files and folders, and your server list live on your Nostr relays, not on any single server, so your library follows your identity between instances.</p></div>
          <div class="hrow"><p>Your preferences, pinned favorites, and Blossom-server names sync to your account too, so a new device inherits them once you sign in. Preference changes apply here instantly and sync in the background; if your signer or relays are briefly unreachable the sync retries, and in the rare case it can't complete, a preference can fall back to its last synced value on a later refresh, just set it again.</p></div>
        </div>

      {{else if eq .Pane "signin"}}
        <h2 class="pane-title">Signing in</h2>
        <div class="pane-sub">You sign in with a Nostr signer that holds your key and approves each request. hanami only ever sees signatures, never the key itself.</div>
        <div class="scard">
          <div class="scard-h">Browser extension <span class="aside">NIP-07</span></div>
          <div class="hrow"><span class="hlead">Best on desktop.</span><ol class="hsteps">
            <li>Install a signer extension such as Alby or nos2x.</li>
            <li>Click <b>Sign in with Nostr</b> and approve the request in the extension.</li>
          </ol></div>
        </div>
        <div class="scard">
          <div class="scard-h">Remote signer <span class="aside">NIP-46 / bunker</span></div>
          <div class="hrow"><span class="hlead">Works on any device.</span><ol class="hsteps">
            <li>Paste your bunker URI and click <b>Connect</b>.</li>
            <li>Approve the connection in your signer app; hanami waits for it.</li>
          </ol></div>
          <div class="scard-note">A bunker signs on your behalf without exposing your key to the browser, so it's the safer choice on a shared or mobile device.</div>
        </div>

      {{else if eq .Pane "files"}}
        <h2 class="pane-title">Files &amp; folders</h2>
        <div class="pane-sub">Your files and folders live in one encrypted drive, private by default. The drive is the index of your library: relays and servers hold only opaque ciphertext and never learn your folder structure. Folders, pins, views, and search keep it tidy as it grows.</div>
        <div class="scard">
          <div class="scard-h">Organize</div>
          <div class="hrow"><span class="hlead">Make a folder</span><p>Use <b>New folder</b> from the toolbar (in the ⋯ menu on mobile), then move files into it from a file's ⋯ menu → <b>Move to</b>.</p></div>
          <div class="hrow"><span class="hlead">Rename or move</span><p>Open any file or folder's ⋯ menu for Rename, Move, Download, and Delete. Moving a folder carries its whole subtree in one step.</p></div>
          <div class="hrow"><span class="hlead">Merge folders</span><p>A folder's ⋯ menu → <b>Merge into…</b> empties it into another folder. Files and subfolders move over, same-named subfolders combine, and the emptied folder is removed. Nothing is deleted from your servers.</p></div>
          <div class="hrow"><span class="hlead">Customize a folder</span><p>A folder's ⋯ menu → <b>Customize</b> gives it a tag color and an emoji badge, so it stands out at a glance. The styling follows your account.</p></div>
        </div>
        <div class="scard">
          <div class="scard-h">Keep favorites close</div>
          <div class="hrow"><span class="hlead">Pin</span><p>Pin any file or folder from its ⋯ menu to gather it under <b>Pinned</b> in the sidebar. Pins follow your account, so they're there on every device.</p></div>
        </div>
        <div class="scard">
          <div class="scard-h">Uploads</div>
          <div class="hrow"><span class="hlead">Resize large images</span><p>Off by default. Turn it on in <b>Settings → Uploads</b> to cap an image's longest edge as it's uploaded, saving space. It's lossy and one-way: the smaller image is what gets stored, so leave it off if you want originals untouched.</p></div>
        </div>
        <div class="scard">
          <div class="scard-h">Find things</div>
          <div class="hrow"><span class="hlead">Views &amp; sorting</span><p>Switch between icon and list view and change the sort order from the toolbar (the ⋯ menu on mobile).</p></div>
          <div class="hrow"><span class="hlead">Search</span><p>Type in the search box to filter the current view by name.</p></div>
          <div class="hrow"><span class="hlead">Do several at once</span><p>Tick the checkboxes on files to act on a batch, delete, copy, move, or download them as a zip, in one action.</p></div>
        </div>
        <div class="scard">
          <div class="scard-h">Unindexed files</div>
          <div class="hrow"><p>Blobs on your servers that aren't in your drive yet, uploads from other Nostr apps or files from before you migrated, gather under <b>Unindexed</b>. <b>Add to drive</b> pulls one or many into your library, and moving, renaming, or pinning one does the same. A private file with no key is steered to the Bloom Migration rather than made public.</p></div>
        </div>

      {{else if eq .Pane "sharing"}}
        <h2 class="pane-title">Sharing</h2>
        <div class="pane-sub">A share link serves a file or folder through this server, so the person you send it to doesn't need a hanami account or your key.</div>
        <div class="scard">
          <div class="scard-h">Share a file or folder</div>
          <div class="hrow"><p>Open any file or folder's ⋯ menu and choose <b>Share</b> to create a link. It works for public and private files alike.</p></div>
          <div class="hrow"><span class="hlead">Who can access</span><p><b>Anyone with the link</b>, or <b>a specific person</b> who proves they hold a given npub by signing in with their Nostr key.</p></div>
          <div class="hrow"><span class="hlead">Expiry &amp; revoking</span><p>Every link can be set to expire, and you can revoke any link at once from <b>Shared</b> in the sidebar.</p></div>
          <div class="hrow"><span class="hlead">Whole folders</span><p>Share a folder to hand over one browsable link to everything inside it.</p></div>
          <div class="scard-note">Share links only resolve while this instance is online, and stop the moment a link expires or you revoke it. Sharing is on by default; the admin can turn it off in Settings.</div>
        </div>

      {{else if eq .Pane "private"}}
        <h2 class="pane-title">Private files</h2>
        <div class="pane-sub">Your drive already keeps every file's name and folder encrypted. A private file goes further and encrypts the blob itself: your hanami server locks it with a unique per-file key before storing it, so the Blossom servers holding it only ever see ciphertext.</div>
        <div class="scard">
          <div class="scard-h">What's protected</div>
          <div class="hrow"><p>Only you, or someone you deliberately share with, can read a private file. A server storing it can't.</p></div>
          <div class="hrow"><span class="hlead">Sharing a private file</span><p>A share link decrypts it on this server just for the recipient. The stored copy stays encrypted the whole time.</p></div>
          <div class="scard-note"><b>Private hides the contents, not the existence.</b> Your servers can still see that an encrypted file exists and roughly how big it is.</div>
        </div>

      {{else if eq .Pane "storage"}}
        <h2 class="pane-title">Storage &amp; backups</h2>
        <div class="pane-sub">Your files are spread across the Blossom servers in your list plus this instance's built-in store. More copies in more places means your files survive any one server going away.</div>
        <div class="scard">
          <div class="scard-h">Redundancy</div>
          <div class="hrow"><span class="hlead">Set a target</span><p>Choose how many locations every file should live on. hanami tops up anything below target on its own, in the background.</p></div>
          <div class="hrow"><span class="hlead">Check &amp; repair</span><p>Run a durability check any time from <b>Settings → Storage</b> to verify copies and repair anything at risk.</p></div>
        </div>
        <div class="scard">
          <div class="scard-h">Your servers</div>
          <div class="hrow"><p>Add, name, and reorder your Blossom servers in <b>Settings → Servers</b>. New uploads are copied to all your servers; the top one is used first for repairs and as the primary link.</p></div>
        </div>

      {{else if eq .Pane "peers"}}
        <h2 class="pane-title">Peers</h2>
        <div class="pane-sub">Peers are other instances you back up to, kept private and separate from your public server list. They're a backup tier, not places you browse.</div>
        <div class="scard">
          <div class="scard-h">How it works</div>
          <div class="hrow"><p>This instance quietly streams a copy of its blobs, and of your encrypted drive index (the drive key and nodes), to each peer's URL. A peer only accepts backups signed by a node key it has been told to trust, and if you ever start from an empty disk your drive is restored from a peer.</p></div>
          <div class="hrow"><span class="hlead">Add a peer</span><p>In <b>Settings → Peers</b>, give the peer's URL (where you back up to) and/or its node key (whose backups you accept). Hand your own node key to a peer so it will accept yours.</p></div>
          <div class="scard-note">Peers back up in the background on their own. You can set a per-peer or global storage cap so no peer fills your disk.</div>
        </div>
        <div class="scard">
          <div class="scard-h">Reaching a peer behind NAT <span class="aside">FIPS</span></div>
          <div class="hrow"><p>A peer needs a URL you can reach. If both instances are behind NAT with no public address, an optional mesh transport called <b>FIPS</b> can give each a stable <code>&lt;npub&gt;.fips</code> address to back up over. It's a separate daemon, never bundled into hanami.</p></div>
          <div class="hrow"><span class="hlead">Set it up</span><ol class="hsteps">
            <li>Install FIPS on each box and point it at hanami's node key: its <code>node.identity.nsec</code> config accepts hanami's key (hex), so <code>&lt;npub&gt;.fips</code> becomes the same node key shown in Settings → Peers.</li>
            <li>Set hanami's <code>listen_addr</code> to <code>[::]:8443</code> so it binds the mesh. <code>.fips</code> hosts are auto-allowed, so no <code>allowed_hosts</code> entry needed.</li>
            <li>Add the peer here with URL <code>http://&lt;their-npub&gt;.fips:8443</code> and authorize its node key, the normal flow over a <code>.fips</code> URL.</li>
          </ol></div>
          <div class="scard-note">FIPS is optional: a peer with any reachable URL (public, Tailscale, LAN, .onion) doesn't need it. Full walkthrough in the project README.</div>
        </div>

      {{else if eq .Pane "relays"}}
        <h2 class="pane-title">Relays</h2>
        <div class="pane-sub">hanami syncs your drive, the encrypted index of your files and folders, and your server list through the Nostr relays in your NIP-65 relay list. Relays are a sync layer, not the only home: this server keeps its own durable copy and backs it up to your peers.</div>
        <div class="scard">
          <div class="scard-h">Why they matter</div>
          <div class="hrow"><p>If none of your relays are reachable, your library can look empty for a moment. It fills back in as soon as a relay responds, or from this server's own copy of the index.</p></div>
          <div class="hrow"><span class="hlead">Durability</span><p>Relays can prune or drop events, so hanami keeps a durable copy of your drive index and drive key, backs it up to your peers if you run them, and re-seeds any relay that has lost them. Your library and private-file keys never live on relays alone.</p></div>
          <div class="hrow"><span class="hlead">Manage relays</span><p>Add or reorder relays in <b>Settings → Relays</b>, or use <b>Re-sync from relays</b> to pull a fresh copy of your lists.</p></div>
        </div>

      {{else if eq .Pane "troubleshooting"}}
        <h2 class="pane-title">Troubleshooting</h2>
        <div class="pane-sub">Common hiccups and what they usually mean.</div>
        <div class="scard">
          <div class="scard-h">Common questions</div>
          <details class="hq"><summary>I signed in but the page didn't move</summary><div class="hq-body">Sign-in sends you to your library automatically once your signer approves the request. If it ever doesn't, reload once, your session is already created.</div></details>
          <details class="hq"><summary>My library looks empty</summary><div class="hq-body">This is almost always a relay problem, not lost files. Check <b>Settings → Relays</b> and try <b>Re-sync from relays</b>. Your files stay safe on your servers the whole time.</div></details>
          <details class="hq"><summary>Another server shows 0 files</summary><div class="hq-body">That server may be temporarily unreachable, or your relays are down so the file list can't load. Give it a moment and reload.</div></details>
          <details class="hq"><summary>A file won't preview</summary><div class="hq-body">Not every file type has an inline preview. Use <b>Download</b> to open it in the right app.</div></details>
          <details class="hq"><summary>Upload was rejected</summary><div class="hq-body">You may be over your storage quota, or the file already exists. Admins set per-member quotas in <b>Settings → Members</b>.</div></details>
        </div>
      {{end}}
      </div>
    </main>
  </div>
</div>
` + helmFoot

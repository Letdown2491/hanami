# hanami

A self-hosted **Blossom server with a UI on top**: and a generic client for
*any* Blossom server. One Go binary: run your own content-addressed blob store
for a trusted group of npubs, and browse your blobs across every server you
declare, from a server-rendered interface.

Sibling to [torii](https://github.com/Letdown2491) ("a relay with a UI on top"):
same shape, same sumi-e identity, same stances, **keyless** (your nsec never
touches the daemon), private-by-default, thin, dependency-light, ~zero JS.

## What it does

- **Built-in Blossom server**: built on `khatru/blossom`, the same
  production-proven Blossom module [haven](https://github.com/barrydeen/haven) uses,
  over a content-addressed filesystem store, gated to a trusted allowlist of npubs
  (BUD-01/02/04: upload / get / list / delete / mirror).
- **Keyless sign-in**: a NIP-07 browser extension (Alby, nos2x, …) or a NIP-46
  bunker; your key never touches the daemon. Any whitelisted npub can sign in,
  the `owner_npub` is the admin. The session **persists** across restarts and
  reconnects without re-approval.
- **Multi-member**: whitelist several npubs, each with an isolated space (their
  own files, folders, and settings; identical uploads are not deduped across
  members). The owner admin section adds/removes members, sets per-member storage
  quotas, and removes with keep-or-purge of their files. Deletion is refcounted,
  so removing a shared blob never affects another member's copy.
- **Cross-server library**: lists your blobs across every server in your
  `kind-10063` list, deduped by hash, each showing **where it lives** (local
  and/or how many servers), corrected with HEAD-verified placement. The built-in
  store is folded in in-process.
- **Folders** (NIP-51 `bloom-folder:` lists): create, move (re-addresses the
  whole subtree via NIP-09), rename (a real path-rename so path and label stay in
  sync), merge (dissolve one folder into another, unioning same-named subfolders),
  download a folder's public files as a zip, and recursively delete, with
  drill-down navigation and folder-tree pickers for filing files and relocating
  folders. **Private
  files** are encrypted by your hanami server with a per-file key before it uploads
  the ciphertext to Blossom (which only ever stores ciphertext); passphrase- or
  NIP-44-unlock, and decrypt-and-serve with Range support for media seeking.
- **Upload / delete / bulk actions**: store on the built-in server and
  replicate to your declared servers via your signer, with an optional
  downscale-on-upload that caps a large image's longest edge before it's stored
  (off by default; Settings → Uploads); multi-select for batch delete, copy,
  move, and zip download.
- **Share links**: mint a link to a file, or a whole folder, that anyone can view
  in a browser, or restrict it to a specific npub (they sign in with that Nostr
  key). Server-mediated so it can actually expire or be revoked: for a private
  file hanami records the key at creation and `/s/<id>` decrypts-and-serves (so
  Blossom and relays still only ever see ciphertext); a public file is proxied
  as-is; a folder share is a browsable snapshot of its subtree. A "Shared" view in
  the sidebar lists every link with its audience, expiry, and age, and revokes any. A
  Settings → Sharing pane holds the instance controls (public-read toggle, a
  master switch) and per-folder "don't allow sharing". Works while your instance
  is online at a public URL.
- **Durability**: keep every file on at least N locations. Placement is
  HEAD-verified (BUD-12 marks `/list` optional and servers under-report it) and
  trusted as the source of truth, kept fresh by a background scrub that runs by
  default, so the "x of y synced" status and per-server sidebar counts are right
  without a manual repair; a check-&-repair panel tops up under-replicated files.
- **Federation peers**: a private backup tier of your own other instances, kept
  out of your public kind:10063 list. Each instance has a persistent node key and,
  in the background (no sign-in, no signer prompts), streams a copy of its blobs to
  every peer it has a URL for, staying the sole bridge (a peer never learns your
  public servers, so it's NAT/Tailscale-friendly), private files replicate as
  ciphertext. A peer's node key authorizes its backups on its own, so the member
  list stays humans-only. Settings → Peers manages them, with live backup status.
- **Inline preview**: images (proxied, resized thumbnails) and text / Markdown
  / code, rendered with an owned CommonMark-subset renderer (no extra
  dependencies). Videos get grid posters captured client-side (no ffmpeg) and
  cached locally, with a play badge; public posters are shared by hash, private
  ones cached per-owner.
- **Make it yours**: name your Blossom servers (they show throughout the UI
  instead of bare hostnames, stored as a NIP-78 event that follows your npub) and
  set any image as the desktop wallpaper behind the window.

## Run

Requires Go ≥ 1.26. No build step needed for development.

```sh
cp config.example.toml config.toml     # then add your npub to "members"
go run ./cmd/hanami                     # → http://127.0.0.1:8787
```

Or build a single static binary:

```sh
go build -o hanami ./cmd/hanami
./hanami -config config.toml
```

Open <http://127.0.0.1:8787> and sign in with your NIP-07 browser extension or a
`bunker://…` URI. Any whitelisted npub can sign in; the `owner_npub` is the admin.

## Docker

```sh
cp config.docker.toml.example config.docker.toml   # add your npub
docker compose up -d --build                       # → http://127.0.0.1:8787
```

Binds to loopback by default. Set `HANAMI_BIND` (e.g. a Tailscale IP) in a
`.env`, or put it behind a TLS reverse proxy, for a public instance.

## Config (`config.toml`)

```toml
listen_addr = "127.0.0.1:8787"
data_dir = ".data"
service_url = "http://127.0.0.1:8787"
owner_npub = "npub1youownernpub…"   # the instance admin (manages members + quotas)
members = []                         # whitelisted npubs; each gets an isolated space
allow_public_reads = true
redundancy_target = 3
# scrub_interval_min = 180           # background durability scrub default; 0/unset = default, negative = off (owner can change it live in Settings)
# max_blob_size = 100000000          # per-upload byte cap (default 100 MB)
# max_concurrent_uploads = 8         # cap on in-flight ingestions (peak memory ≈ this × max_blob_size)
# restrict_servers_to_public = false # true = reject member server URLs on loopback/LAN/CGNAT (public instances)

# Federation peers (private backup tier; also addable live in Settings → Peers):
# peer_quota = 10000000000            # global cap (bytes, 10 GB here) on what a peer may back up here; 0 = unlimited
# [[peers]]
# url   = "https://backup.example"    # where this instance backs up to (outbound)
# npub  = "npub1peernodekey…"         # the peer's node key, whose backups we accept (inbound)
# name  = "Backup box"                # optional label
# quota = 5000000000                  # optional per-peer inbound cap (bytes, 5 GB here); overrides peer_quota
```

- **`owner_npub`**: the instance admin. Always a member, and the only key that can
  manage the whitelist and per-member storage quotas (Settings → Members).
- **`members`**: the whitelisted npubs. Each can sign into the dashboard with its
  own isolated space and upload/delete/list on the built-in Blossom server over
  the wire (BUD-11). Empty = owner-only.
- **`allow_public_reads`**: when `false`, `GET /<sha>` is member-gated too
  (a fully private instance). Blobs are content-addressed, so public reads are
  the common default.
- **`redundancy_target`**: keep each file on at least this many locations
  (built-in store + declared servers); drives the durability status and repair.
- **`[[peers]]`**: federation peers, a private backup tier of your own other
  instances, out of the public kind:10063 list. Each entry has a `url` this
  instance backs up to and/or an `npub` (the peer's node key) whose backups this
  instance accepts; `name` is optional. Config peers are pinned; more can be added
  live in Settings → Peers. This instance's own node key (shown there) is what a
  peer whitelists to accept your backups. A peer's inbound backups can be capped:
  `peer_quota` sets a global default (bytes; 0 = unlimited) and a per-peer `quota`
  overrides it (also editable in Settings → Peers).
  - The node key itself lives in **`<data_dir>/instance_key`** (0600),
    auto-generated on first launch. To use a specific identity instead, write it
    there before first launch as either raw hex or a bech32 `nsec1…`. The same
    key can drive a FIPS mesh transport (`FIPS_NSEC`); hanami accepts any peer
    URL, including a `<npub>.fips` host (those are auto-allowed, no
    `allowed_hosts` entry needed).
- **`scrub_interval_min`**: how often the background durability scrub HEAD-verifies
  placement and tops up under-replicated files (keeps the "synced" counts fresh
  without a manual repair). `0`/unset uses a sensible default; a negative value
  disables it. This is only the seed default: the owner can change the interval,
  or turn it off, live in Settings > Storage (persisted, no restart).
- For a public instance set `allowed_hosts` and `trusted_proxies` and put it
  behind a TLS-terminating reverse proxy, see
  [deploy/PUBLIC-DEPLOYMENT.md](deploy/PUBLIC-DEPLOYMENT.md). Otherwise bind to
  loopback and reach it over Tailscale/Tor.

## Reaching a peer over FIPS (optional)

A peer needs a URL you can reach. If both instances are behind NAT with no
public address, [FIPS](https://fips.network) (a separate mesh daemon, never
bundled) can give each a stable `<npub>.fips` address to back up over. hanami
just speaks HTTP to that hostname; FIPS does the routing at the OS layer.

The trick is that **one identity drives both**: hanami's node key is the FIPS
node identity, so `<npub>.fips` is the same npub your peers already authorize.
On each box:

1. **Install FIPS** ([github.com/jmcorgan/fips](https://github.com/jmcorgan/fips))
   and point it at hanami's key. FIPS's `node.identity.nsec` config field accepts
   raw hex and always overrides its auto-generated `fips.key`, and hanami's key is
   hex, so in `/etc/fips/fips.yaml`:

   ```yaml
   node:
     identity:
       nsec: "<paste the contents of your hanami data_dir/instance_key>"
   ```

   `chmod 600 /etc/fips/fips.yaml` (it now holds a secret) and restart FIPS.
   Confirm `fipsctl show status | jq .npub` matches the node key shown in
   Settings → Peers.
2. **Bind hanami to the mesh**: `listen_addr = "[::]:8443"`. `.fips` hosts are
   auto-allowed, so no `allowed_hosts` entry is needed.
3. **Add the peer** in Settings → Peers with URL `http://<their-npub>.fips:8443`
   and authorize its node key: the normal peer flow, just over a `.fips` URL.
   FIPS handles discovery (a Nostr relay for internet peers, or mDNS on a LAN).

A containerized sidecar starter (identity injected from hanami's key file) is in
[deploy/fips-sidecar/](deploy/fips-sidecar/): experimental, verify against your
FIPS release.

## Layout

```
cmd/hanami            one binary: dashboard + Blossom server on one port
internal/
  server              khatru/blossom + the trusted-npub allowlist (Reject* hooks)
  blobstore           content-addressed byte store (files) + SQLite ownership index
  members             mutable, persisted npub whitelist + per-member quotas
  peers               federation-peer list (private backup tier) + node-key auth
  dashboard           server-rendered UI (sumi-e), embeds helm.js
  session             per-member sign-in (bunker/NIP-07); persistence; lazy discovery
  signer              Signer interface, LocalSigner + NIP-46 BunkerSigner
  blossom             client: BUD-11 auth, list/upload/delete, FetchBlob (local fast-path + healing)
  library             cross-server assembly (dedupe by hash, replication tracking)
  discovery           NIP-65 relays + kind-10063 servers + profile
  folders             bloom-folder parser + fetch (NIP-09 deletions applied client-side)
  privatelist         private library: NIP-44 + passphrase (PBKDF2→AES-GCM) envelopes
  privblob            AES-256-GCM private-blob decrypt (WebCrypto-compatible)
  nip44check          NIP-44 v2 conformance against the reference vectors
  browsersign         NIP-07 browser-signer bridge (long-poll, zero project JS)
  netguard            SSRF-guarded HTTP clients (dial-time IP policy for fetches)
  markdown            owned CommonMark-subset renderer (text/Markdown preview)
  imgstrip            image thumbnailing with a bounded decode guard
```

## Test

```sh
go test ./...          # unit + in-process integration (client ↔ server, bunker ↔ relay)
go test -race ./...    # data-race check (hanami's own code)
```

The crypto is vector-verified: private-blob and passphrase-envelope decryption
run against golden vectors produced by WebCrypto, and NIP-44 runs the official
paulmillr/nip44 reference set, so the on-wire formats stay byte-compatible with
existing data.

## History

hanami is a Go rewrite of [Bloom](https://github.com/Letdown2491/bloom), a
TypeScript Blossom client, rebuilt in Go for a single static binary, native
crypto, and consistency with the Go-based infrastructure in the same ecosystem
(sibling to [torii](https://github.com/Letdown2491)).

Because it targets the same on-relay formats, hanami stays interoperable with
Bloom: the same `bloom-folder:` folder lists, the same private-list format, and
byte-for-byte-compatible private-blob encryption, so your folders and files move
between the two without conversion. The Go packages carry `// Ports …ts`
attributions to their Bloom origins.

See [CHANGELOG.md](CHANGELOG.md) for notable changes.

## License

[MIT](LICENSE) © 2026 Letdown2491

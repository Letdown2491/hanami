# Deploying hanami publicly (VPS + Caddy)

hanami is multi-member: any whitelisted npub can sign into the dashboard, and
each gets an isolated space (their own files, folders, and settings). The
`owner_npub` is the admin, they manage the member whitelist and per-member
storage quotas. Every dashboard session is gated by a session cookie. The Blossom
wire protocol (public blob reads + BUD-11-signed uploads) is served on the same
port and is meant to be public. This guide puts hanami behind Caddy for TLS.

> **The one rule:** bind hanami to **loopback** and let Caddy be the only public
> listener. Reaching the port is not authentication for the *wire* protocol's
> anonymous surface, and the dashboard's safety depends on the cookie + TLS.

## 1. Configure hanami

In `/etc/hanami/config.toml`:

```toml
listen_addr     = "127.0.0.1:8787"          # loopback ONLY
data_dir        = "/var/lib/hanami"
service_url     = "https://files.example.com"
owner_npub      = "npub1you..."             # the admin (manages members + quotas)
allowed_hosts   = ["files.example.com"]     # anti-DNS-rebinding
trusted_proxies = ["127.0.0.1", "::1"]      # trust Caddy's X-Forwarded-Proto
allow_public_reads = true                    # false = fully private (member-gated reads)
members = []                                 # whitelisted npubs; each gets an isolated dashboard space
# max_concurrent_uploads = 8                 # bounds peak memory (~this * max_blob_size); lower on a small VPS
```

`owner_npub` is what claims the instance, there's no first-visitor race, because
ownership is whatever you put here.

## 2. Front it with Caddy

Copy `deploy/Caddyfile.example` into your Caddy config, set your domain, reload:

```
sudo cp deploy/Caddyfile.example /etc/caddy/Caddyfile   # edit the domain
sudo systemctl reload caddy
```

Caddy handles HTTPS automatically and sets `X-Forwarded-Proto=https`, which hanami
(trusting loopback) uses to mark the session cookie `Secure` and to build the
correct sign-in URL.

## 3. Run hanami

```
sudo cp deploy/hanami.service /etc/systemd/system/
sudo useradd --system --home /var/lib/hanami hanami   # if it doesn't exist
sudo systemctl enable --now hanami
```

Then open `https://files.example.com`, sign in with your `owner_npub` key
(NIP-07 extension or a NIP-46 bunker), and you're the operator.

## What's protected, and what isn't

| Surface | Exposure |
| --- | --- |
| Dashboard (`/`, `/app/*`, `/view`, …) | **Members only**, session cookie; each member sees only their own space |
| Admin (`/settings/members-*`) | **Owner-only**, manages the whitelist + quotas |
| Blossom `GET /<sha>` | Public if `allow_public_reads = true`, else member-gated |
| Blossom `PUT /upload`, `/media`, `/mirror`, `DELETE`, `GET /list` | **Members only**, per-request BUD-11 signature (server-bound, replay-proof) |

Defense-in-depth already in place: real per-member isolation (scoped enumeration +
refcounted deletion, so one member's delete never touches another's copy), CSRF
(same-origin) checks on dashboard mutations (the cookie-free Blossom wire is instead
gated per-request by BUD-11 signatures), a Host allowlist (DNS-rebinding), a strict CSP +
`nosniff`, SSRF-guarded outbound fetches, content-addressed path validation, an
upload-concurrency cap, and image-decode/upload size caps.

## Hardening you still own

- **Rate limiting.** Caddy has none built in, use the `caddy-ratelimit` plugin,
  nftables per-source connection caps, or an nginx front. Pair with fail2ban.
- **Storage.** Uploads consume disk. Set per-member quotas from the owner admin
  section (Settings -> Members) to bound each member; watch `data_dir` for the
  instance total. A member with **no** quota costs nothing to check, but once a
  quota is set every upload and BUD-06 pre-flight for that member sums their
  stored bytes, which scales with how many blobs they own and runs on the index's
  single connection. At a few thousand blobs it is sub-millisecond; at tens of
  thousands it is worth measuring, since a slow sum also queues blob reads behind
  it. `max_concurrent_uploads` bounds *memory* (not disk): budget
  `max_concurrent_uploads × max_blob_size`. The 8 × 100 MB default wants several GB
  free, so on a 1-2 GB VPS set it to 4 or lower.
- **Backups.** Back up the **entire `data_dir`** — it is all key-equivalent.
  Backing up only `blobs/` loses the encrypted drive index and keys. The set is:
  `blobs/` (the bytes), `index.db` + `eventvault.db` (blob index + the drive
  durability system-of-record, which holds the drive nodes and drive key; include
  their `-wal`/`-shm`), `shares.db` (share decryption keys), `members.db` (the
  whitelist), `instance_key` + `peers.json` (node/peer identity), and
  `session.json` (a durable bunker credential, file-perm protected). Losing any of
  these is not recoverable from the blobs alone.

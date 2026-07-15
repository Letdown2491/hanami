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
# max_concurrent_uploads = 8                 # bounds peak memory (~this * max_blob_size)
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
| Blossom `PUT /upload`, `DELETE` | **Members only**, per-request BUD-11 signature |

Defense-in-depth already in place: real per-member isolation (scoped enumeration +
refcounted deletion, so one member's delete never touches another's copy), CSRF
(same-origin) checks on mutations, a Host allowlist (DNS-rebinding), a strict CSP +
`nosniff`, SSRF-guarded outbound fetches, content-addressed path validation, an
upload-concurrency cap, and image-decode/upload size caps.

## Hardening you still own

- **Rate limiting.** Caddy has none built in, use the `caddy-ratelimit` plugin,
  nftables per-source connection caps, or an nginx front. Pair with fail2ban.
- **Storage.** Uploads consume disk. Set per-member quotas from the owner admin
  section (Settings -> Members) to bound each member; watch `data_dir` for the
  instance total. `max_concurrent_uploads` bounds *memory* (not disk).
- **Backups.** `data_dir/blobs` + `data_dir/index.db` (+ its `-wal`/`-shm`). Note `session.json` holds
  a durable bunker credential (file-perm protected), treat it as key-equivalent.

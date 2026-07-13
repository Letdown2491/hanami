# Deploying hanami publicly (VPS + Caddy)

hanami is single-owner: exactly one npub (`owner_npub`) can sign into the
dashboard, and the dashboard is gated by a session cookie. The Blossom wire
protocol (public blob reads + BUD-11-signed uploads) is served on the same port
and is meant to be public. This guide puts hanami behind Caddy for TLS.

> **The one rule:** bind hanami to **loopback** and let Caddy be the only public
> listener. Reaching the port is not authentication for the *wire* protocol's
> anonymous surface, and the dashboard's safety depends on the cookie + TLS.

## 1. Configure hanami

In `/etc/hanami/config.toml`:

```toml
listen_addr     = "127.0.0.1:8787"          # loopback ONLY
data_dir        = "/var/lib/hanami"
service_url     = "https://files.example.com"
owner_npub      = "npub1you..."             # only you can sign in
allowed_hosts   = ["files.example.com"]     # anti-DNS-rebinding
trusted_proxies = ["127.0.0.1", "::1"]      # trust Caddy's X-Forwarded-Proto
allow_public_reads = true                    # false = fully private (member-gated reads)
members = []                                 # add npubs to let others upload to your server
```

`owner_npub` is what claims the instance — there's no first-visitor race, because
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
| Dashboard (`/`, `/app/*`, `/settings/*`, `/blob`, `/view`, …) | **Owner-only** — session cookie + `owner_npub` |
| Blossom `GET /<sha>` | Public if `allow_public_reads = true`, else member-gated |
| Blossom `PUT /upload`, `DELETE` | **Members only** — per-request BUD-11 signature |

Defense-in-depth already in place: CSRF (same-origin) checks on mutations, a Host
allowlist (DNS-rebinding), a strict CSP + `nosniff`, SSRF-guarded outbound fetches,
content-addressed path validation, and image-decode/upload size caps.

## Hardening you still own

- **Rate limiting.** Caddy has none built in — use the `caddy-ratelimit` plugin,
  nftables per-source connection caps, or an nginx front. Pair with fail2ban.
- **Storage.** Public/member uploads consume disk. Watch `data_dir`; there's no
  hard quota yet.
- **Backups.** `data_dir/blobs` + `data_dir/index.json`. Note `session.json` holds
  a durable bunker credential (file-perm protected) — treat it as key-equivalent.

# Deploying hanami

hanami is a single static binary (CGO-free, no runtime dependencies). This is the quickstart. For a hardened public deployment behind Caddy, see **[deploy/PUBLIC-DEPLOYMENT.md](deploy/PUBLIC-DEPLOYMENT.md)**.

## Run the binary

1. Download the release for your platform (`linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`, or `windows/amd64`) from the [Releases page](https://github.com/Letdown2491/hanami/releases) and verify it against `SHA256SUMS`, or build it: `go build ./cmd/hanami`.
2. Copy the config template and set three fields:
   ```sh
   cp config.example.toml config.toml
   # edit config.toml:
   #   owner_npub  = "npub1you..."   your npub (the admin)
   #   service_url = "..."           the URL clients reach this instance at
   #   data_dir    = "..."           where blobs + databases live
   ```
3. Run it:
   ```sh
   ./hanami -config config.toml
   ```
   On first run it creates the data dir, its node key, and its databases, then prints its URL. Sign in there with a NIP-07 browser extension or a NIP-46 bunker.

That's a working instance on loopback. `members = []` keeps it owner-only; add npubs to grant others their own space.

## Run as a systemd service

A unit file is in [deploy/hanami.service](deploy/hanami.service). It runs as a dedicated `hanami` user, so create that first. Install the binary to `/usr/local/bin/hanami`, put your config at `/etc/hanami/config.toml` (with `data_dir = "/var/lib/hanami"`), then:

```sh
sudo useradd --system --no-create-home --shell /usr/sbin/nologin hanami
sudo cp deploy/hanami.service /etc/systemd/system/hanami.service
sudo systemctl daemon-reload && sudo systemctl enable --now hanami
```

## Expose it publicly (TLS)

**Keep `listen_addr` on loopback** and let a TLS-terminating reverse proxy be the only public listener, hanami prints a startup warning if you bind a public interface. A ready config is in [deploy/Caddyfile.example](deploy/Caddyfile.example); the full walk-through (VPS, DNS, `allowed_hosts`, `trusted_proxies`, members, quotas) is in [deploy/PUBLIC-DEPLOYMENT.md](deploy/PUBLIC-DEPLOYMENT.md).

## Run with Docker

Multi-arch images are published to GitHub Container Registry:

```sh
docker run -d --name hanami \
  -p 127.0.0.1:8787:8787 \
  -v hanami-data:/data \
  -v "$PWD/config.docker.toml:/etc/hanami/config.toml:ro" \
  ghcr.io/letdown2491/hanami:latest
```

Start from [config.docker.toml.example](config.docker.toml.example) (it uses `data_dir = "/data"`, the mounted volume). Put Caddy in front for TLS exactly as with the binary.

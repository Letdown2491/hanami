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

## Back up your data

Everything hanami persists lives under `data_dir`: the blob bytes (`blobs/`), the SQLite databases (`index.db`, `eventvault.db`, `members.db`, `shares.db`, each with `-wal`/`-shm` sidecars), the node identity (`instance_key`), and small state files (`peers.json`, `session.json`, `durability.json`, `instance.json`). Two of these are easy to under-value:

- **`eventvault.db`** is the durable copy of your encrypted-drive index and keys. If you lose it *and* your relays prune the events, private files become unrecoverable.
- **`instance_key`** is your node's identity. Lose it and your npub changes: peers reject your backups and you can no longer fetch your own peer-side backups.

So back up the **whole `data_dir`**. The caches in it (`thumbs/`, `wallpapers/`, `avatars/`) regenerate on their own, so it's fine to include or skip them, but never cherry-pick the databases.

**Do it with hanami stopped.** hanami runs SQLite in WAL mode: while it's running, the `.db` files can be nearly empty with all committed data sitting in the `-wal` sidecars, so a copy that grabs only the `.db` files (or copies a live directory mid-write) restores **empty or torn databases with no error**. On a clean stop (`SIGTERM` / `systemctl stop` / `docker stop`) hanami drains requests and checkpoints every database, leaving self-contained `.db` files.

```sh
sudo systemctl stop hanami                 # checkpoints the WAL on shutdown
sudo tar czf hanami-backup.tar.gz -C /var/lib hanami   # the whole data_dir
sudo systemctl start hanami
```

A filesystem/volume atomic snapshot (LVM/ZFS/btrfs) of `data_dir` is also safe and needs no downtime. The databases contain your drive key and share-link decryption keys, so keep the backup private (restrictive file permissions; the live `data_dir` is already `0700`).

**Restore:** stop hanami, replace `data_dir` with the backup, start it. Node identity and all data return unchanged.

**Docker:** the data lives in the named volume, so `docker compose down -v` **destroys it permanently**, use plain `down`. To back the volume up, stop the container first, then:

```sh
docker run --rm -v hanami-data:/data -v "$PWD:/backup" busybox \
  tar czf /backup/hanami-backup.tar.gz -C /data .
```

**Upgrades/downgrades:** upgrades migrate schemas forward automatically. Do **not** run an older binary from before the encrypted-drive migration against a newer `data_dir`, that downgrade is unsupported and will fail vault writes.

# hanami backup node over FIPS (sidecar)

> **Experimental, but spike-tested end to end (2026-07).** A backup-only hanami
> reachable *only* over a [FIPS](https://fips.network) mesh, good for a backup
> target that sits behind NAT with no public URL. FIPS is a separate mesh daemon,
> never bundled into hanami; hanami just speaks HTTP to a `<npub>.fips` hostname.

## What this is

Two containers sharing one network namespace:

- **`fips`**: the FIPS daemon (installed from its `.deb`) + dnsmasq for `.fips`
  resolution. Owns the netns and the `fips0` TUN.
- **`hanami`**: a backup-only instance joining that namespace
  (`network_mode: service:fips`), so it's reachable at its own `<npub>.fips` and
  can only be reached over the mesh.

**One identity.** hanami's node key *is* the FIPS identity. Put the same key in
`data/instance_key` (hanami) and `FIPS_NSEC` (the sidecar); hanami's hex works
directly, since FIPS's `node.identity.nsec` accepts hex. Then `<npub>.fips` is the
node key your primary authorizes.

Keeping those two keys the same is **load-bearing**, not just tidy. Since 0.13.0 a
BUD-11 token is checked against the names this instance answers to, and a node
derives its own mesh name from its node key. So if `FIPS_NSEC` and
`data/instance_key` differ, the primary signs its backups for the mesh name it
dialed, this node computes a different one, and every backup is refused with
`authorization is bound to a different server` (HTTP 401). If you must run them on
separate keys, put the dialed `<npub>.fips` name in this node's `allowed_hosts`.

## Run

```sh
cd deploy/fips-sidecar
cp .env.example .env
cp config.toml.example config.toml
mkdir -p data

# One key for both hanami and FIPS:
openssl rand -hex 32 | tee data/instance_key
# Put that same value in .env as FIPS_NSEC=, and set FIPS_PEER_NPUB / FIPS_PEER_ADDR
# to your primary deployment's FIPS npub + public UDP endpoint (default port 2121).
# In config.toml, set the [[peers]] npub to your primary's node key (inbound auth).

docker compose up -d --build
```

Get this node's address (hand it to your primary as the peer URL):

```sh
docker compose exec fips fipsctl show status | jq -r '"http://" + .npub + ".fips:8787"'
docker compose exec fips fipsctl show peers   # the primary should show "connected"
```

## On the primary (the box being backed up)

1. **Resolve `.fips`.** hanami uses a pure-Go resolver, so `.fips` must route
   through the OS resolver. On systemd hosts, enable the shipped integration:
   ```sh
   sudo systemctl enable --now fips-dns.service
   getent hosts <this-node-npub>.fips     # should return an fd… address
   ```
2. **Add the peer**: Settings → Peers → Add, URL `http://<this-node-npub>.fips:8787`,
   no node key (the primary only pushes). Its replicator then streams every blob
   to this backup node over the mesh.

> **Hardened primaries:** peer replication is exempt from the `restrict_servers_to_public`
> SSRF policy as of **hanami 0.6.0**, so a public instance can back up to a `.fips`
> (ULA `fd00::/8`) peer with `restrict_servers_to_public = true` left on. On older
> builds you'd have to set it to `false`.

## Notes / still rough

- The example URLs here use port **8787** (this sidecar keeps hanami's default
  listen port). It's just the bind port: if your primary binds a different one
  (the top-level README's FIPS example uses `[::]:8443`), put that port in the
  `.fips` peer URL instead.
- The FIPS image builds from the v0.4.1 `.deb` (pin/upgrade in `Dockerfile.fips`).
- The sidecar sets a static peer (`FIPS_PEER_*`) and dials out. For Nostr-based
  discovery instead, see the FIPS docs (`docs/how-to/enable-nostr-discovery.md`).
- No strict iptables isolation here (the reference `examples/sidecar-nostr-relay`
  in github.com/jmcorgan/fips adds it); add it if the app container shouldn't
  touch anything but the mesh.
- Mesh MTU is ~1203; fine for backup, modest for very large media.

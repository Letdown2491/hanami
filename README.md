# hanami

A self-hosted **Blossom server with a UI on top** — and a generic client for
*any* Blossom server. One Go binary: run your own content-addressed blob store
for a trusted group of npubs, and browse your blobs across every server you
declare, from a server-rendered interface.

Sibling to [torii](https://github.com/Letdown2491) ("a relay with a UI on top"):
same shape, same sumi-e identity, same stances — **keyless** (your nsec never
touches the daemon), private-by-default, thin, dependency-light, ~zero JS.

## What it does

- **Built-in Blossom server** — `khatru/blossom` over a content-addressed
  filesystem store, gated to a trusted allowlist of npubs (BUD-01/02/04:
  upload / get / list / delete / mirror). The same module [haven](https://github.com/bitvora/haven)
  runs in production.
- **Keyless sign-in** — a NIP-46 bunker (full signing) or an npub (read-only).
  The daemon holds only an ephemeral client key; the session **persists** across
  restarts and reconnects without re-approval.
- **Cross-server library** — lists your blobs across every server in your
  `kind-10063` list, deduped by hash, each showing **where it lives** (local
  and/or how many servers). The built-in store is folded in in-process.
- **Folders** (NIP-51 `bloom-folder:` lists) with drill-down navigation, and
  **private files** (browse, passphrase- or NIP-44-unlock, and decrypt-and-serve
  with Range support for media seeking).
- **Upload / delete** — stored on the built-in server and replicated to your
  declared servers via your signer.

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

Open <http://127.0.0.1:8787> and sign in with a `bunker://…` URI (full access)
or an `npub1…` (read-only).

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
members = ["npub1youruploadernpub…"]
allow_public_reads = true
```

- **`members`** — npubs allowed to upload/delete/list on the built-in server
  (the trusted group). Everyone else's signed request is rejected.
- **`allow_public_reads`** — when `false`, `GET /<sha>` is member-gated too
  (a fully private instance). Blobs are content-addressed, so public reads are
  the common default.
- Bind to loopback and reach it over Tailscale/Tor, or put it behind a
  TLS-terminating reverse proxy for a public instance.

## Layout

```
cmd/hanami            one binary: dashboard + Blossom server on one port
internal/
  server              khatru/blossom + the trusted-npub allowlist (Reject* hooks)
  blobstore           content-addressed filesystem store + BlobIndex
  dashboard           server-rendered UI (sumi-e), embeds helm.js
  session             single-user sign-in; bunker/npub; persistence; lazy discovery
  signer              Signer interface — LocalSigner + NIP-46 BunkerSigner
  blossom             client: BUD-11 auth, list/upload/delete, FetchBlob (local fast-path + healing)
  library             cross-server assembly (dedupe by hash, replication tracking)
  discovery           NIP-65 relays + kind-10063 servers + profile
  folders             bloom-folder parser + fetch (NIP-09 deletions applied client-side)
  privatelist         private library: NIP-44 + passphrase (PBKDF2→AES-GCM) envelopes
  privblob            AES-256-GCM private-blob decrypt (WebCrypto-compatible)
  nip44check          NIP-44 v2 conformance against the reference vectors
```

## Test

```sh
go test ./...          # unit + in-process integration (client ↔ server, bunker ↔ relay)
go test -race ./...    # data-race check (hanami's own code)
```

The crypto is vector-verified: private-blob and passphrase-envelope decryption
run against golden vectors produced by WebCrypto, and NIP-44 runs the official
paulmillr/nip44 reference set — so the on-wire formats stay byte-compatible with
existing data.

## History

hanami began as a TypeScript pilot (originally "bloom-daemon") that proved the
riskiest migration seams, then was rewritten in Go for a single static binary,
native crypto, and consistency with the Go-based infrastructure in the same
ecosystem. The TypeScript tree has been retired; its behaviour lives on in the
Go packages above, which carry `// Ports …` attribution to their origins.

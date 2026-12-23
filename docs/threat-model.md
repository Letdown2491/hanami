# hanami threat model and known limitations

This document describes what hanami defends against, what it deliberately does not, and
the limitations it is honest about. It is the security model; for how to report a
vulnerability see [SECURITY.md](../SECURITY.md).

## Stance

hanami is self-hosted. You run the process, so you and anyone with access to its host and
data directory are inside the trust boundary. hanami's job is to protect *your data from
everyone else in the system*: the public internet, other members on a shared instance, the
Nostr relays, the Blossom storage servers, and any backup peers. None of those are trusted.

Private files are encrypted by hanami with a per-file random key before they leave the
process, so storage servers only ever hold ciphertext. Public files are, by definition,
public: they are stored and served as plaintext.

## Trust model

hanami's design is grounded in these actors. Each row states what the actor cannot do; the
protections were verified against the code.

| Actor | Who | Cannot |
| --- | --- | --- |
| A1 | Anonymous internet | Read your library, listing, file names, or folder structure; upload; delete; or enumerate. (See the public-reads note below for the one thing an anonymous party *can* do by default.) |
| A2 | A member on a multi-tenant instance | Read, delete, or enumerate another member's files. Isolation is keyed per npub across the view cache, drive nodes, drive key, private-file keys, placement overlay, and event vault; blob deletion is a per-owner refcount, so removing your ownership never deletes bytes another member still owns. |
| A3 | An owner-authorized backup peer | Read, delete, or enumerate what it stores. Peer authorization is owner-only; a peer's reads are scoped to the events it pushed; every event it pushes is signature-verified with author == owner enforced when the data is read back. |
| A4 | A malicious relay | Roll back your drive (the vault keeps the newest-`created_at` version, and a forged newer timestamp is impossible without your signature) or forge events. |
| A5 | A lying storage server | Cause data loss. Durability healing is additive only (it adds copies when under target; nothing prunes the local copy on a remote's possession claim), and fetched bytes are verified against their hash. |
| A6 | A hostile signer or bunker | Bind your session to an identity it did not prove. NIP-46 lets a signer report a user pubkey different from its own, so that reply is treated as a claim, not a fact: it is accepted only when the `bunker://` handshake already proves it (the reported key IS the one in the URI, and every NIP-46 response is encrypted to that key), and otherwise the signer must decrypt a random nonce encrypted to the key it claims. NIP-07 uses a signature-verified challenge. Membership is re-checked on the proven key, and a restored session re-proves it rather than trusting what was persisted. |
| A7 | Local / host access | This is the trust boundary, not an adversary. The operator has full access by design. |

Note on A6: if your bunker proves a *different* member's key, the session binds to that
member. That is the honest meaning of "the key the signer proves", you trust your signer
for identity.

## What is protected

- **Tenant isolation** keyed per npub across every cache, index, and key store.
- **Private-file confidentiality**: per-file random keys, whole content encrypted before
  upload, drive key stored only as ciphertext encrypted to your own key.
- **Additive-only durability** backed by a local system-of-record vault, so relay or
  storage loss cannot destroy the drive index or your private-file keys.
- **SSRF-guarded outbound**: every server-initiated fetch is screened (post-resolution IP
  check, redirect re-validation, metadata IPs denied).
- **Browser-origin safety**: session cookies are HttpOnly, Secure over HTTPS, and
  SameSite=Lax; dashboard mutations are POST-only behind a same-origin CSRF guard. The
  Blossom wire mutations (PUT/DELETE) are CSRF-exempt by design: they never consult
  cookies, every mutation is gated on a per-request BUD-11 signature, and spec-following
  clients need the protocol's own 401 to know to attach auth. A token is additionally
  bound to its audience: one whose `server` tag names none of this instance's own names
  (`service_url`, `allowed_hosts`, this node's `<npub>.fips`, or one of the machine's own
  IP addresses) is refused, so a hostile Blossom server in a member's own server list
  can't replay their signed tokens here. The audience is deliberately computed from this
  instance's identity rather than from the request's `Host` header, which is admitted for
  any IP literal or `.fips` name and so proves nothing about who a token was meant for.
  Upload, mirror and delete tokens must also name the blob in an `x` tag, so one signed for a file can't be spent on another, and `/peer/events` applies the same server and verb checks to peers' node keys.
  Separately, any scriptable blob type is forced to `application/octet-stream` with an
  attachment disposition on the raw wire, so a member's uploaded HTML/JS cannot execute on
  the dashboard origin.
- **Template safety**: every page is auto-escaped; user-controlled markdown is rendered
  with raw HTML disabled under its own strict CSP and a sandboxed iframe.
- **At-rest hardening**: the data directory is created 0700 and secrets 0600.

### What the data directory holds

Beyond blobs and the SQLite stores, three sidecar files matter to this model:

- `session.json` (0600): persisted sign-ins. A bunker entry's `client_secret_hex` is a
  **key-equivalent bearer credential** (it can resume signing without re-approval): treat
  the file as key material, never back it up to untrusted storage. A bunker session whose
  restore keeps failing (its bunker unreachable) is retried across restarts but dropped
  after 7 days, so an abandoned bunker does not leave a live credential behind forever.
  Ending a session (sign-out, a sign-in rejected for non-membership, the owner removing a
  member, or the oldest session dropping at the per-account cap) also sends NIP-46 `logout` so the signer can drop its approval for that client
  key. That is a courtesy, not a guarantee, since the spec forbids a signer relying on it;
  the local credential is deleted either way, which is the part that matters.
- `profiles.json` (0600): a cache of resolved kind:0 profiles (name/picture/NIP-05), so
  avatars survive restarts and relay outages. The contents are public Nostr data, but the
  file records *which* pubkeys this instance has resolved — members and share recipients —
  which is relationship metadata; it lives inside the same trust boundary as the share
  database, which already records recipients.
- `durability.json` / instance prefs: operator runtime settings; no secrets.

## Known limitations

These are real and, where inherent, will not be "fixed" so much as understood.

### Inherent

- **A deleted or edited private file can briefly reappear.** A device reading a lagging
  relay that has your older version but not yet your newer tombstone will show the stale
  file until reconciliation delivers the tombstone. This is propagation lag, not a
  conflict: no ordering scheme can render an event a relay has not yet delivered. The
  deleting device is never affected (its local vault is authoritative and reseeds the
  lagging relays).
- **The drive key requires your signer.** If your signer is gone, the encrypted drive is
  present but cannot be decrypted. hanami deliberately does not seal the drive key at rest,
  because doing so would make the data directory alone sufficient to decrypt your private
  files. This is a recovery consideration, not a data-loss one.
- **Private uploads spool the full ciphertext before the quota check.** Content-addressing
  must read the whole stream to compute its hash, so the definitive quota check happens
  after the spool; an over-quota spool is then deleted. Bounded by the concurrent-upload
  limit.
- **Fresh-disk rollback by a sole hostile peer.** On a brand-new empty vault whose relays
  have also lost the events, a single malicious backup peer could serve a stale state.
  Defeated the moment any one honest peer or any surviving relay copy exists; eliminating
  it entirely would require an external, independently durable anchor.

### Bounded residuals

- **Concurrent peer backups can overshoot the aggregate `peer_backup_total`** by a bounded
  amount (roughly the concurrent-upload limit times the max upload size). Per-member
  quotas are reserved atomically against in-flight uploads on every path, wire included;
  the aggregate peer ceiling is still a committed-only read.
- **A member can hold an ingest slot's worth of memory on an unverified header.** An
  upload's buffer is sized from the declared `Content-Length` before the bytes arrive, so
  a member can declare a large body, send one byte, and hold that much until the request
  times out. Bounded by `max_blob_size`, `max_concurrent_uploads`, and
  `request_timeout_sec`, and it requires a whitelisted key.
- **Unindexed blobs share byte-level metadata.** A blob not yet in your drive has no
  per-owner drive node, so co-owners of identical bytes share its stored MIME/timestamp.
  Adopting a blob into your drive gives it per-owner metadata. (Files in your drive are not
  affected.)

### Availability

- **A malformed bunker response can drop your session.** A badly timed or malformed NIP-46
  response can panic inside the Nostr library's own goroutine, which hanami cannot catch.
  The service is configured to restart cleanly (so it is survivable, not a permanent
  outage), but in-memory sessions are lost, and on a multi-tenant instance a restart drops
  every session. Awaiting an upstream fix; the restart configuration is the current
  mitigation.

## By-design behaviors to understand

- **Public reads are on by default.** With `allow_public_reads` at its default, anyone who
  already knows a blob's 64-character hash can fetch that blob's bytes without signing in.
  This is the Blossom content-addressed model: the hash is the capability, public files are
  plaintext, private files are ciphertext. It does not expose your library, listing, names,
  or folders. Operators who want every read gated can set `allow_public_reads = false`.
- **Share links serve plaintext to non-members.** A share link is a deliberate,
  server-mediated capability that serves a file (decrypted, if private) to someone without
  a session, gated by an unguessable bearer id or a recipient npub, with optional expiry.
  This is intended behavior, not a gap in the session gate.
- **The operator and host are trusted.** Anyone with the data directory and your signer can
  read your private files. Disk theft alone cannot (the drive key never touches disk in a
  form the server can open), but the running operator can.

## Operational requirements

- **Run behind a TLS reverse proxy** that sets a request timeout. hanami bounds header
  slowloris itself and applies a generous whole-request timeout (`request_timeout_sec`,
  default 30 minutes) as a backstop, but tight connection-level timeouts are the proxy's
  job. Request headers are capped at 32 KB, so an oversized auth token can't be used to
  burn CPU on signature verification before the membership check rejects it.
- **Size `max_concurrent_uploads` against the host's RAM.** Each in-flight ingestion
  buffers a whole blob to hash it, so peak memory is roughly
  `max_concurrent_uploads × max_blob_size`. The defaults (8 × 100 MB) assume a host with
  several GB free; on a small VPS, lower the concurrency rather than the blob size.
- Keep the data directory permissions restrictive (hanami hardens them to 0700 on start).
- Set `service_url` and, if fronted by a proxy, `allowed_hosts` and `trusted_proxies`
  correctly. `allowed_hosts` also defines the Blossom token audience, so a federation
  peer that reaches this instance under a name other than `service_url` must be listed
  there.

## Reporting

Report suspected vulnerabilities as described in [SECURITY.md](../SECURITY.md).

# File references — content-addressed metadata for Blossom files

**Status:** Draft (candidate for a Blossom BUD / coordination with [NIP-94 PR #1947](https://github.com/nostr-protocol/nips/pull/1947))
**Kinds:** `30064` (private, encrypted) and `30065` (public) — both **PROVISIONAL**, must be reserved via a `nostr-protocol/nips` PR before release
**Supersedes (in hanami):** the Bloom-era `kind:30000 d="private"` single encrypted list, and folder-embedded filenames for public files

## Abstract

A convention for attaching **application-independent, content-addressed
metadata** — a real filename, MIME type, size, placement, and (for private
files) a decryption key — to files stored on Blossom. It defines **two twin
addressable events**, one per file:

- **`kind:30064` — private.** The blob is an **encrypted** ciphertext,
  content-addressed by `SHA-256(ciphertext)`, and the reference event's metadata
  (including the per-file key) is **NIP-44-encrypted to the author**. Servers and
  relays learn nothing about the plaintext.
- **`kind:30065` — public.** The blob is a normal Blossom blob, content-addressed
  by `SHA-256(bytes)`, and the reference event carries the same metadata as
  **plaintext tags** (queryable, NIP-94-idiomatic). No encryption; no key.

The two are structurally identical apart from privacy: an **addressable event
keyed by the blob hash** (`d = x`) carrying **NIP-94 file metadata**. Private
puts the metadata in NIP-44-encrypted `content`; public puts it in plaintext
tags. A single implementation handles both (fetch → assemble newest-per-`d` minus
NIP-09 deletions → render), and the public sibling is what lets **any** file be
**renamed without belonging to a folder** — the name lives on the file, not in a
folder's member list.

For private files this replaces packing an entire library into one encrypted
`kind:30000` list, which (a) misuses a Follow-set kind, (b) rewrites and
republishes the whole library on every change, and (c) hits **NIP-44's
65,535-byte payload ceiling** as the library grows. One addressable event per
file makes create/update/delete O(1), removes the size ceiling, and reuses the
standard encrypted-file vocabulary that NIP-17 `kind:15` and NIP-94 PR #1947
already define.

## Terminology

- **Plaintext** — the user's original file bytes.
- **Ciphertext** — the plaintext encrypted with a per-file AES-256-GCM key.
- **Blob address** (`x`) — `SHA-256(ciphertext)`, lowercase hex. This is the
  Blossom address the ciphertext is stored under.
- **Reference event** — the Nostr event described here that points at a blob and
  carries its (encrypted) metadata + decryption key.

## The encrypted blob (Blossom side)

- The plaintext is encrypted with **AES-256-GCM**: a fresh random **32-byte
  key** and **12-byte nonce** per file (never reused).
- The stored bytes are the raw ciphertext with the **16-byte GCM tag appended**
  (WebCrypto `subtle.encrypt` layout; interoperable with `crypto/cipher`).
- The ciphertext is uploaded to Blossom as a normal blob (BUD-02), with a
  **generic** content type (`application/octet-stream`) — the server MUST learn
  nothing about the plaintext type.
- Its address is `x = SHA-256(ciphertext)`.

## `kind:30064` — the private reference event

One **addressable (parameterized-replaceable) event per file.**

| Field | Value |
| --- | --- |
| `kind` | `30064` (provisional) |
| `pubkey` | the owner |
| `tags` | `[ ["d", "<x>"] ]` — the blob address, and **the only public tag** |
| `content` | NIP-44 (v2) encryption, to the author's own pubkey, of a **stringified JSON array of tags** (the NIP-51 private-items convention) |

Using `d = x` makes the event address `30064:<pubkey>:<x>` **unique per blob**,
so the relay enforces exactly one reference per ciphertext — dedup for free,
including across the user's devices. No other public tag is emitted.

### Encrypted payload (inside `content`)

After NIP-44 decryption, `content` is a stringified JSON array of tags reusing
the NIP-94 / `kind:15` vocabulary:

```json
[
  ["x", "9f86d0818854...b1a5"],
  ["encryption-algorithm", "aes-gcm"],
  ["decryption-key", "<64 hex chars — the 32-byte AES-256 key>"],
  ["decryption-nonce", "<24 hex chars — the 12-byte GCM nonce>"],
  ["m", "image/png"],
  ["size", "482113"],
  ["name", "vacation.png"],
  ["ox", "2c26b46b68ff...c003"],
  ["dim", "1920x1080"],
  ["alt", "vacation.png"],
  ["server", "https://blossom.example.com"],
  ["server", "https://cdn.other.example"],
  ["folder", "Photos/2026"]
]
```

| Tag | Req. | Meaning |
| --- | --- | --- |
| `x` | ✅ | Blob address = `SHA-256(ciphertext)`. MUST equal the `d` tag. |
| `encryption-algorithm` | ✅ | MUST be `aes-gcm` (per NIP-17 / PR #1947). |
| `decryption-key` | ✅ | The per-file AES-256 key, lowercase **hex**. |
| `decryption-nonce` | ✅ | The 12-byte GCM nonce, lowercase **hex**. |
| `m` | ✅ | The **plaintext** MIME type (NIP-94). |
| `size` | ✅ | Plaintext size in bytes. |
| `name` | ✅ | Original filename. |
| `ox` | ✅ | `SHA-256` of the **plaintext**; lets a client verify the decrypt. (Distinct from `x`, which hashes the ciphertext. In the encrypted `content`, so it does not leak a plaintext fingerprint.) |
| `dim` | images | Pixel dimensions `WxH` — populated for image types. |
| `alt` | ✅ | Accessibility text; defaults to `name`. |
| `server` | ✅ | One or more Blossom servers known to hold the ciphertext. Placement **hints** — content-addressed, so any server holding `x` works. |
| `folder` | ◻︎ | Organizational path (slash-delimited). Private files carry membership here (they are not in public folder events). |

**Encoding note:** key/nonce are **hex** to match NIP-94 PR #1947. (The legacy
Bloom list used base64 for the same bytes; migration re-encodes.)

**Populated vs. reserved.** hanami writes every ✅ tag on every event, plus `dim`
for images — that is the whole "compliant to our own spec" contract: no defined
tag goes unwritten. `blurhash`, `thumb`, and `image` are **reserved** (see Open
items), not emitted, because doing them right needs a dependency or a stored
thumbnail blob and buys little over hanami's on-demand `/thumb`.

## Encryption summary

Two independent layers, both standard:

1. **Blob:** AES-256-GCM, per-file random key + nonce. Servers see ciphertext.
2. **Reference metadata:** NIP-44 v2, encrypted to the author's own pubkey
   (self-encryption). Relays see ciphertext. This is the same mechanism NIP-51
   uses for private list items.

Per PR #1947: encrypted files SHOULD only be published when the event is
protected by access control — here the whole payload (including the key) is
NIP-44-encrypted, so it satisfies that.

## `kind:30065` — the public reference event

The public twin. Same **addressable, `d = x`** shape, but the blob is stored in
the clear and the metadata is **plaintext tags** — no `content` encryption, no
key. This is what carries a file's **name** independently of any folder, so a
file can be renamed whether or not it belongs to one.

| Field | Value |
| --- | --- |
| `kind` | `30065` (provisional) |
| `pubkey` | the owner |
| `tags` | the NIP-94 metadata below, including `["d", "<x>"]` |
| `content` | empty (reserved for a future human caption) |

```json
{
  "kind": 30065,
  "tags": [
    ["d", "9f86d0818854...b1a5"],
    ["x", "9f86d0818854...b1a5"],
    ["name", "diagram.png"],
    ["m", "image/png"],
    ["size", "482113"],
    ["dim", "1920x1080"],
    ["alt", "diagram.png"],
    ["server", "https://blossom.example.com"],
    ["server", "https://cdn.other.example"]
  ],
  "content": ""
}
```

| Tag | Req. | Meaning |
| --- | --- | --- |
| `d` / `x` | ✅ | Blob address = `SHA-256(bytes)`. `d` MUST equal `x`. |
| `name` | ✅ | Filename — the canonical display name for the blob. |
| `m` | ✅ | MIME type (NIP-94). |
| `size` | ✅ | Size in bytes. |
| `dim` | images | Pixel dimensions `WxH` — populated for image types. |
| `alt` | ✅ | Accessibility text; defaults to `name`. |
| `server` | ✅ | One or more Blossom placement hints. |

**No `ox`.** For public blobs there is no transform, so `ox` would equal `x`;
it is omitted rather than written redundantly. **No `folder`.** Public folder
membership stays in the folder events (a file can be in many folders); the
reference event holds file facts only.

### Naming precedence

A file's display name resolves in order:

1. its `kind:30065` `name` (canonical — this is what **rename** writes);
2. the name embedded in a folder's member entry (**legacy fallback**, and what
   other clients may still read);
3. `short(x)` (the truncated hash) when nothing else is known.

Rename therefore never requires a folder: it publishes (replaces) the file's
`kind:30065` event. Folder events keep working as a fallback and are no longer
the place a name must live.

## Operations

- **Create.** Encrypt plaintext → `(key, nonce, ciphertext)`; `x =
  SHA-256(ciphertext)`; upload ciphertext to the chosen Blossom servers; build
  the payload; NIP-44-encrypt it to self; publish the `kind:30064` event with
  `d = x`.
- **Enumerate.** Query `{ kinds:[30064], authors:[pubkey] }`; NIP-44-decrypt each
  `content`. Merge with the legacy list (see Migration).
- **Open.** From a reference, fetch the ciphertext by `x` (local store first,
  then healing across `server` hints and the user's server list), AES-256-GCM
  decrypt with `decryption-key`/`decryption-nonce`, optionally verify `ox`.
- **Update placement.** When the ciphertext is copied to another server,
  **re-publish the same event** (`d = x`) with an added `server` tag — the
  addressable replace keeps it a single reference.
- **Rename.** Set `name` (and `alt`) and re-publish the same event (`d = x`).
  For public files this is the whole rename path; for private files the new
  `name` is re-encrypted into `content`.
- **Delete.** See below.

For **public** files (`kind:30065`) the operations are identical minus
encryption: no per-file key, the blob is uploaded as-is, and the metadata is
written as plaintext tags rather than NIP-44-encrypted `content`. Enumerate with
`{ kinds:[30065], authors:[pubkey] }`; delete with a `kind:5` on
`30065:<pubkey>:<x>`.

## Deletion (NIP-09)

To delete a file:

1. Publish a **`kind:5`** event referencing the addressable coordinate:
   `["a", "30064:<pubkey>:<x>"]` (and `["k", "30064"]`).
2. Delete the ciphertext blob from each Blossom server that holds it (BUD-12
   `DELETE /<x>`).

Order: publish the deletion first so no reference outlives its blob.

## Dedup & addressing

Because `d = x` and the event is addressable, the coordinate
`30064:<pubkey>:<x>` is unique. Consequences:

- The **same blob on N servers is one event** with N `server` hints → one library
  entry showing "N copies". Placement is a field, never separate events.
- Re-referencing the same ciphertext (another device, a re-add) **replaces**
  rather than duplicates.
- Two *different* encryptions of the same plaintext produce different `x` (random
  key) and are therefore distinct files — expected; there is no cross-file dedup
  of independently-encrypted content.

## Migration from the legacy `kind:30000` list

The legacy library is a single `kind:30000 d="private"` event whose NIP-44- or
passphrase-encrypted content is a `{version:1, entries:[…]}` payload. Migration
is **non-destructive** and safe by default:

1. **Dual-read (always on).** A client reads **both** the legacy list **and**
   `kind:30064` events, unioning by `x`. Every existing private file stays
   visible and openable with zero user action — nothing can be stranded.
2. **New writes → `kind:30064` only.**
3. **Opt-in bulk migration.** A "migrate library" action re-publishes each legacy
   entry as a `kind:30064` event (re-encoding key/nonce base64 → hex). It does
   **not** modify or delete the legacy list, so any other reader keeps working.
   Idempotent: entries whose `x` already has a `30064` event are skipped.
4. **Delete handles both formats.** Deleting a file removes it wherever it lives:
   a `kind:5` for a `30064` event, and/or a targeted rewrite of the legacy list
   (the O(n) cost applies only to not-yet-migrated files).
5. **Optional, guarded cleanup.** A separate explicit action empties/deletes the
   legacy `kind:30000` event (`kind:5`) — offered only after migration and only
   when the user confirms nothing else reads the old format.

Dual-write (keeping the legacy list in sync on every change) is **not** done: it
would re-introduce the O(n)-rewrite and 65 KB ceiling this scheme exists to
escape.

## Privacy & security considerations

- **Content is never exposed.** Blobs are AES-256-GCM ciphertext; per-file random
  keys mean the ciphertext (and thus `x`) reveal nothing about content.
- **Public metadata leak (accepted).** With `d = x`, a relay observer can
  enumerate *how many* private files an author has and *their ciphertext hashes*,
  and can probe Blossom servers for them. This is largely a re-exposure of what
  the Blossom server already learns from the authenticated upload
  (`npub ↔ x`). The trade buys relay-enforced dedup. A future keyed-`d`
  variant (`d = HMAC(secret, x)`) could hide the hashes while keeping dedup, but
  requires a stable per-user secret — available in passphrase mode, **not** under
  a NIP-46 bunker — so it is out of scope for v1.
- **Cardinality/timing leak (accepted).** One event per file reveals the file
  count and add times (not content). Padding/decoys could hide this later.
- **Trust boundary.** Decryption may be done server-side (by the user's own
  daemon, for a no-JS UI) or in the browser via WebCrypto. The format supports
  both; browser-side decryption keeps the plaintext and keys off the host and is
  the stronger choice if the daemon is not fully trusted (e.g. multi-tenant).

## Interoperability

- **Encryption vocabulary** (`encryption-algorithm`, `decryption-key`,
  `decryption-nonce`, `x`) matches **NIP-17 `kind:15`** and **NIP-94 PR #1947**,
  so tooling that understands encrypted NIP-94 files understands the payload.
- **File vocabulary** (`m`, `size`, `name`, `ox`, `dim`, `alt`, `folder`) is
  **NIP-94**. hanami deliberately uses `server` placement hints (BUD-03,
  content-addressed) in place of NIP-94's single `url`/`fallback`, since a
  Blossom blob is found by hash across the author's servers, not pinned to one.
- **Blob transport** is **Blossom** (content-addressed by ciphertext hash).
- **Reference privacy** is **NIP-44** self-encryption (the **NIP-51** private-item
  pattern).

The novel part is only the **binding**: an addressable per-file event
(`d = x`) whose NIP-94 metadata is NIP-44-encrypted. That binding is what should
be reserved/standardized.

## Open items

1. **Reserve the kinds.** `30064` and `30065` are provisional; coordinate the
   numbers (and, ideally, the whole convention) with **PR #1947** before shipping.
2. **BUD vs NIP.** Decide the standardization home (leaning: co-locate with the
   encrypted-NIP-94 work; fall back to a Blossom BUD).
3. **`blurhash` (reserved).** A compact image placeholder. Not emitted: needs a
   dependency (or a hand-rolled encoder) and buys little for hanami's
   proxied/cached thumbnails — and nothing for private files, whose viewer
   already holds the key. Revisit if cross-client previews become a goal.
4. **`thumb` / `image` (reserved).** A separate, replicated thumbnail blob
   (encrypted with the same key/nonce for private files, per `kind:15`). Real
   work; hanami's on-demand `/thumb` covers its own UI. Deferred.
5. **Keyed `d`** for passphrase-mode private lists — deferred.
6. **Erasure-coding extension (Blossom-RAID).** The payload is EC-ready: an
   optional `ec` marker plus `shard` tags may describe a Reed-Solomon layout for
   the ciphertext, keyed by the same `x`. Because `x = SHA-256(ciphertext)` is
   invariant under sharding, `d`/dedup are unaffected; only retrieval changes
   (reconstruct *k* shards → ciphertext → verify `sha == x` → decrypt). Encrypt
   **then** code, so the durability layer never sees plaintext or keys. For
   private files the shard manifest lives inline in this (already-encrypted)
   payload; for public files it is a separate replicated manifest blob keyed by
   `x`. Deferred to the RAID spec.

## Example (illustrative)

Ciphertext stored at `x = 9f86…b1a5` on two servers. Reference event:

```jsonc
{
  "kind": 30064,
  "pubkey": "<owner>",
  "tags": [["d", "9f86d0818854...b1a5"]],
  "content": "<NIP-44 v2 ciphertext of:>",
  //  [["x","9f86...b1a5"],["encryption-algorithm","aes-gcm"],
  //   ["decryption-key","<64 hex>"],["decryption-nonce","<24 hex>"],
  //   ["m","image/png"],["size","482113"],["name","vacation.png"],
  //   ["server","https://blossom.example.com"],
  //   ["server","https://cdn.other.example"],["folder","Photos/2026"]]
  "sig": "<owner sig>"
}
```

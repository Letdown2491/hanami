# hanami Encrypted Drive (spec)

Status: implemented in 0.8.0 (behind `drive_enabled`); the default storage model as of
0.9.0, when the gate was removed and a fresh instance auto-initializes an empty drive.
This is a one-way migration, so the schema here is final. See also the Durability
section below (the local event vault added after the first cut).

A hanami drive is a private, encrypted file system: blobs live on Blossom, and a
single encrypted index of nodes (files and folders) lives on Nostr relays. It
draws the good ideas from NIP-FS (one kind, one drive key you unlock once) and
fixes its weaknesses (virtual-folder limits, O(files) folder rename, chunking,
homegrown crypto).

## Goals

- **Private by default.** Relays see only opaque events; they cannot tell a file
  from a folder, a public file from a private one, or read any name, path, or
  structure.
- **Unlock once.** One signer operation per session yields the drive key; every
  index event then decrypts locally with no further signer round-trips.
- **One kind.** Files and folders are the same event kind; type is a content
  field, not a kind and not a cleartext tag.
- **Cheap structure edits.** Renaming or moving a folder is O(1), one event, no
  matter how many files it holds.
- **Sharing-ready.** A later release can share one folder by wrapping its key to a
  recipient, with no schema change and no second migration.

## Threat model

- **Nostr relays** see a set of `kind:30630` replaceable events with random `d`
  identifiers and opaque ciphertext content. No names, paths, types, membership,
  or counts-by-type are exposed. (The number of nodes and their timestamps are
  visible, as with any event set.)
- **Blossom servers** see opaque blobs addressed by hash and their sizes. Private
  blobs are ciphertext; public blobs are plaintext (their whole point). The byte
  host never learns a private blob's plaintext, name, or which drive it belongs
  to. (Blob sizes are visible, same as today.)
- **The hanami daemon** is your own machine; it holds the drive key and plaintext
  transiently to render and to serve. Privacy is from relays / Blossom / the
  network, not from your own daemon.

## Keys

- **Drive key (`DK`)**: a random 32-byte secret. It is the NIP-44 conversation
  key for every node's content. Stored **signer-wrapped only**: `NIP-44-to-self`
  (signer ECDH of you-to-you) as a NIP-78 app-data entry (`kind:30078`,
  `d="hanami/drive-key"`). Unlocking = one `signer.NIP44Decrypt` of that entry;
  after that, all node content is `nip44.Encrypt/Decrypt(json, DK)` **locally**,
  no signer. (0.8.0 already builds the app-data layer, so `DK` just lives there.)
  There is **no passphrase wrap of `DK`.** The old Argon2id passphrase envelope
  existed to avoid many per-file signer decrypts; the unlock-once `DK` design
  removes that need, and a signer is required to sign in and to write anyway. The
  passphrase code (`envelope.go`) survives only as a **legacy read path in the
  migration** (to decrypt an existing passphrase-locked private list so it can be
  re-encrypted under `DK`); it is not part of the new format.
- **Per-file blob key**: a random 32-byte AES-256-GCM key per private file, kept
  in that file node's (DK-encrypted) content. Public files have none.
- **Folder key (`FK`)**: reserved for sharing (post-1.0), a per-folder key that a
  shared subtree is re-encrypted under and wrapped to a recipient. Not used for
  owner-only drives; see Sharing.

## The drive-node event

One event per node. Kind **30630** (parameterized-replaceable). Provisional; to be
reserved via a nostr PR before 1.0. Subsumes the older kinds (see Migration).

```
{
  "kind": 30630,
  "tags": [
    ["d", "<random 16-hex-char node id>"],
    ["client", "hanami"]
  ],
  "content": "<NIP-44 v2 ciphertext of the node JSON, conversation key = DK>",
  ...
}
```

No cleartext type/name/path tags: everything descriptive is inside `content`.

### Node content (decrypted JSON)

Common:
```
{
  "type": "file" | "folder",
  "name": "<display name>",
  "parent": "<parent node id>" | "root",
  "deleted": true | false          // tombstone flag; omitted/false for a live node
}
```

A **file** adds:
```
  "blobHash":  "<sha-256 hex of the stored blob>",
  "size":      <plaintext size, bytes>,
  "mime":      "<MIME type>",
  "public":    true | false,
  "blobKey":   "<base64 AES-256 key>",   // present iff public == false
  "blobNonce": "<base64 12-byte nonce>", // present iff public == false
  "uploadedAt": <unix ms>,
  "servers":   ["https://blossom.example", ...], // placement hints (BUD-03)
  "ox":        "<sha-256 hex of the plaintext>",  // NIP-94 ox; integrity, private-file dedup
  "dim":       "<width>x<height>",       // images/video, optional
  "alt":       "<accessibility text>"    // optional
```

A **folder** adds (all optional):
```
  "color": "<palette token>",
  "emoji": "<single emoji>",
  "sharePolicy": "all" | "none"
```

## Tree, paths, empty folders

- Every node has a stable random **id** (its `d` tag). References are by **id**,
  never by path or name.
- `parent` is the parent folder's id, or `"root"`.
- The virtual path of a node is *derived* by walking `parent` links and joining
  `name`s. Paths never appear on the wire.
- **Empty folders** are ordinary folder nodes with no children referring to them,
  they exist because the node exists (unlike NIP-FS, where folders are purely
  derived and empty ones cannot exist).
- **Membership** is derived: a folder's members are the file nodes whose `parent`
  is that folder's id. No separate member list, so no per-folder size cap.
- **Orphans:** a node whose `parent` id does not resolve to a live folder is shown
  at the root. (This is how folder deletion leaves files in place.)

### Why id references (not paths)

Renaming a folder edits **one** node (`name`); moving a folder edits **one** node
(`parent`). Children reference the folder's id, which never changes, so the whole
subtree follows with a single event. This is O(1), versus NIP-FS (rewrite every
file in the folder) and versus hanami-today (re-address the whole subtree).

## Blobs

- A blob is stored **whole** (never chunked), content-addressed by the SHA-256 of
  the stored bytes. Chunking is rejected: it breaks the whole-blob content
  addressing that dedup, durability, and hash-healing rely on.
- **Private file:** AES-256-GCM over the plaintext with a random 32-byte key and
  12-byte nonce (both base64 in the node content, matching `privblob`, so the drive
  feeds the existing decrypt-and-serve path with no conversion). Stored bytes =
  ciphertext; `blobHash` = SHA-256 of the ciphertext. Server sees ciphertext only.
- **Public file:** the plaintext bytes are stored as-is; `blobHash` = SHA-256 of
  the plaintext; `public: true`, no `blobKey`. Anyone with the hash can fetch it;
  share links serve it directly.

## Library discovery: the drive defines the library

**The drive index is the source of truth for "what files do I have."** The main
library view lists the user's **drive nodes** (30630), decrypted under `DK`, so
every listed item is named, placed in its folder, and correctly public/private.
Blossom `/list` is *not* the discovery mechanism for the library; it is used for
placement and durability (which servers hold a blob), as today.

This is a shift from the pre-drive model, where `/list` discovered blobs and the
Nostr index merely decorated them. Listing from the drive is what makes the view
private by default (relays/servers reveal nothing) and is why an un-migrated drive
reads as **empty** rather than a flat pile of hash-named blobs, crucially, private
ciphertext is never surfaced, because the view lists from the drive, not from
`/list`.

### Unindexed blobs (interop)

A blob can exist on your Blossom server with **no drive node**, e.g. another
Blossom client uploaded it to your server, or your legacy library hasn't been
migrated yet. These are **unindexed**: `/list` blobs whose hash matches no 30630
file node. hanami surfaces them in a separate, clearly-labeled **"Unindexed"**
area (not the main library), where you can name one / add it to your drive. This:

- preserves Blossom interop (externally-uploaded blobs stay discoverable), and
- doubles as the pre-migration reassurance, your existing bytes appear here as
  "not yet imported," so a blank main library never reads as "my data is gone."

Private ciphertext blobs that predate migration also appear here (as opaque tiles)
until migrated; on your own single-user instance that transient exposure is
acceptable and clears the moment you import.

## Durability (the event vault)

Making the drive index the source of truth moves a durability risk onto the relays:
the drive key and every drive node live as Nostr events, and relays are not durable
storage (they prune, go offline, get wiped). hanami keeps blobs durable across
multiple servers and peers with background repair; without the same for the index,
a relay loss would take the folder structure and, worse, every private file's key
with it, and because the drive key is a random secret stored only in its one
app-data event, losing that event alone loses the whole drive. hanami already made
the blobs bulletproof; the index that makes them usable needs the same.

**The vault (`internal/eventvault`)** is a local, durable system-of-record for the
drive-critical events (the app-data key + all app-data, and every 30630 node),
backed by the same SQLite store as the blob index. Rows are keyed by
`(owner, kind, d-tag, source)`, newest-wins on `created_at`, where `source`
separates this instance's own events from backups a peer pushed here.

- **Capture.** Every drive-critical event is written to the vault the moment it is
  signed, before it is sent to relays, so a total relay-publish failure still leaves
  a durable copy.
- **Vault-first reads + reconcile.** Reads for the drive key and the node set are served
  from the vault first, so a render paints from local SQLite instantly and never blocks on
  a slow (or again-down) relay, even right after a restart when the in-memory cache is cold.
  The relays are reconciled behind the paint (single-flighted per session): an event they
  hold newer (a change from another device) is captured into the vault and the view
  refreshed on a later render; an event they lost or lag on is re-broadcast (unchanged
  signature) with a per-event cooldown, so a relay that dropped part or all of the index is
  transparently backfilled. A fresh disk with an empty vault does one blocking relay read on
  the first load, then captures it so every later load is served locally.
- **Peer replication + restore.** The peer-backup pass pushes the index to each peer
  (node-key authed `POST /peer/events`, quota'd, signature-verified) before blobs,
  since the index is tiny and its loss is unrecoverable. On a fresh disk the drive is
  pulled back from peers (`GET /peer/events`, scoped so a peer only gets what it
  pushed), then re-seeds relays. To avoid minting a divergent key that would orphan
  every private file, `ensureDriveKey` refuses to create a new drive key while a
  backup peer might still hold an existing one and hasn't been reached to confirm.
- **Monotonic node timestamps.** Because `created_at` is second-granularity, a
  create+delete of one node in the same second could tie; node writes bump the stamp
  strictly above the node's last known version so a tombstone always wins and a
  re-fetched content event can't resurrect a deleted (private) file.

Threat note: a peer is a trusted, operator-authorized backup target. Newest-wins and
signature verification keep a hostile peer from overwriting a fresher row or forging
an event. The one residual is a rollback on a fresh disk whose relays have also lost
the events (a sole compromised peer serving a stale-but-valid older node); it is
bounded (the drive key never rotates, restore is newest-wins across all peers, relays
reconcile, a rolled-back node is visible and re-editable) and accepted under the
trusted-peer model.

## Operations

- **Create file:** encrypt (if private) and store the blob; publish a file node
  with `parent` = target folder id.
- **Create folder:** publish a folder node (empty). Random id.
- **Rename:** republish the node (same `d`) with a new `name`.
- **Move:** republish the node (same `d`) with a new `parent`. Folders move their
  whole subtree in one event.
- **Delete file:** tombstone-first, republish the node (same `d`) with
  `deleted: true` and a strictly-newer `created_at`, then a best-effort NIP-09
  (`kind:5`) on `30630:<pubkey>:<d>` + Blossom blob delete (refcounted, as today).
  The tombstone is primary because relays do not reliably honor `kind:5`.
- **Delete folder:** delete the folder node; its child files become orphans (shown
  at root, not deleted), matching today's "your files are not deleted." Subfolders
  are deleted recursively.

## Public files and NIP-94

The public/private choice is about the **blob**, not the index. A public file's
blob is fetchable by hash, but its index entry is encrypted like everything else,
so relays never learn that you own a given public hash under a given name in a
given folder. Public *discovery* on Nostr (a `kind:1063` NIP-94 event) is a
separate, explicit, opt-in "publish to Nostr" action per file, never automatic.

## Sharing (post-1.0, no re-migration)

To share a folder `F`:

1. Generate a folder key `FK`.
2. Re-encrypt `F` and its descendant nodes under `FK` instead of `DK`. A node
   carries a small hint of which key encrypts it (a key-id), so a reader tries the
   right key; the owner holds `FK` too (wrapped to self alongside `DK`).
3. Wrap `FK` to the recipient: `NIP-44(FK -> recipient pubkey)`. They fetch the
   subtree, unwrap `FK`, and read it.
4. File blob keys for shared files travel inside those (now FK-encrypted) file
   nodes, so the recipient can decrypt the blobs.

Un-share = rotate `FK`, re-wrap to remaining parties, and re-key the subtree. A
prior recipient keeps whatever they already fetched (state honestly in the UI).
This needs no new kind and no migration: it is a key change on existing 30630
nodes.

## Crypto

- **Index content:** NIP-44 v2, conversation key = `DK` (for owner content) or an
  `FK` (for shared subtrees). Uses go-nostr's `nip44` primitives directly with a
  provided conversation key; the identity signer is used only to wrap/unwrap `DK`
  and the `FK`s.
- **NIP-44 v3 (deferred, not required).** v3 (draft) adds context-rebinding
  protection, binary payloads, signer access-control, and >65 KB plaintexts. None
  of these are needed here: per-node events keep every payload well under the 64 KB
  v2 cap, and blobs use AES-256-GCM directly (binary, uncapped). More importantly,
  v3 signer support is currently Amber-only, and `DK` is wrapped through the user's
  signer, so requiring v3 would break bunker/NIP-07 users, and pinning a one-way
  migration to a low-adoption draft is the risk we are avoiding. Because `DK` is
  just a 32-byte key and node-content encryption is local, adopting v3 later (once
  signer + library support is broad) is a non-breaking internal re-encryption, no
  schema change.
- **Blobs:** AES-256-GCM, random key + nonce, whole-file. No base64-before-encrypt
  (NIP-FS's 33% inflation), no chunking, no homegrown AEAD framing.
- Clients MUST skip nodes they cannot decrypt. When two events share a `d`, the
  highest `created_at` wins (replaceable-event rule).

## Migration (one-way, pre-1.0)

The migration subsumes the Bloom-era library formats:

- `kind:30000` `d="bloom-folder:<path>"`: folders (cleartext).
- `kind:30000` `d="private"`: the Bloom single private-list (passphrase- or
  NIP-44-encrypted; the `envelope.go` path handles a locked list).
- Public blobs: on Blossom `/list`, with their display names carried on the
  folder events.

(An earlier per-file interim, `kind:30064` private and `kind:30065` public
reference events, only ever existed on the developer's own pre-public instances.
It is retired and the migration no longer reads it; see Kind reservation.)

### The main view never reads legacy; the migration tool does

Because the library is **drive-defined** (see Library discovery), the main view
reads **only** 30630 nodes, there is no dual-read union in the view. The **only**
reader of the legacy formats is the migration tool. This is simpler than a
transitional dual-read: one permanent read path (the drive), plus a self-contained
importer.

**First-run / import prompt.** On load, if the drive is empty, hanami does a cheap
**presence check** for legacy events (any 30000 folders or private-list for this
npub?). If found, it shows an **"Import your existing library"** banner into the migration
tool; the un-imported bytes are meanwhile visible under Unindexed, so nothing reads
as lost. (A Bloom user pointing hanami at their npub gets the same import
onboarding.)

### One unified migration tool

There is **one** "Migrate to the encrypted drive" action, not a per-format tool.
It reads the Bloom formats directly, normalizes them into folders + files, and
writes 30630 nodes straight from the source, so nothing depends on the retired
per-file interim.

Steps (idempotent + resumable; opt-in "migrate now" + lazy-on-edit, no forced
signer storm):

1. **Read legacy** (the tool's own read path): folders (30000 `bloom-folder`),
   the private list (30000 `d=private` Bloom list, via the retained `envelope.go`
   path for a passphrase-locked list), and public blobs from `/list` (their names
   from the folder events).
2. **Folders first.** Each legacy folder -> a 30630 folder node with a fresh random
   id; build a `path -> newFolderId` map. **Synthesize implicit folders:** a file
   may name a folder path with no folder event (implicit folders exist today),
   create a node for any such path first so no file is orphaned.
3. **Files.** Each file -> a 30630 file node. `parent` is resolved from the
   **file's own `FolderPath`** (the file is the source of truth for where it lives;
   the legacy folder `x`-tag SHA lists are Bloom-compat baggage that goes away).
   Private: reuse the existing ciphertext blob + per-file key, `public:false`.
   Public: `public:true`, no key; a public blob that had no name-hint event today
   gets its **first** relay event here (see Performance & scale).
4. **Delete legacy, new-before-old.** Only after an item's 30630 node exists, and
   only once the whole migration is **verified complete**, NIP-09 the legacy
   events. Until then legacy stays as an untouched backup, so an interrupted,
   irreversible migration loses nothing (re-run to finish). Cleanup can even be a
   separate explicit "remove old data" step.

Idempotency: re-running migrates only items that lack a 30630 node, so a mid-run
failure (or a fresh instance finishing the job) is safe. This is the **only**
remaining folder/file migration; 30630 is the final schema.

Robustness: a public file is migrated from the **union** of `/list` and its folder
membership (the folder event supplies the name), so a foldered public file whose
signed `/list` momentarily failed is still imported into its folder rather than
stranded (which would leave the folder empty). If **no** server
can be listed at all, the migration refuses rather than run against a partial view.
A **Reset drive** action tombstones every drive node (keeping the drive key,
leaving legacy events and blobs untouched) so a bad or partial import can be redone
from a clean slate.

**Drive-only writes.** New writes go to 30630 only. An older hanami build (or any
non-hanami client) reads the legacy kinds and so will **not see** the drive, and a
new build does not read legacy in its main view. The guidance is simply **upgrade
all your instances**; on a single-user instance this is a non-issue.

## Performance & scale

Decryption is cheap: `DK` is unlocked with **one** signer op per session, then
every node decrypts **locally** (AES-GCM / NIP-44), microseconds each, so even a
10k-node drive decrypts in well under a second. The costs that scale are about
**event count**, not crypto:

- **One relay event per file, public included.** Today an unnamed public file is
  just a Blossom blob with no relay event (discovered via `/list`); in the drive
  every file needs a 30630 node to hold its name, parent, and public flag. So event
  count scales with **total** files, not just private ones, and migrating a
  public-heavy library **creates events for blobs that previously had none**.
- **Per-node signer ops on bulk operations.** Migrating, and recursively deleting a
  subtree, each publish/delete one signed event per node. On a bunker that is a
  round-trip each, so a big bulk migrate is slow and chatty. Mitigate with progress
  UI + chunking; lazy-on-edit spreads the rest out.)
- **Fetch-all load semantics.** The drive node fetch *is* library discovery now
  (Model 2), and resolving paths + a folder's children needs the full node set, so
  a session fetches all 30630 events (background, via the existing
  stale-while-revalidate view cache), no partial/paginated tree load. Comparable to
  today's fetch-all-folders + private-list; fine for personal-scale drives.
- **Unindexed check.** Surfacing unindexed blobs is a set difference (`/list`
  hashes minus drive-node blob hashes), both already fetched, so it adds no relay
  round-trips.

## Kind reservation

Reserve **one** kind, **30630**, via a nostr PR, and document this schema. The
number is a nod to NIP-94 File Metadata (kind 1063) lifted into the
parameterized-replaceable range (30000-39999), since the drive is exactly an
encrypted file-metadata index; it is currently unused.

**30064 (private files) and 30065 (public files) are retired.** They were a
short-lived per-file interim that only ever existed on the developer's own
pre-public instances; no released hanami and no Bloom user published them. hanami
neither writes nor reads them, and the migration ignores them (it imports from the
Bloom `kind:30000` formats). The `kind:30000` folder + private-list events remain
readable by the migration but are never written anew. So the 1.0 stability
contract freezes a **single** drive kind (30630), and hanami stops publishing
anything under 30000/30064/30065.

### 1.0 stability contract

Going public commits hanami to compatibility. 1.0.0 freezes three things so
operators can trust upgrades:

- **The config format** (the TOML field set in `config.example.toml`).
- **The event kinds** hanami publishes: `30630` (the drive node, above) and the
  NIP-78 app-data `kind:30078` `d`-tags (`hanami/drive-key` for the drive key,
  plus the per-user preference/server-name/pinned entries).
- **The data-dir layout**, including `eventvault.db` (the durability
  system-of-record). The full backup set is listed in
  [deploy/PUBLIC-DEPLOYMENT.md](../deploy/PUBLIC-DEPLOYMENT.md).

Only `30630` is reserved via a nostr PR; the pre-drive internal kinds never
shipped publicly.

## Divergence from NIP-FS (kind 34578)

We keep NIP-FS's good ideas (one kind, one drive key unlocked once, per-file blob
key in the encrypted index) and deliberately differ:

- **First-class folder nodes** (not virtual) -> empty folders and folder metadata
  (color/emoji/share-policy) exist.
- **Id-based parent references** -> O(1) folder rename/move (NIP-FS is O(files)).
- **Whole blobs, standard crypto** -> no chunking, no base64 inflation, no bespoke
  AEAD; plain NIP-44 v2 + AES-256-GCM, preserving content-addressed dedup and
  durability.
- **Type in encrypted content**, not a cleartext `t` tag -> relays cannot even
  distinguish files from folders.

We do not adopt or interoperate with kind 34578; this is hanami's own schema.

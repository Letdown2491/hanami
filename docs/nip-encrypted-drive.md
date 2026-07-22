# NIP-XX: Encrypted Drive

`draft` `optional`

> Status: **draft.** This describes the target format. hanami is the reference
> implementation and is converging on it; see the notes on the private-blob
> encryption below, where the current code still differs.

## Abstract

A single addressable event kind for a private-by-default file/folder tree (a
"drive"). Files and folders are the same kind of event; a node's type, name,
parent, and any per-file blob keys live inside NIP-44-encrypted content, so relays
and storage servers only ever see ciphertext and never learn the folder structure.
File bytes are stored as content-addressed blobs on [Blossom](https://github.com/hzrd149/blossom)
servers.

## Motivation

Apps that store files on Blossom servers need an index: names, folders, which blob
is which, and per-file encryption keys. Keeping that index in plaintext events
leaks the whole layout. This NIP puts the index in one encrypted event kind so the
tree stays private while still living on ordinary relays.

## The drive key (DK)

A drive is unlocked by one 32-byte random key, the **DK**. The DK is used directly
as a [NIP-44](https://github.com/nostr-protocol/nips/blob/master/44.md) v2
conversation key to encrypt every node.

The DK is stored for the owner as a [NIP-78](https://github.com/nostr-protocol/nips/blob/master/78.md)
app-data event (`kind:30078`) with a `d` tag of `"<app>/drive-key"`, whose content
is a small JSON object `{"k":"<hex DK>"}`, NIP-44-encrypted to the owner's own
pubkey. So the DK never leaves the owner's control, and a signed-in client fetches
and unlocks it once per session.

## The node event

Kind **`30630` ("Drive Node")** is an addressable event; each one is a single file
or folder in an encrypted drive.

```jsonc
{
  "kind": 30630,
  "tags": [
    ["d", "<node id>"],      // random 8-byte hex; also how children point to a parent
    ["client", "<app name>"]
  ],
  "content": "<NIP-44(DK, node_json)>"
}
```

The **decrypted** `content` is a JSON object:

```jsonc
{
  "type": "file",             // or "folder"
  "name": "photo.jpg",
  "parent": "<parent node id>", // "root" for the top level
  "deleted": false,

  // files only:
  "blob": "<sha256 of the stored bytes>",
  "size": 12345,
  "mime": "image/jpeg",
  "servers": ["https://blossom.example"],

  // private files only:
  "key": "<base64 32-byte AES key>"
}
```

Notes:

- **Parents are ids, not paths.** Moving a folder is one re-publish (change
  `parent`); nothing else moves. Renaming or moving a folder is therefore O(1),
  not an O(N) rewrite of every file beneath it.
- **Public files**: omit `key`; `blob` is the sha256 of the plaintext bytes, as
  usual for Blossom.
- **Private files**: the stored blob is the ciphertext, and its `key` is here in
  the node. See *Large files* for the encryption format.
- **Folders** may carry optional display fields (e.g. `color`, `emoji`).
- File bytes are stored and retrieved as content-addressed blobs per BUD-01
  (GET/HEAD) and BUD-02 (upload/list/delete); the `servers` field follows BUD-03
  semantics. The Blossom server stays oblivious: it only ever sees an opaque blob.

## Large files (private blob encryption)

A private file's blob is **not** encrypted as one monolithic AEAD. It is encrypted
as a sequence of fixed-size **segments**, each authenticated on its own, so a client
encrypts and decrypts one segment at a time with **bounded memory** (no full-file
buffering, no OOM) regardless of file size. The result is still **one blob with one
sha256**, so content-addressing, dedup, and hash-healing are unaffected. This is
*encryption* segmentation, not *storage* chunking: there is exactly one blob and no
chunk references in the event.

The construction is a STREAM-style segmented AEAD (the same shape
[age](https://age-encryption.org/v1) uses):

- **Segment size:** 65536 bytes (64 KiB) of plaintext per segment. Every segment
  but the last is exactly this size; the last may be shorter (including empty).
- **Cipher:** AES-256-GCM under the file's 32-byte `key`.
- **Per-segment nonce (12 bytes):** an 11-byte big-endian segment counter starting
  at `0`, followed by a 1-byte flag: `0x00` for every segment except the last,
  `0x01` for the last.
- **Segment output:** `AES-256-GCM-Seal(key, nonce, plaintext_segment)` →
  `ciphertext ‖ 16-byte tag`. The stored blob is the concatenation of all segment
  outputs, and its sha256 is the `blob` value.

Why the counter and last-flag:

- The **counter** ties each segment to its position, so a reordered or swapped
  segment fails its tag.
- The **last-flag** marks the final segment, so a truncated tail is detected: the
  decryptor never reaches a `0x01` segment and errors, instead of silently
  returning a short file.

Decrypting reads `65536 + 16` bytes per segment (the last is shorter), opens each
with the derived nonce, and stops at the `0x01` segment.

A file that fits in one segment is just the `N = 1` case (a single `0x01` segment),
so small and large files use the exact same format, with no special case. No nonce
is stored: the segment nonces are derived from the counter, and the per-file `key`
is fresh random 32 bytes, so no `(key, nonce)` pair is ever reused.

## Deletes

Because relays don't always honor
[NIP-09](https://github.com/nostr-protocol/nips/blob/master/09.md), a delete is a
**tombstone**: re-publish the node with `"deleted": true` and a strictly newer
`created_at`. Clients treat a tombstoned node as gone. A NIP-09 `kind:5` MAY also
be sent as a best-effort cleanup.

## Client behavior

- On load, fetch the owner's `kind:30630` events, decrypt each with the DK, and
  assemble the tree by `parent`.
- Newest `created_at` wins per `d` (addressable-event replacement).
- A node that fails to decrypt belongs to another owner or another drive; ignore it.

## Reserved kinds

| kind | description |
|------|-------------|
| `30630` | Drive Node |

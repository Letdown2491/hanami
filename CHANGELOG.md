# Changelog

All notable changes to hanami are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project aims to
follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html) once it tags a
first release. Until then everything lives under **Unreleased**.

## [Unreleased]

### Added
- **Multi-member support**: multiple whitelisted npubs can sign in, each with an
  isolated space (own files, lists, settings; identical uploads are not deduped
  across members). Owner admin section to add/remove members, set per-member
  storage quotas, and remove with keep-or-purge of their files. Isolation is
  real: refcounted deletion so removing a shared blob never affects another
  member's copy, per-member enumeration, and `/list` scoped to the caller.
- **Upload concurrency cap** (`max_concurrent_uploads`, default 8): bounds
  simultaneous in-flight blob ingestions so peak memory stays roughly
  `max_concurrent_uploads * max_blob_size` instead of unbounded.

### Changed
- **Blob index moved from JSON to SQLite** (pure-Go `modernc.org/sqlite`, so the
  single static binary is preserved). Blob bytes still live on the filesystem;
  only the ownership index moves, making listing and per-member usage indexed
  queries that scale to many thousands of blobs instead of an O(n) whole-file
  rewrite per change. An existing `index.json` is imported automatically on first
  start and kept as `index.json.migrated`.

- **Built-in Blossom server** (`khatru/blossom`) over a content-addressed
  filesystem store, gated to a trusted npub allowlist, BUD-01/02/04
  (get / upload / list / delete / mirror) with BUD-11 (kind:24242) auth.
- **Keyless sign-in**: NIP-07 browser extension (Alby, nos2x, …) with full
  parity to a NIP-46 bunker; the daemon never holds your key. Any whitelisted
  member can sign in; `owner_npub` is the admin.
- **Cross-server library**: your blobs across every server in your kind:10063
  list, deduped by hash, each showing where it lives, corrected with
  HEAD-verified placement.
- **Folders** (NIP-51 `bloom-folder:` lists): create, rename, move, and delete
  (recursive, NIP-09), with drill-down navigation and a folder-tree move picker
  (single-file and batch, with member counts and an inline "New folder").
- **Private files**: encrypted on your device before upload (the server only
  ever stores ciphertext); passphrase- or NIP-44-unlock, decrypt-and-serve with
  Range support for media seeking, healing across servers by hash.
- **File metadata twins**: kind:30064 (private, encrypted) and kind:30065
  (public, plaintext) addressable events carrying NIP-94 vocabulary; rename any
  file (foldered or loose) as a metadata edit, never a re-upload.
- **Bulk actions**: multi-select with batch delete, copy-to-servers, move, and
  zip download, all zero-JS (helm `h-include`).
- **Durability**: a configurable redundancy target, a distribution meter and
  severity-led "N at risk of loss" status, and a HEAD-verified check-&-repair
  scrub that adds copies to under-replicated files.
- **Inline preview**: images (proxied, resized thumbnails), and text / Markdown
  / code rendered with an owned CommonMark-subset renderer (no goldmark
  dependency); private text preview decrypts on demand.
- **Context-aware empty states** with an ensō brush mark and the right call to
  action per view (first-run, folder, private, kind, server, search).
- **Public-deployment hardening**: CSRF (same-origin), anti-DNS-rebinding host
  allowlist, strict CSP (no inline script), SSRF dial-time IP guard, content
  re-hashing on remote fetch, path-traversal and decode-bomb guards, cookie
  sessions, and `trusted_proxies` / `allowed_hosts` config. See
  [deploy/PUBLIC-DEPLOYMENT.md](deploy/PUBLIC-DEPLOYMENT.md).
- Docker image and `docker compose` setup; example Caddyfile and systemd unit.

### Changed
- Sumi-e visual identity throughout: parchment/ink ground, a single cinnabar
  seal, serif + mono, light/dark theme-aware.
- Every action self-refreshes the grid and the sidebar/seal-line counts in place
  (out-of-band swaps), no full-page reloads.
- Kinds count globally across all folders and servers, not just the current view.
- Durability status reframed from an abstract "% protected" to a distribution
  meter plus a severity-led "N at risk of loss", in both the seal line and the
  panel.
- File cards: unnamed files show a muted monospace hash id (not a title), and
  the copy count is a compact colour-coded indicator (health by colour).
- Sign-in shows a live connecting state for both the bunker handshake and NIP-07
  signing.
- File-kind classification falls back to the filename extension when a blob's
  MIME is missing or the generic `application/octet-stream`, so a hash-named
  image or video is never miscategorised as "Other".

### Fixed
- Files no longer classify as "Other" (losing their thumbnail and in-app
  preview) after a durability check & repair. A repair could store a local copy
  without a content-type; the type is now sniffed from the bytes on repair,
  carried from kind:30065 metadata, and never downgraded to empty. A one-time
  startup backfill heals blobs stored before the fix.
- Move-to-folder no longer redirects to a bare partial fragment; a moved file no
  longer appears in both its folder and the root list.

### Security
- Private uploads keep `application/octet-stream` on the wire so the server
  learns nothing about the plaintext type.
- Argon2id-hardened passphrase envelopes; NIP-44 v2 verified against the
  official reference vectors, and private-blob / envelope decryption verified
  against WebCrypto golden vectors, so on-wire formats stay byte-compatible.

[Unreleased]: https://github.com/Letdown2491/hanami/commits/main

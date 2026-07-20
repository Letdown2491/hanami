# hanami 0.8.0: App-specific data (NIP-78) + the Encrypted Drive

Status: planned, not started. Decided 2026-07-19. It's the last feature train
before the 0.9.0 freeze, so it carries two independent bodies of work: the NIP-78
app-data layer (below) and the Encrypted Drive migration (next section, a pre-1.0
correctness + privacy fix).

## The Encrypted Drive (unifies kinds 30000/30064/30065 -> one encrypted kind)

**Full schema: `docs/drive.md`.** This section is the plan; that doc is the spec.

**Why it's pre-1.0 and non-negotiable.** Folders currently publish as `kind:30000`,
which is NIP-51 **Follow sets** (members are `p`-tag pubkeys); hanami puts `x`-tag
blob SHAs there, so to any other client they read as malformed follow sets, spec
abuse that becomes ecosystem-visible the moment we go public and gets frozen by the
1.0 stability contract. Fixing this is the trigger; doing it right is the goal.

**The decision (why unified, not just a folder kind swap).** Once folders are
encrypted-by-default (they should be: public folder metadata leaks your whole
organization to relays for zero benefit), the *kind* stops carrying meaning, a
relay sees opaque events regardless of type. So the type belongs in encrypted
content, not in three separate kinds. We therefore collapse 30064 (private files),
30065 (public files), and the folder kind into **one encrypted drive-node kind
(30630)**: one event per node (file or folder), `d` = opaque random id, content
NIP-44-encrypted under a **drive key `DK`** that's unlocked once per session (the
NIP-FS "one drive key" idea; `DK` lives in the app-data layer this release builds).

**Key properties (see docs/drive.md for the full schema):**
- **Drive-defined library (Model 2).** The library view lists the user's drive
  nodes (named, foldered, private-aware); Blossom `/list` is placement/durability,
  not discovery. So an un-migrated drive reads as **empty**, and private ciphertext
  never surfaces (the view lists from the drive, not `/list`).
- **Unindexed view.** `/list` blobs with no drive node (interop uploads, or
  not-yet-migrated bytes) show in a separate "Unindexed" area, preserving Blossom
  interop and reassuring during migration that bytes aren't lost. It's a cheap set
  difference, no extra relay round-trips.
- Id-based `parent` references -> **O(1)** folder rename/move (no per-file rewrite).
- First-class folder nodes -> empty folders + folder metadata (color/emoji/share
  policy) have a home.
- Whole-blob AES-256-GCM (no chunking) -> preserves content-addressed dedup +
  durability. Public files keep a plaintext blob but a **private index entry**.
- Sharing (post-1.0) = re-key a subtree under a folder key wrapped to a recipient;
  **no new kind, no second migration** (there is no separate drive/share kind).
- Crypto: NIP-44 v2 now (universal signer support); NIP-44 v3 deferred (Amber-only,
  draft; a non-breaking future upgrade since node content is encrypted locally).

**Migration (one-way):** the main view never reads legacy, the **migration tool is
the sole legacy reader**. On first run with an empty drive, a cheap legacy presence
check drives an "Import your existing library" prompt. The tool reads every legacy
format (30000 folders, 30000 `d=private` Bloom list, 30064, 30065, `/list` public
blobs), writes 30630 nodes under `DK`, and deletes legacy **only after the
migration is verified complete** (until then legacy is an untouched backup;
idempotent + resumable). New writes are 30630-only. Reserve the single kind 30630
via the nostr PR (ties to 0.9.0's stability contract); 30000/30064/30065 retire.

**Sequence within 0.8.0:** build the drive (spec -> DK/app-data key storage ->
node schema + tree -> **drive-only read path + unindexed view** -> write path ->
migration tool) first, since it's the pre-1.0 correctness+privacy fix; then the
rest of the app-data features below. `DK` storage rides the app-data layer, so the
two workstreams reinforce each other.

## Goal & principles

Move per-user state from device-local cookies to your npub, so settings, pins,
and folder styling follow you across devices and across hanami instances.
Uniformly encrypted (NIP-44-to-self). Never block a render on a relay or the
signer (the FetchFileEvents lesson): render from a local cache, reconcile in the
background. Operator/instance config stays in `config.toml` and is out of scope.

## The app-data layer (the real engineering)

New package `internal/appdata`, generalizing `internal/servernames` into a
namespaced, replaceable, encrypted document store.

Event model:

- Kind `30078` (NIP-78), one event per concern via distinct `d` tags:
  `hanami/prefs`, `hanami/server-names`, `hanami/pins`, `hanami/drive-key`,
  `hanami/migrated`. (Folder color/emoji do NOT get an app-data namespace, they
  live inside the drive folder node, see the Encrypted Drive section.)
- `hanami/migrated` = migration-complete marker (`{completedAt, itemCount}`), so
  "have I migrated?" is a durable fact that follows the npub instead of being
  re-inferred each render by diffing the drive against the legacy library (a flaky,
  partial-fetch-prone read). When set, the Bloom Migration page shows "Migrated on
  <date>", drops the default import action (an explicit re-scan for stragglers
  stays), and lets the nav item auto-hide without a per-render drive fetch. Set via
  an explicit "Mark as migrated" button shown when the drive verifies 0 pending and
  no marker exists (one deliberate signed write, no signer prompt on a GET render).
  A prior fix already makes re-runs safe regardless (the node cache keeps its
  last-good set on a shrinking/partial fetch, so a re-run can't republish duplicates
  off a bad read); this marker is the robustness + UX layer on top.
- Content = NIP-44-to-self ciphertext of a JSON payload. Each feature owns its
  payload struct; the layer treats it as opaque JSON.

API shape:

```go
const Kind = 30078
const (
    NSPrefs = "hanami/prefs"; NSServerNames = "hanami/server-names"
    NSPins  = "hanami/pins";  NSDriveKey    = "hanami/drive-key"
    NSMigrated = "hanami/migrated"
)
type EncryptFunc func(plaintext string) (string, error)  // sess.Signer.NIP44Encrypt(self)
type DecryptFunc func(ciphertext string) (string, error) // sess.Signer.NIP44Decrypt(self)

func Event(ns string, enc EncryptFunc, payload any) (nostr.Event, error) // marshal -> encrypt -> replaceable event
func Parse(ev *nostr.Event, dec DecryptFunc, out any) error              // decrypt -> unmarshal
```

Crypto wires straight to the existing signer (`sess.Signer.NIP44Encrypt/Decrypt`
with `peer = sess.Pubkey`), the same pattern `privatelist.DecryptFunc` already
uses.

### Caching / hydration (three tiers)

1. **Cookie** keeps the decrypted prefs doc, so per-render reads stay cookie-only
   (zero decrypt, zero relay), matching today's cost.
2. **Per-session cache** holds the decrypted docs (pins, drive key) + the drive tree.
3. **Nostr** is the source of truth, hydrated in the background at session start.

Flow:

- **Load:** render immediately from cookie/defaults. In the existing background
  metadata goroutine (`dashboard.go:339`), fetch all app-data in one filter
  (`kinds=[30078], authors=[self], #d=[the four]`), decrypt the <=4 events off the
  render path, populate the session cache, write-through prefs to the cookie.
- **Write:** update cookie + session cache instantly, then `d.publish` the
  replaceable event. On relay failure the local value still holds.
- **Precedence:** nostr wins on hydrate; a local edit updates both. Offline ->
  cookie/session values persist.

**Tradeoff, stated up front:** the current `servernames.go` deliberately kept
names public to avoid a per-render decrypt. Encrypting everything reintroduces a
signer decrypt, but only once per session on the backgrounded hydrate, never per
render (cookie/session cache absorb it). With <=4 namespaces that is <=4 decrypts
per session. For a bunker that is a few background round-trips; acceptable.

## Phase 1: layer + Tier-1 migration + server-names encryption + migration marker

1. `internal/appdata`: Kind, namespaces, `Event`/`Parse`, crypto func types. Unit
   tests with a fake crypto (round-trip).
2. Crypto adapters from session; add the per-session app-data cache + hydrate
   goroutine alongside `fetchServerNames`.
3. **Prefs -> app-data:** `type Prefs` mirrors the current `uiPrefs` (View, Sort,
   Dir, GridThumbs, ListThumbs, StripMeta, ResizeMax, Wallpaper, ShareMode,
   ShareExp) with JSON tags. `readPrefs` reads cookie first; hydrate reconciles
   from `hanami/prefs`. `writePrefs` writes cookie and publishes. Cookie stays as
   the local cache (not removed).
4. **Sidebar collapse state:** fold into the prefs doc (`Collapsed []string`). Keep
   the cookie authoritative for the instant client-side toggle (it is non-HttpOnly,
   written by enhance.js), publish on change. Small wrinkle, flagged.
5. **Server-names -> encrypted:** move the url->name map into encrypted JSON
   content. `Parse` detects format: legacy (plaintext `["server",...]` tags, no
   content) vs new (encrypted content). Same replaceable coordinate, so
   republish-on-edit silently migrates; optionally a one-time re-publish on hydrate
   when legacy is detected. Verify no signer-less context renders server names
   (nil-safe fallback to hostnames already covers it).
6. Tests: prefs round-trip, cookie<->nostr reconcile precedence, server-names
   dual-format parse, nil-pool hydrate yields empty and never errors.

## Phase 2: Pinned favorites (`hanami/pins`)

Wires into the LIBRARY -> Pinned sidebar slot reserved by 0.7.0.

- Payload: ordered `[]Pin{Kind string /* file|folder */; ID string /* drive node
  id */}`. Files + folders. In the drive era a pin references a **stable node id**
  (the `d` of a 30630 node), which never changes on rename or move, so a pin
  follows its target with no re-keying (a real simplification over path-based ids).
- UI: pin/unpin in the file and folder overflow menus (toggle); the "Pinned" row
  appears in the LIBRARY zone. New `/app/pin` POST toggles the doc, republishes,
  swaps the section.
- Graceful degrade: a pinned file whose bytes are not reachable on this instance
  renders as an "unavailable" tile; a pin whose node id no longer resolves is
  pruned on render.
- Tests: toggle, prune-missing, survives a rename/move (id stable).

## Folder color / emoji (delivered with the Encrypted Drive, not a separate phase)

Folder color/emoji are **fields on the drive folder node** (`color`, `emoji` in
the 30630 folder content), not a separate `hanami/folder-meta` app-data doc. This
is strictly better: they are encrypted with the folder, they follow the folder's
stable id automatically (no re-keying), and there is one source of truth.

- UI: folder overflow menu -> "Customize" modal (emoji input + preset grid, ~6
  color swatches + none). Folder tiles + sidebar rows render the emoji in place of
  the default glyph, tinted by color. Editing republishes that one folder node.
- Validation (security): sanitize emoji to a single grapheme with a byte cap;
  validate color against a fixed server-side palette and render it as a CSS class,
  not a raw value, so there is no style injection.
- Tests: set/clear, reject off-palette color, emoji sanitization.

## Cross-cutting concerns

**Stable ids remove the re-keying problem.** Because drive nodes have stable
random ids (rename/move edits one node's `name`/`parent`, never the id), pins and
folder styling reference ids that do not change, so there is no "re-key on
rename/move" work as there would be with path-based references. This is a
deliberate benefit of the id-based drive schema.

**Migration / back-compat.** Prefs: cookie persists; first hydrate seeds from
nostr if present, else nostr is seeded from the cookie on next write. No data
loss, no breaking event changes. Server-names: dual-format parse +
republish-on-write. The drive migration is covered in the Encrypted Drive section
(and docs/drive.md).

**Security / limits.** Bound every doc and node (pins count, per-node name/emoji
lengths, child-count sanity) the way `servernames` bounds `maxName`, so a hostile
signer cannot bloat events. Encrypted content is the whole privacy win: relays no
longer see your prefs, pinned ids, or any file/folder name, path, or structure.

**Multi-device races.** Replaceable event, last-writer-wins, same as server-names
today. Acceptable; note it, do not over-engineer.

## Docs & release

- `appVersion` -> `0.8.0`.
- CHANGELOG 0.8.0: Added (Encrypted Drive: private-by-default files & folders,
  one-tap migration; settings/pins follow your npub; pinned favorites; folder
  color/emoji), Changed (files & folders unified under one encrypted kind 30630;
  server-names now encrypted), Removed (kinds 30000/30064/30065).
- Help: rewrite "Files & folders" for the drive (private by default, migration),
  add pinning + folder customize; note settings follow your account. README + the
  private-files description updated to the drive model.
- Reserve kind 30630 via a nostr PR; publish docs/drive.md as the schema reference.
- Four-lens review + deploy, same as prior releases. Given a one-way migration,
  weight the review toward the drive: the migration tool's legacy-read completeness
  (every legacy format captured, nothing stranded), migration idempotency, and
  crypto correctness.

## Risks

1. **One-way migration.** Irreversible per event; the migration tool's legacy read
   must capture every format, migration must be idempotent + resumable, and legacy
   is deleted only after the migration is verified complete (untouched backup until
   then). Highest-risk item; test hardest.
2. Signer decrypt latency: `DK` unlock is one signer op per session, then all node
   + app-data decrypts are local. Bunker users pay one round-trip on load, mitigated
   by backgrounding + the stale-while-revalidate view cache; first paint falls back
   to cached/last-good and fills in.
3. Signer-less / read-only contexts cannot unlock `DK`, so the drive is unreadable
   without a signer (same as private files today). Verify graceful empty/degraded
   rendering, never an error.

## Build order

1. **app-data layer core** (encrypted store + hydrate + tests): the drive's `DK`
   rides this, so it comes first.
2. **Encrypted Drive** (docs/drive.md). Done: node schema + tree, `DK`
   create/unlock, fetch+assemble (`loadDriveTree`), scoping helpers.
   **Read-path seam (decided):** do NOT rewrite `serveLibrary` (it's deeply coupled
   across folders/kinds/private-view/server-view/search/sort/per-item build).
   Instead adapt at the **data layer**: a pure `drive.Tree -> ([]folders.Folder,
   privatelist.PrivateList, nameMap)` converter feeds the *existing*
   hydrate/`cachedView` output, so all of `serveLibrary`'s rendering works unchanged,
   just sourced from the drive. Mapping: folder node -> `folders.Folder`
   (Path=derived, Name, SHAs=child file blobHashes, Identifier=node id); private
   file node -> `privatelist.PrivateEntry` (+ Encryption from blobKey/blobNonce);
   public file node -> name/folder for its `/list` item. Then: **unindexed view**
   (`/list` blobs with no node), the **write path** (create/rename/move/delete as
   node ops), folder color/emoji fields. Finally the **one unified Bloom-to-drive
   migration tool** (sole legacy reader; reads 30000/30064/30065 + `/list`, writes
   30630) that is **non-destructive** (the original Bloom events are left intact,
   so it is re-runnable) and lives on its own `drive_enabled`-gated **Bloom
   Migration** Settings page (moved out of Settings -> Storage). The first-run
   import prompt was dropped: the config gate is the opt-in. Tests: adapter
   mapping, migration idempotency, crypto round-trip,
   folder-first ordering + implicit-folder synthesis, unindexed set-difference.
3. **Remaining app-data features:** prefs migration + sidebar-fold-in, server-names
   encryption, pinned favorites (stable-id references).
4. Docs + version + four-lens review + deploy.

## Out of scope

- Recently-viewed (cut: sort-by-recent already covers it, and a relay write per
  file open is too chatty).
- **Folder sharing** (handing an encrypted folder to another npub): the drive
  schema is designed for it (re-key a subtree under a folder key wrapped to a
  recipient, no new kind, no re-migration), but the sharing UX + file-key delivery
  is post-1.0. 0.8.0 ships owner-only encrypted drives.
- Instance/operator config (durability target, scrub interval, quotas, whitelist,
  owner, listen addr, restrict_servers_to_public, peers, instance key): stays in
  `config.toml` + data dir, per-instance not per-identity.

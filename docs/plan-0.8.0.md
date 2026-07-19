# hanami 0.8.0: App-specific data (NIP-78) + folder event-kind migration

Status: planned, not started. Decided 2026-07-19. It's the last feature train
before the 0.9.0 freeze, so it carries two independent bodies of work: the NIP-78
app-data layer (below) and the folder event-kind migration (next section, a
pre-1.0 correctness fix).

## Folder event-kind migration (kind:30000 -> kind:30066)

**Why it's pre-1.0 and non-negotiable.** Folders currently publish as `kind:30000`
(`FolderKind`), which is NIP-51 **Follow sets** (members are `p` tags = pubkeys of
people you follow). hanami's folders instead carry `d="bloom-folder:<path>"` and
`x` tags holding **blob SHAs**, so to any other nostr client they read as malformed
follow sets. That's spec-abuse: ecosystem-visible the moment hanami goes public,
and frozen by the 1.0 stability contract (fixing the kind after 1.0 = a breaking
migration). Private files hit the identical problem and were already moved off
kind:30000 to provisional per-file kinds 30064/30065 for exactly this reason.

**The fix.** New provisional kind **30066** (next after 30064 private / 30065
public) for folder structure. Same content shape (d=`bloom-folder:<path>`, `x`-tag
SHA members, name hints, folder path, share policy, visibility), correct kind.

**Migration playbook (reuse the private-files one):** dual-read (old kind:30000
folders + new 30066), new writes use 30066, opt-in or automatic migrate,
delete-both-formats (publish-new-before-delete-old). Surface: `internal/folders/
{folders,write,fetch}.go` plus the dashboard callers (newfolder, movefolder,
mergefolder, migrate, thumb, privateupload, folderops).

**Design constraints:**
- **Reserve 30066 upstream** via the nostr PR alongside 30064/30065 (ties into
  0.9.0's 1.0 stability contract).
- **Forward-compatible with drive-key.** Design the 30066 folder event so a folder
  can later gain an encrypted (drive-key) variant without a *second* migration.
  Drive-key encrypted drives ([[nip-fs-drivekey-idea]]) therefore take the NEXT
  kind, **30067**, not 30066.
- **Membership shape (open):** keep members as `x`-tag SHAs (recommended for now,
  simplest, and empty folders + ordering need the event regardless), vs. deriving
  membership from the per-file 30064/30065 events (bigger change, defer).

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
  `hanami/prefs`, `hanami/server-names`, `hanami/pins`, `hanami/folder-meta`.
- Content = NIP-44-to-self ciphertext of a JSON payload. Each feature owns its
  payload struct; the layer treats it as opaque JSON.

API shape:

```go
const Kind = 30078
const (
    NSPrefs = "hanami/prefs"; NSServerNames = "hanami/server-names"
    NSPins  = "hanami/pins";  NSFolderMeta  = "hanami/folder-meta"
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
2. **Per-session cache** holds the decrypted docs for pins/folder-meta.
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

## Phase 1: layer + Tier-1 migration + server-names encryption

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

- Payload: ordered `[]Pin{Kind string /* file|folder */; ID string /* sha |
  folder-id */}`. Files + folders.
- UI: pin/unpin in the file and folder overflow menus (toggle); the "Pinned" row
  appears in the LIBRARY zone. New `/app/pin` POST toggles the doc, republishes,
  swaps the section.
- Graceful degrade: a pinned file whose bytes are not reachable on this instance
  renders as an "unavailable" tile; a pinned folder that no longer exists is pruned
  on render.
- Re-key on rename/move (see cross-cutting).
- Tests: toggle, prune-missing, re-key across a nested move.

## Phase 3: Folder color / emoji (`hanami/folder-meta`)

Gives the 0.7.0 FOLDERS rows their color/emoji.

- Payload: `map[folderID]FolderStyle{ Emoji string; Color string }`.
- UI: folder overflow menu -> "Customize" modal: emoji input + preset grid, plus
  ~6 color swatches + none. Folder tiles + sidebar rows render the emoji in place
  of the default glyph, tinted by color.
- Validation (security): sanitize emoji to a single grapheme with a byte cap;
  validate color against a fixed server-side palette and render it as a CSS class,
  not a raw value, so there is no style injection.
- Re-key on rename/move (see cross-cutting).
- Tests: set/clear, reject off-palette color, emoji sanitization, re-key across a
  move.

## Cross-cutting concerns

**Re-keying (the subtlest part).** One centralized helper
`appdata.RepathFolder(oldID, newID)` updates both pins and folder-meta, called
from all three folder-mutation flows (rename, move, merge). For a subtree move it
must re-key every descendant folder id, not just the top, mirroring how members
are repathed today in `movefolder.go`/`mergefolder.go`. Prune-on-render is the
safety net if a re-key is ever missed.

**Migration / back-compat.** Prefs: cookie persists; first hydrate seeds from
nostr if present, else nostr is seeded from the cookie on next write. No data
loss, no breaking event changes. Server-names: dual-format parse +
republish-on-write.

**Security / limits.** Bound every doc (pins count, folder-meta entries,
name/emoji lengths) the way `servernames` bounds `maxName`, so a hostile signer
cannot bloat events. Encrypted content is the whole privacy win: relays no longer
see your prefs, pinned shas, or folder names.

**Multi-device races.** Replaceable event, last-writer-wins, same as server-names
today. Acceptable; note it, do not over-engineer.

## Docs & release

- `appVersion` -> `0.8.0`.
- CHANGELOG 0.8.0: Added (settings/pins/folder-styling follow your npub; pinned
  favorites; folder color/emoji), Changed (server-names now encrypted).
- Help: extend "Files & folders" (pinning, folder customize) + a note that your
  settings now follow your account. README feature list updated.
- Four-lens review + deploy, same as prior releases.

## Risks

1. Signer decrypt latency on hydrate (bunker), mitigated by backgrounding + cookie
   cache; first paint falls back to cookie/defaults and fills in.
2. Missed re-key on subtree moves -> orphaned pins/colors; mitigated by the
   centralized helper, nested-move tests, and prune-on-render.
3. Signer-less contexts cannot read encrypted server-names; verify none render
   names without a signer (nil-safe hostname fallback already there).

## Build order

Phase 1 (appdata pkg + tests -> crypto wiring -> hydrate goroutine -> prefs
migration -> sidebar fold-in -> server-names encryption -> tests -> build/vet) ->
Phase 2 (pins) -> Phase 3 (folder-meta) -> docs + version + review + deploy.

## Out of scope

- Recently-viewed (cut: sort-by-recent already covers it, and a relay write per
  file open is too chatty).
- Drive-key encrypted private folders (separate track, see `docs/private-files.md`
  and the drive-key design notes).
- Instance/operator config (durability target, scrub interval, quotas, whitelist,
  owner, listen addr, restrict_servers_to_public, peers, instance key): stays in
  `config.toml` + data dir, per-instance not per-identity.

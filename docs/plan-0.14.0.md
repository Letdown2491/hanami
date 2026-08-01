# hanami 0.14.0: Music player (phase 1) + upload-path reliability

Status: SHIPPED as 0.14.0 (2026-08-01), except where noted below. Decided
2026-07-31. Kept after the release because the deferred decisions it records (the
shell, hand-rolled audiometa, resumable upload) are still live and were expensive
to reach.

0.14.0 pairs the first user-facing slice of the music player with three fixes that
all live in the upload path, so the release is one area of the code rather than a
grab-bag. Nothing here touches the drive event format.

## Why this is not 1.0.0

1.0.0 is a stability promise on kind 30630, and that format is still under external
review as nips PR #2420. Shipping 1.0.0 first would mean either freezing a format
that may still move, or breaking the 1.0 contract when it does. 1.0.0 waits on
#2420 settling; 0.14.0 is deliberately a normal minor release.

## Headline: the music player, phase 1 only

From the design settled 2026-07-24: a player bar that survives navigation, plus
**folder-as-queue**. Playing a track in a folder queues the folder.

Phase 1 deliberately needs NO metadata parsing. The player shows the file name and
the browser's own audio element supplies playback state, so nothing in this release
depends on the tag-parsing decision below. That is the whole reason phase 1 is
separable and goes first.

Phases 2 (metadata + cover art) and 3 (playlists) are out of scope here. See
"Deferred with decisions already made".

### The original design's "persistent shell bar" is not achievable as written

Verified 2026-07-31. A boosted link with no explicit `h-target` resolves in helm to
`target = "body"`, `select = "body"`, `swap = "inner"`, so ordinary navigation
replaces `document.body.innerHTML` wholesale. Any `<audio>` element inside body is
destroyed on every page change and playback stops. This is also why the sidebar
being "re-homed into the shell" means it is re-rendered per page, not that it is a
persistent node.

### Decided: keep the audio in JS, not in the DOM

```js
const audio = new Audio();   // module scope, never appended
let queue = [], index = -1;
```

Module-scope state survives a body `innerHTML` swap, because the script has already
executed and replacing markup neither re-runs it nor touches the JS realm. helm
itself is the existence proof: its cache, WeakMap and MutationObserver all persist
across every swap it performs.

Implementation shape:

- A new `assets/player.js`, embedded alongside `helm.js`. Bar markup lives in the
  page template, so the server renders it everywhere.
- **Repaint, do not rebind.** Delegate the control listeners to `document` once at
  load, so it does not matter how often the bar markup is replaced. A `repaint()`
  queries for the bar, no-ops when absent, and otherwise fills in track name,
  play/pause state and progress. Call it on helm's `h:swapped` (it bubbles to
  document) and on the audio object's `timeupdate`.
- **Queue comes from the server, rendered into the page** (SHIPPED this way, not as
  the `/app/queue` endpoint planned here). `serveLibrary` already has the complete
  sorted list before it applies the page window, so it emits the view's audio files
  as inert `application/json` and player.js reads it on play. Same correctness as an
  endpoint, with no extra request and no second copy of the enumeration to drift.
  Building it from the rendered grid was the option rejected: `pageSize` is 72, so a
  large folder would have queued only the first screenful.
- Seeking works, including on private files: `PrivateBlob` serves local segmented
  blobs through `SegmentReader`, an `io.ReadSeeker` with Range support, so `<audio>`
  can scrub. Cookies ride along because it is same-origin. This is a direct payoff
  from the 0.10.0 segmented-AEAD work; whole-file GCM could not have done it.
- Media Session API works with a detached `Audio`, so lock-screen and media-key
  controls come free. Autoplay policy is a non-issue since playback starts on click.

**Accepted limitation:** a genuine full page load stops playback. F5, an
`h-boost="false"` form, or anything hitting helm's `H-Refresh` path and calling
`location.reload()`. Boosted navigation, which is most of the app, is unaffected.
Mitigate by writing queue and position to `sessionStorage` on `timeupdate` and
restoring on load, which turns the worst case from "everything is gone" into a brief
gap.

### Future upgrade path: a real shell (NOT this release)

Considered and deliberately deferred 2026-07-31. Changing boosted navigation to
target a content region would give genuinely persistent chrome and remove the
reload limitation outright. Recorded because the finding is worth keeping:

- helm resolves `h-boost` by walking `closest("[h-boost]")`, but reads `h-target`
  only off the element or its submitter, with no inheritance. So the enabling change
  is teaching boost to inherit `h-target` from the boost root, defaulting to `body`
  as today. helmjs is our own library (`Letdown2491/helmjs`, vendored at v0.14.4),
  so this is an upstream feature, not a fork.
- It would also need every full-page template split into chrome plus a `#content`
  region, and one handler wrapper serving the fragment when helm asks and the full
  page otherwise (direct loads, refresh and no-JS must keep working).
- Two gotchas it brings: chrome state stops updating for free, so the sidebar active
  item and breadcrumbs need out-of-band updates (helm supports `h-oob` and the peers
  poll already uses it), and every page gains a second render path, whose failure
  modes are no chrome or double chrome. That wants per-page tests.
- It is framework-level with no user-visible payoff on its own, which is why it is
  not bundled here.

**A second, independent argument for it, found while building phase 1.** The
settings theme and layout forms cannot be boosted, because they write `data-theme`
onto `<html>` and a body swap never touches the root element: the theme would
appear not to change until you reloaded. That is the same shape of problem as the
per-page CSS bundles, one level up, and the shell is what fixes both. Until then
those forms stay on `h-boost="false"` and a full page load, which also means
changing your theme mid-track stops playback.

## Supporting workstreams

All three shipped, plus the housekeeping.

1. **Cache used-bytes per pubkey behind a blobstore generation counter.**
   `blobstore.Store.UsedBytes` is a `sum()` over `blob_owners JOIN blobs` across
   every blob a member owns, on single-connection SQLite, run on every quota check.
   It is O(blobs owned) and a long scan also queues blob GETs. Not urgent today
   because prod sets no quotas, but it sits in the upload path this release is
   already touching, and it is the item that would bite hardest if chunked storage
   is ever revisited.

2. **Collapse the duplicated fake-bunker test harness.** The khatru relay plus
   subscription plus responder-goroutine plus 2s settle block appears three times
   across `internal/signer` tests (`bunker_test.go` twice, `lyingbunker_test.go`
   once, the last already behind a local helper). Generalize to one
   `startFakeBunker(t, ctx, sk, respond)` returning the `bunker://` URI. All three
   live in `package signer_test`, so nothing needs exporting. Note these tests are
   behind `HANAMI_BUNKER_E2E=1` and do NOT run in CI, so verify with the gate on.

3. **Refresh the `ingestLimiter` doc comment.** It still opens "Every ingest buffers
   a whole blob in memory to content-address it", which stopped being true for
   private non-image uploads in 0.10.0: those stream through `EncryptStream` into
   `StoreBlobStream` with bounded memory. Images and public uploads are still
   buffered (for resize and metadata stripping), so the sentence needs to name which
   paths it applies to. Small, but it is the comment a reader uses to reason about
   peak memory, and it now overstates it.

4. **Housekeeping.** The 0.13.1 CHANGELOG entry is dated 2026-07-30 but the tag day
   was 2026-07-31 (there is prior art: "release: date 0.13.0 to its tag day"). Add
   the NIP-11 `contact` field, the last one missing now that pubkey, version, icon
   and banner are all live.

## Deferred with decisions already made

**Audio metadata: hand-roll it, in phase 2, NOT SHIPPED in 0.14.0 and not scheduled
(deferred past 0.15.0, 2026-08-01).** Decided 2026-07-31
after surveying the options. `dhowden/tag` is BSD-2 and CGO-free but has had no
commit since April 2024 and has never cut a tag. `go.senan.xyz/taglib` is actively
maintained and solves CGO by running real TagLib as Wasm under wazero, but it is
LGPL-2.1 against hanami's MIT, which carries a relinking obligation that is awkward
for a project shipping five prebuilt binaries per release. The per-format permissive
route has a hole at MP3, where `n10v/id3v2` is itself dormant since 2023.

Since the player only needs title, artist, album, cover art and duration, and the
container formats are frozen, hand-rolling wins. Shape when phase 2 arrives:

- An `internal/audiometa` package with no dependencies, so the fuzz target is
  trivial to aim at.
- Three container walks: ID3v2 frames (`TIT2`, `TPE1`, `TALB`, `TRCK`), MP4 `ilst`
  atoms (`©nam`, `©ART`, `©alb`), and Vorbis comments for FLAC and Opus. OGG page
  parsing is the trim point if scope needs cutting; MP3 + M4A + FLAC covers
  essentially every real library.
- Cover art falls out of the same parse (`APIC`, `covr`, `PICTURE`).
- **Duration comes from the client**, not the parser. FLAC (STREAMINFO) and MP4
  (`mvhd`) carry it exactly, but MP3 has no duration field at all and needs Xing or
  frame scanning, neither reliable. Capture it from the browser's `loadedmetadata`
  and send it up, reusing the pattern the video thumbnails already use.
- **Treat it as attack surface.** It parses untrusted member uploads. Bounds-check
  every length field, cap total bytes read, and fuzz it with Go's built-in fuzzer.
  This is the main risk taken on by hand-rolling instead of using a library with
  years of field exposure.
- Parse bounded, never whole-file: read the ID3 header and seek MP4 atoms, since
  this runs in the same upload path workstream 1 is fixing.

**Resumable upload: blocked on the spec, not on us.** There is no BUD-14. Merged
BUDs stop at 12. The multipart work is hzrd149's PR #102 (`PATCH /<sha256>`), still
marked draft, last touched 2026-04-30, with no BUD number assigned; #51 and #67 are
two earlier unmerged attempts at the same thing, and the number they claimed
(BUD-12) was reassigned to blob management endpoints. The space above 12 is
contested by #100 and #104 through #107. Building the headline of a release on that
would mean shipping an extension that does not exist. It is transport-layer and
never touches the drive format, so it can be added whenever the spec settles.

Worth doing regardless, at no cost to this release: comment on #102 as an
implementer of a fully compliant server, which is the kind of input that unsticks a
stale draft.

## Explicitly out of scope

Android app (designed, its own release). Blossom-RAID and erasure coding (only pays
at 5+ servers, and wants workstream 2 first). Chunked storage across servers
(evaluated and rejected 2026-07-23 in favour of one blob plus segmented AEAD;
re-confirmed against cherry-tree 2026-07-31).

## Open decisions

1. **Playlists (phase 3): is the model right?** Current design is a new drive-node
   `type: "playlist"` holding an ordered list of file ids. Confirm before building,
   since it adds a node type to a format heading for a 1.0 freeze.
2. **Cover art: stored as its own blob, or extracted on demand?** Still open from
   the original player design. Storing costs a blob per album and interacts with
   workstream 2; on-demand costs a re-parse per view.

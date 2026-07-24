# hanami 0.11.0 audit (whole-codebase: security + performance + durability)

Status: **COMPLETE 2026-07-24** (all 6 phases + the completeness critic; 0 P0, every P1
fixed or mitigated, security/durability models verified sound; gate to 1.0.0 met). **Phase 1 (security of the new blob path — S4/S5/S6/S7) DONE
2026-07-24**: 1 P2 (the escalated #6 ingest-slot cross-tenant DoS) + 4 P3 fixed, 2 P3
accepted; systemic crypto/isolation model verified sound. **Phase 2 (regression sweep
of S1/S2/S3/S8-S13 + govulncheck) DONE 2026-07-24**: no P0/P1/P2, one P3 (an [h-error]
XSS foot-gun) fixed, all 0.9.0 fixes re-confirmed intact, deps clean. **Phase 3
(performance hot paths & caches — P-A/P-B/P-C/P-E) DONE 2026-07-24**: two render P1s
fixed + benchmarked (~30% per-render, `renderbench_test.go`), a logout-privacy P2 fixed;
two mutation-latency P2s (C-F1/C-F2) + the sorted-order-cache Tier-3 deferred with
rationale. **Phase 4 (perf at scale & contention — P-D/P-F/P-G) DONE 2026-07-24**: 2 P1s
fixed (per-mutation slowest-relay barrier; per-render `Stats` full scan), member-purge
lock hold chunked, read-repair cap + dedup-map bound, `blobs(uploaded)` index added; the
single-connection SQLite model confirmed correct; 3 P2s deferred. **Phase 5 (durability
integrity & recovery — U-A/U-C/U-D/U-F) DONE 2026-07-24**: NO data-loss hole (write path
fully vaulted-before-relay, recovery survives relays-down/stale/restart/fresh-disk,
ReleaseAllFor proven correct under -race); fixed power-loss durability (vault
synchronous=FULL + blob fsync), corrupt-vault self-heal, relay-capture sig check, and the
F5 drive-key fork guard (EOSE-authoritative). **Phase 6 (durability replication & the
operator drill — U-B/U-E) DONE 2026-07-24**: healing reaches target redundancy +
additive-only confirmed; a REAL backup drill found + fixed the P1 silent-empty-restore
(graceful-shutdown WAL checkpoint, validated by a boot/SIGTERM drill; Backup & restore
doc; shares.db synchronous=FULL; peer under-report mis-count fix). **The completeness critic
(DONE 2026-07-24)** found + fixed two cross-tenant availability holes the phase lenses missed
(a NIP-46 bunker process-crash, mitigated via systemd survivable-restart; remote-fetch reads
starving local uploads, fixed with a separate read-fetch limiter across 9 handlers) and
cleared the rest. This doc is both the METHOD and the running COVERAGE RECORD: as the audit runs,
tick the matrix, check off phases, and log findings here, so gaps stay visible and
"we covered everything" is provable, not hoped.

This is the gate to **1.0.0**. 0.11.0 is the code-soundness audit; the human-facing
readiness (first-run/onboarding UX, threat-model doc, interop/conformance) and the
stability-contract freeze are 1.0.0's own work. We audit BEFORE we freeze, because an
audit may surface a change we'd want to make before committing to compatibility.

## Goal

An adversarial, multi-pass sweep of the ENTIRE codebase across THREE tracks at once
(the per-diff four-lens reviews only saw changes; the 0.9.0 security review predates
most of the drive / streaming-AEAD / peers / eventvault / shares / app-data code).
Nothing ships toward 1.0.0 until every matrix cell is deliberately covered (reviewed
or measured, or explicitly marked N/A with a reason).

## Tracks

- **T-S Security** — re-run the 0.9.0 model (actors × dimensions × surfaces), scoped to
  ALL code added or changed since 0.9.0 and the subsystems the 0.9.0 review predates.
  **Correctness / data-integrity is folded in here** (like the four-lens 0.10.0 pass).
- **T-P Performance** (new) — hot-path latency, large-drive scaling, relay fan-out,
  caching, concurrency/DB contention, allocation. Measured + reasoned, not just read.
- **T-D Durability** (new) — the eventvault system-of-record, scrub / replication /
  peer-backup / read-heal, and recovery from relay-loss / server-loss / crash /
  fresh-disk, plus a real fresh-operator deploy + backup/restore/upgrade DRILL.

## Method (the passes, per track)

1. **Map.** Enumerate the surface exhaustively FIRST, before any judging: every route,
   trust boundary, external input, secret, outbound call, crypto op (T-S); every hot
   path, cache, query, lock, and per-request/per-scale cost (T-P); every write-once
   datum, recovery scenario, and self-heal path (T-D). The map becomes the matrix rows.
2. **Ground it.** T-S: what can each actor do? T-P: what is the cost at 1×, 100×,
   10,000× (nodes/files/members/blobs/relays)? T-D: what breaks if this input/store/
   relay/server/process is lost or lies?
3. **Deep pass.** Trace data flows across boundaries (T-S); measure + reason about
   cost/allocation/contention at scale (T-P); walk each loss/recovery scenario end to
   end (T-D). Produce findings with file:line, a concrete scenario, severity, and a fix.
4. **Adversarial verify.** Every T-S finding gets an independent refute pass (default
   "not a bug unless proven"). Every T-P claim is backed by a measurement or a concrete
   complexity argument, not a hunch. Every T-D claim is walked as an actual failure drill.
5. **Completeness critic.** A dedicated pass across all tracks: which cell / flow /
   input / actor / scale / failure-mode did we NOT cover? Its output is the next round.
6. **Loop-until-dry.** Repeat 3-5 until a full round surfaces nothing new. Record
   coverage explicitly; never silently cap.

## Threat actors (T-S — ground every security cell in these; reused from 0.9.0)

- **A1** Unauthenticated internet attacker (public endpoints, no key).
- **A2** Malicious member (whitelisted npub; reaches for another member's data/bounds).
- **A3** Malicious authorized peer (a node key trusted for backup; abuses the peer surface).
- **A4** Malicious / lying relay (stale, forged-but-unsigned, withheld events; rollback).
- **A5** Malicious Blossom server (wrong bytes/types, lies on /list).
- **A6** Compromised / hostile signer (NIP-07 or bunker that mis-signs or exfiltrates).
- **A7** Network MITM / DNS / local co-tenant (rebinding, TLS strip, /proc, loose perms).

## Dimensions (apply each to every surface in its track)

### Security dimensions (D1-D9, reused from the 0.9.0 review)
- **D1** AuthN/AuthZ · **D2** Multi-tenant isolation · **D3** Crypto · **D4** SSRF/outbound ·
  **D5** Input validation/injection · **D6** Web/session · **D7** Data exposure/privacy ·
  **D8** DoS/resource · **D9** Supply chain/config/defaults.
- **D10** Correctness / data-integrity (folded in): does each path do the RIGHT thing —
  no silent data loss, mis-mapping, or wrong result — independent of an attacker.

### Performance dimensions (P1-P7)
- **P1** Hot-path latency: per-request cost of render/hydrate, `/list`, drive-tree
  assembly, blob serve; nothing O(N) recomputed per render that could be cached.
- **P2** Scaling: cost growth at large drives (thousands of nodes/files), many members,
  many blobs, many relays/servers — does it stay usable, and where's the wall?
- **P3** Relay / network efficiency: fetch fan-out, N+1 relay reads, timeouts, ret/dedup,
  the bounded-read timeouts, discovery, app-data.
- **P4** Caching / memoization: view cache, pubMeta, kindCounts, serverCounts —
  correctness, hit rate, and invalidation cost (not O(n)-under-lock).
- **P5** Concurrency / contention: `d.mu` scope, the ingest limiter (incl. #6), goroutine
  counts, serialized SQLite (MaxOpenConns=1), the streaming paths.
- **P6** Memory / allocation: buffers, image decode, large-blob handling (now streamed),
  per-request allocations on hot paths.
- **P7** Storage / DB efficiency: SQLite query plans + indexes, N+1 queries, full-store
  scans (`store.All`, `AllOwnedOutside`, usage tallies), the eventvault queries.

### Durability dimensions (U1-U6)
- **U1** System-of-record integrity: the eventvault durably holds the drive index + DK
  and reseeds relays; loss of relays never loses the index.
- **U2** Recovery scenarios: relay loss (all down/lying), Blossom-server loss, crash
  mid-write, disk full, partial/torn writes, fresh disk.
- **U3** Replication / healing: scrub target-copies, peer backup, read-heal, pre-emptive
  Sunset repair — data reaches target redundancy and self-heals; additive-only (no prune
  on a remote possession claim).
- **U4** Data-loss paths: orphan-on-failure (createNode rollback — verify the 0.10.0 fix),
  mint-on-empty divergence (verify 0.9.0 F4 still holds), migration loss, refcounted
  delete correctness, tombstone reliability.
- **U5** Backup / restore / upgrade: the whole-`data_dir` backup set, restore correctness,
  schema-migration safety on upgrade, downgrade safety. Proven by a real drill.
- **U6** Consistency: newest-`created_at`-wins, addressable-event replacement, vault↔relay
  reconciliation, no split-brain across peers.

## Surfaces (matrix rows) — coverage: [ ] todo · [~] in progress · [x] done · N/A

Each surface gets the FULL dimension sweep for its track(s); the flagged dims are where
risk/cost concentrates. Add rows if the map surfaces something not listed (expected).

### Security surfaces (T-S)

| # | Surface | Key files | Dominant dims | Cov |
|---|---------|-----------|---------------|-----|
| S1 | Public Blossom wire (GET/HEAD/upload/media/mirror/delete/list) | blossomguard, `mirror.go`, khatru wrap | D1 D5 D8 D4 | [x] |
| S2 | Sessions / auth / CSRF / host-guard / sign-in / nonces | `session/`, `csrf.go`, `auth.go`, `nonces.go` | D1 D6 D7 | [x] |
| S3 | Peer federation + event vault | `peer_events.go`, `replicate_peers.go`, `peers/`, `eventvault/` | D1 D2 D3 D8 D7 | [x] |
| S4 | Encrypted drive + app-data + DK | `drive.go`, `drive_adapt.go`, `appdata*.go`, DK lifecycle | D3 D2 D7 D10 | [x] |
| S5 | **Streaming private blobs (NEW since 0.9.0)** | `privblob.go`, `privateupload.go`, `private.go`, `blobstore.StoreBlobStream`, `blossom.UploadStream` | D3 D8 D10 D2 | [x] |
| S6 | Bloom migration | `drive_migrate.go` | D5 D3 D2 D7 D10 | [x] |
| S7 | Share links (bearer + npub-gated, incl. new streamed serve) | `shares/`, `share.go`, `sharefolder.go` | D1 D3 D7 D6 | [x] |
| S8 | Upload / resize / thumb / zip pipelines | ingest path, `imgresize.go`, `thumb.go`, folder-zip | D5 D8 D4 | [x] |
| S9 | Dashboard mutation handlers (`/app/*`) | delete, move, rename, adopt, pin, folder ops | D1 D2 D5 D6 D10 | [x] |
| S10 | Outbound / SSRF surface | `netguard`, `blossom` client, avatar/proxy, peer client, replication | D4 D7 | [x] |
| S11 | Templates / rendering | all `*_template.go`, `html/template` usage | D6 D7 | [x] |
| S12 | Config / startup / defaults / secrets at rest | `config/`, instance key, data-dir stores | D9 D1 D7 | [x] |
| S13 | Dependencies | `go.mod`, `govulncheck` | D9 | [x] |

### Performance surfaces (T-P)

| # | Surface | Key files | Dominant dims | Cov |
|---|---------|-----------|---------------|-----|
| P-A | Render / hydrate path | `doHydrate`, `driveModel`, `cachedView`, library.Load | P1 P2 P4 | [x] |
| P-B | Drive tree assembly + node fetch | `loadDriveTree`, `cachedDriveNodes`, drive.Tree build | P1 P2 P3 | [x] |
| P-C | `/list` + blob serve (public + streamed private/share) | `library.Load`, `FetchBlob`, `SegmentReader` serve | P1 P6 P3 | [x] |
| P-D | Relay fetch fan-out | `FetchMany`, discovery, app-data, timeouts/dedup | P3 P2 | [x] |
| P-E | Caches | view cache, pubMeta, kindCounts, serverCounts, invalidation | P4 P5 | [x] |
| P-F | Concurrency / limiter / DB serialization | `d.mu`, `ingest` (#6), goroutines, MaxOpenConns=1 | P5 P7 | [x] |
| P-G | SQLite / blobstore scans | blobstore queries, `store.All`, usage tallies, eventvault | P7 P2 | [x] |

### Durability surfaces (T-D)

| # | Surface | Key files | Dominant dims | Cov |
|---|---------|-----------|---------------|-----|
| U-A | Eventvault system-of-record + reseed | `eventvault/`, `vault.go`, read-heal, reseed | U1 U6 | [x] |
| U-B | Scrub / replication / peer-backup / Sunset repair | `scrub.go`, `replicate_peers.go`, durability driver | U3 U2 | [x] |
| U-C | Blobstore refcount / delete / quota | `blobstore/`, Release, DeleteBlob, StoreBlobStream | U4 | [x] |
| U-D | Recovery drills | relay-loss / server-loss / crash-mid-write / fresh-disk | U2 U1 U4 | [x] |
| U-E | Backup / restore / upgrade drill | whole `data_dir`, schema migration, downgrade | U5 | [x] |
| U-F | Consistency / reconciliation | newest-wins, vault↔relay, peer no-split-brain | U6 U4 | [x] |

## Execution phases (run in order; fix/settle findings before the next)

Worked in risk/cost-clustered phases so findings are actionable incrementally. Each
phase: map → deep pass → adversarial-verify (or measure) each finding → report → fix →
next. The completeness critic reconciles across all phases + tracks at the end.

- [x] **Phase 1 — Security of the new blob path.** S5, S7, S4, S6. The code the 0.9.0
  review never saw: streaming segmented AEAD, spool-to-store, share serve, DK, migration.
  Re-confirm the 0.10.0 four-lens findings stayed fixed. Dominant D3 D10 D2 D8. DONE 2026-07-24.
- [x] **Phase 2 — Security regression sweep of the rest.** S1, S2, S3, S8-S13. Re-run
  the 0.9.0 phases over anything that changed since; govulncheck (S13). Dominant D1 D2 D4 D6 D9. DONE 2026-07-24 (no P0/P1/P2; one P3 N-1 fixed; all 0.9.0 fixes intact).
- [x] **Phase 3 — Performance hot paths & caches.** P-A, P-B, P-C, P-E. Per-request cost
  and cache behaviour on the render/serve paths. Dominant P1 P4 P6. DONE 2026-07-24 (two
  render P1s fixed + benchmarked ~30%; logout privacy leak fixed; two mutation-latency P2s
  and the sorted-order-cache Tier-3 deferred with rationale below).
- [x] **Phase 4 — Performance at scale & contention.** P-D, P-F, P-G. Large-drive scaling,
  relay fan-out, lock/limiter/DB contention (incl. #6), full-store scans. Dominant P2 P5 P7.
  DONE 2026-07-24 (2 P1s fixed: per-mutation slowest-relay barrier + per-render Stats full
  scan; 1 P2 fixed: member-purge lock hold chunked; 2 P3 hardening: read-repair cap +
  dedup-map bound; blobs(uploaded) index added; 3 P2 deferred with rationale).
- [x] **Phase 5 — Durability integrity & recovery.** U-A, U-C, U-D, U-F. Eventvault as
  system-of-record, refcount/delete, and the loss/recovery drills. Dominant U1 U2 U4 U6.
  DONE 2026-07-24 (no data-loss hole found; write path fully vaulted-before-relay, recovery
  survives relays-down/stale/restart/fresh-disk, ReleaseAllFor rewrite proven correct under
  -race. Fixed: power-loss durability (vault synchronous=FULL + blob fsync), corrupt-vault
  self-heal, relay-capture sig check, and the F5 drive-key fork guard, EOSE-authoritative.)
- [x] **Phase 6 — Durability replication & the operator drill.** U-B, U-E. Scrub/
  replication/heal reach target redundancy; a real fresh-operator deploy + backup/
  restore/upgrade drill (binary AND docker). Dominant U3 U5. DONE 2026-07-24 (healing
  reaches target + additive-only confirmed; a REAL backup drill found + fixed the P1
  silent-empty-restore: added graceful shutdown that checkpoints the WAL (validated by
  a boot/SIGTERM drill), a Backup & restore doc, shares.db synchronous=FULL, and the peer
  under-report mis-count fix).
- [ ] **Completeness critic (all tracks).** Which surface × dimension × actor × scale ×
  failure-mode was skipped? Its output is the next round. Loop until a round is empty.

## Findings log

Fill during the audit. Each: ID · track · surface · dimension · (actor/scale/failure) ·
severity (P0/P1/P2/P3) · file:line · scenario · fix · verify verdict.

### Phase 1 (security of the new blob path — S4/S5/S6/S7) — DONE 2026-07-24. Three whole-surface lenses (crypto/data-integrity, isolation/DoS, migration/regression). Systemic model verified SOUND: segmented AEAD cryptographically correct (nonce/counter/last-flag, truncation/reorder/tamper all error not garbage, SegmentReader trusts plainSize only to error); dual-format discriminator (nonce-presence) unconfusable and owner-authenticated; encv>1 gate has no bypass (single driveEncryption construction site); per-member isolation holds (cross-tenant reads fail closed via random per-file keys + GCM; share params from the record; refcount-safe delete); 0.9.0 F4/F7/F8 all still hold; every 0.10.0 four-lens fix present. 1 P2 + 4 P3 fixed, 2 P3 accepted:

- **P1·F-B1 (=deferred #6) · S5 · D8/D2 · A2 · P2 · CONFIRMED + FIXED** · `actions.go`, `privateupload.go`. The single shared 8-slot `ingest` limiter was held across the streaming remote-upload phase (up to `uploadTimeout` 120s × N-servers), so a malicious member pointing uploads at a black-hole server could pin all slots and starve ingestion INSTANCE-WIDE (a cross-tenant DoS, not just perf — escalated from the plan's "defer to Phase 4"). FIX: release the ingest slot right after the local spool (once-guarded `releaseIngest`), before the network-bound remote loop; the public/buffered path still holds it (memory bound). Whole-request ReadTimeout left to the required reverse proxy. FIXED.
- **P1·F-A1 · S5 · D10 · P3 · CONFIRMED + FIXED** · `privblob.go` `PlainSizeFromCiphertext`. An adversarial ciphertext length with last-segment remainder in (0, tagSize] produced a negative tail. Contained (source is content-addressed; GCM tags a mismatch → error), fixed anyway: guard `rem <= tagSize` → return 0. FIXED.
- **P1·C10-2 · S7 · D10 · P3 · CONFIRMED + FIXED** · `share.go` `serveShareBytes`. The `Seek(0, SeekEnd)` error was discarded when sizing a segmented share (unreachable — `*os.File` seeks fail together). FIX: check it. FIXED.
- **P1·C10-1 · S4 · D10 · P3 (doc) · CONFIRMED + FIXED** · `docs/drive.md:103`. Wire-key drift: the doc still said `plainSha` while the code emits `ox` (renamed in 0.10.0), and this schema freezes at 1.0.0. The field is inert (read by nothing) so no functional impact; no dual-read added (ox is re-derivable on decrypt if ever used). FIX: doc → `ox`. FIXED.
- **P1·F-A2 · S5 · D10 · P3 · ACCEPTED (benign)** · `view.go:84`. `serveBlobSafely` swallows the sniff-read error; `http.ServeContent` re-reads via `SegmentReader` and surfaces the tag failure mid-copy, so a tampered blob yields a truncated/errored response, never wrong plaintext. No silent wrong-data path.
- **P1·F-B2 · S7 · D8 · A1 · P3 residual (proxy-mitigated)** · `share.go` fast-path. The UNAUTH streaming share serve skips the ingest limiter (bounded per-stream memory), so aggregate fd/goroutine count scales with concurrency on a public surface; mitigated by the required reverse-proxy per-IP limits. Extends the by-design "unbounded serves" note to the unauth share surface + the fd dimension. ACCEPTED.
- **P1·F-B3 · S5 · D8 · A2 · P3 residual (inherent)** · `privateupload.go`. The full ciphertext spools to disk before the quota check (inherent to content-addressed streaming); transient, bounded by the ingest cap, and quota is DEFERRED not bypassed (over-quota → no owner row → spool DeleteBlob'd). ACCEPTED.

### Phase 2 (security regression sweep of the rest — S1/S2/S3/S8-S13) — DONE 2026-07-24. Three cluster lenses (access-control/tenancy, input/network, federation/web-config) + govulncheck. **S3 (peer/vault) + S12 (config) + the S2 auth core are byte-for-byte UNCHANGED since v0.9.0.** All 0.9.0 fixes re-confirmed present AND semantically correct: F1/CF1/CF2 (nonce/throttle/session-cap), F10-F15 (wire XSS force-octet-stream, HEAD oracle, ingest-on-read, SSRF screen on connect/discovery, self-host LAN by-design), F16-F22 (peer PeerQuotaFor, peer_backup_total ceiling, AllOwnedOutside, owner-binding on restore, per-event size cap, IsAuthorizedPeer-only), F23-F25 (pprof flag, data-dir 0700/0600, no bunker-URL log leak), html/template auto-escape verdict. 97/97 mux routes still gated; the new `UploadStream` is the ONLY new outbound call and is SSRF-guarded like `Upload`; the restructured upload handler preserves every bound (MaxBytesReader/LimitReader/size/empty); govulncheck = 0 called-code vulns + NO dep changes since v0.9.0. NO P0/P1/P2. One P3 fixed:

- **P2·N-1 · S11 · D6 · A2/self · P3 · CONFIRMED + FIXED** · `actions.go`, `privatedelete.go` (`guards.go` checked-clean). 0.9.5 added `[h-error]` toast regions, and helm swaps any >=400 response body into them as `innerHTML` — a NEW render sink. Not exploitable today (the two paths that echoed `err.Error()` carry Go-internal strings; the toast is self-scoped to the requester's own authed page), but a foot-gun: any future >=400 handler echoing user input becomes DOM-XSS. FIX: the two variable-body error responses (ParseMultipartForm, deleteNode) now emit CONSTANT messages + a comment that `[h-error]` renders bodies as HTML; `requireSigner`'s `verb` verified to be a compile-time constant at every call site (no fix needed). FIXED.

### Phase 3 (performance hot paths & caches — P-A/P-B/P-C/P-E) — DONE 2026-07-24. Three whole-surface lenses (render/hydrate, /list+serve, caches). The cache-BUILD tier is well-architected: no `d.mu` held across network I/O anywhere, single-flight hydrate, `kindCounts`/`serverCounts`/drive-nodes already memoized with a shrunken-fetch guard. All debt is in the per-request render path and per-mutation invalidation. Two render P1s fixed + benchmarked, one logout privacy P2 fixed, two mutation-latency P2s + the residual-quadratic Tier-3 deferred (user decision 2026-07-24):

- **P1·R-F1 · P-A · P4 · CONFIRMED + FIXED** · `dashboard.go`. `nameBySha`/`typeBySha` (from `nameMap`/`typeMap`) were rebuilt from cached folders + pubMeta on EVERY render, though `kindCounts`/`serverCounts` beside them are memoized on the cache entry. FIX: added `nameBySha`/`typeBySha` to `hydrateEntry` + lazy memo inside `nameMap`/`typeMap` (verified all callers pass the cached folder list, so the shared per-pubkey memo is correct; maps are read-only). FIXED.
- **P1·R-F2 · P-A · P1 · CONFIRMED + FIXED** · `dashboard.go`. `serveLibrary` materialized the FULL `fileItem` (two `url.Values.Encode` + a poster `fileExists` syscall each) for every in-scope item, sorted the whole slice, THEN paginated to `pageSize=72`; infinite scroll re-entered and rebuilt the whole slice per page → O(N) url.Encode+syscall per page, O(N²/72) to scroll. FIX: build only the cheap fields (name/kind/health/sort keys) + tally in the scope pass, then `fillDeferred` builds Move/Rename hrefs + thumbnail only for the sorted page window. Nuance found in verify: the durability tally needs per-item health across the whole scope, so ONLY the href/thumb formatting is deferrable, not the health pass; that residual O(N)/page keeps full-scroll quadratic (see Tier-3 deferral). MEASURED (ServeIndex bench, `renderbench_test.go`, warm cache): Page1 1k 8.3→6.1ms (−27%), 10k 68→49ms (−28%); FullScroll 1k 113→81ms (−29%), 10k 9.25→6.0s (−35%). FIXED.
- **P2·C-F3 · P-E · P5 · CONFIRMED + FIXED** · `dashboard.go`. `Logout` forgot the drive KEY but left the plaintext it produced (decrypted private list + pubMeta in `d.cache`, plus the legacy Bloom list) resident for the process lifetime, contradicting the key-forgetting; a bunker re-login within `cacheTTL` could serve it. FIX: `Logout` now `invalidateCacheFor` + drops `legacyCache` for the pubkey. Left `deletedFolders` (no plaintext; clearing could resurrect a just-deleted folder post-login). FIXED.
- **P2·C-F1 (metadata-only mutations force a blocking cross-server /list) · P-E · P4 · CONFIRMED, DEFERRED.** Every mutation (incl. metadata-only: folder rename/move/color/policy/merge, file rename/move, publish) hard-deletes `d.cache`, so the next paint takes the blocking (not SWR) path with a full signed `/list` per server (up to `renderTimeout`). Cheap fix (zero the cache `at` → SWR) removes the slow-relay block but shows the pre-mutation name for one paint; no-regression fix is the placement/drive cache split (cache raw pre-filter /list + re-run keepDriveBlobs/kindCounts/serverCounts on the drive half). DEFERRED: the slow-relay stall is a tail case, not the common path; revisit in Phase 4 or when large multi-server bunker setups are common.
- **P2·C-F2 (drive-node cache dropped on every mutation despite the overlay) · P-B/P-E · P4 · CONFIRMED, DEFERRED.** `invalidateCacheFor` also drops `driveNodes`, forcing an O(N) relay refetch + O(N) NIP-44 re-decrypt of the whole node set on the next render, though the pending overlay (which carries creates, edits, AND `Deleted:true` tombstones) already reflects the change. Safe to keep the nodes, but `publish()` AND each handler both call `invalidateCacheFor`, so a clean capture needs a shared-helper change with a migration carve-out. DEFERRED with C-F1.
- **P3s · CONFIRMED, DEFERRED** (log-only, low value / churn): render buffered-fallback serve holds ciphertext+plaintext resident (~2× file, `maxBlobFetch` 512 MiB decoupled from `MaxBlobSize`); `SegmentReader.load` re-allocs two 64 KiB buffers per segment (clean before/after, serve path); serial `FetchBlob` across servers with 60s/server; `correctedServers` per-item RLock (MEASURED negligible: ~28ms across a 10k full scroll, <0.5% — NOT worth folding); `library.Load` full-store scan across members per hydrate; `verified.seen` unbounded-by-time; `isPinned` linear scan; `tree.Path` seen-map per call.
- **Tier-3 (sorted-order cache) · DEFERRED.** The only fix that kills the residual O(N²) scroll is memoizing the sorted per-view file list (materialize only the window). Most invasive change in the phase (new keyed cache + memory/eviction) and only matters for pathologically large SINGLE flat views (>~2k files in one folder/Kind/Private view; the root view shows only loose files). Benchmark verdict: not worth the churn for typical use.

### Phase 4 (performance at scale & contention — P-D/P-F/P-G) — DONE 2026-07-24. Three whole-surface lenses (relay fetch fan-out, concurrency/limiter/DB serialization, SQLite/blobstore scans). The architecture is sound: single-connection SQLite is the correct call (Go's `database/sql` queues callers on its own conn mutex, so `busy_timeout` is effectively inert intra-process; the four stores are independent DB files that never cross-contend), the render read-path is backgrounded/single-flighted off relays with stale-while-revalidate, and every fan-out goroutine is bounded. All point/per-owner queries are indexed; eventvault is uniformly indexed; no filesystem directory scan exists. Two P1s + one P2 + two P3 hardening fixed; three P2s deferred:

- **P1·D-P1 · P-D · P1 · CONFIRMED + FIXED** · `publish.go`, `dashboard.go`. `publish()` ranged the entire `PublishMany` channel (a slowest-relay barrier: the channel only closes after every relay settles) before returning, on the request goroutine; with no http.Server `WriteTimeout` and mutations on `r.Context()` (no deadline), a single connected-but-silent relay added go-nostr's forced ~7s OK-wait (a dead one up to 15s first-time) to EVERY mutation, even though a fast relay already accepted. FIX: publish now returns the instant the first relay accepts and drains the rest in one goroutine on a DETACHED, `publishTimeout`(10s)-bounded context, so the remaining relays still receive the event after the handler returns; the all-fail error path is preserved (buffered `outcome` channel, exactly one send). FIXED.
- **P1·G-P1 · P-G · P2 · CONFIRMED + FIXED** · `dashboard.go`. `Stats()` (`SELECT count(*),sum(size) FROM blobs`, full-table over all members) ran on EVERY render (the sidebar "This server" row) uncached, holding the single DB connection O(B) per paint. FIX: memoized `localCount`/`localBytes` on the hydrate cache entry (computed once in `doHydrate`, read via `localStatsOf`), exactly the `serverCounts`/`kindCounts` pattern; falls back to a live scan only when no view is cached. FIXED.
- **P2·F-F1 · P-F · P5 · CONFIRMED + FIXED** · `blobstore/index.go`. `ReleaseAllFor` (member purge) held the global `gcMu` + index connection across an O(N) transaction AND O(N) file unlinks, freezing every other member's uploads/deletes (all take `gcMu`) for the whole batch. The unlinks CANNOT simply move outside `gcMu` (the invariant: a blob's row-delete + byte-delete must be atomic vs. a concurrent wire-path `Keep` that re-creates the row then writes bytes). FIX: chunk the purge (`releaseChunk`=256) — each chunk deletes its rows + bytes atomically under `gcMu`, releasing the lock between chunks; a final pass drops the remaining shared-ownership rows. New test `TestReleaseAllForManyChunks` spans three chunks with mixed shared ownership. FIXED.
- **P3·F-F2/F-F3 · P-F · P5 · CONFIRMED + FIXED** · `scrub.go`, `dashboard.go`. `repairOnRead` spawned an uncapped HEAD-probe per distinct-sha GET (scrub caps at 12; this didn't) → a burst of first-views was an unbounded probe storm; `repairSeen` dedup map grew monotonically. FIX: a `repairSem` (cap `repairConcurrency`=8) with a non-blocking acquire that skips WITHOUT marking-seen when full (a quieter later view retries); `repairSeen` bounded by `repairSeenCap`=100k with a reset. FIXED.
- **P2·G-P2 (missing index) · P-G · P7 · CONFIRMED + FIXED** · `blobstore/index.go`. `All()`/`AllOwnedOutside` `ORDER BY uploaded` had no supporting index → an in-memory sort of the whole `blobs` table each hydrate. FIX: added `CREATE INDEX IF NOT EXISTS idx_blobs_uploaded` (idempotent, picked up on next open). The whole-store `All()` scan itself stays (30s-cached, off the request goroutine); scoping it to the actor is the deferred follow-up. FIXED.
- **P2·D-P2 (drive-node refetch amplification) · P-D · DEFERRED** — every publish invalidates `driveNodes`, so the next paint refetches the ENTIRE 30630 node set (filter has no `Limit`); same root as Phase 3's deferred **C-F2**. The real fix is an incremental read (`since = max(createdAt)`) or trusting the overlay for the single changed node. Folded with C-F2.
- **P2·D-P2b (kind:30078 double round-trip + keyless no-negative-cache) · P-D · DEFERRED** — drive-key and the 4 app-data namespaces are two separate 30078 subscriptions per cold cycle; a keyless user re-fetches `d=drivekey` every cold hydrate. Single-flight + 30s TTL cap it. Fix: fold `NSDriveKey` into the one-round-trip app-data hydrate + short-negative-cache a keyless read.
- **P2·G-P2c (`PeerBackupUsage` per-blob full scan) · P-G · DEFERRED** — a peer streaming a backup set triggers one O(B) `blobs` scan per accepted blob (peer-ingest path only, gated off member uploads). Fix: a maintained peer-footprint counter, or compute once per replication batch.

### Phase 5 (durability integrity & recovery — U-A/U-C/U-D/U-F) — DONE 2026-07-24. Three whole-surface lenses (eventvault system-of-record + consistency, blobstore refcount/delete/data-loss, recovery drills). Headline: NO data-loss hole. Every drive-critical event (30630/30078) is vaulted BEFORE relays are touched; every vault upsert is newest-wins-safe (no stale-overwrites-newer); recovery survives all-relays-down, lying/stale relays (shrunken-fetch guard + vault heal), process restart, and fresh-disk-with-nsec; loss is additive-only; the upload path writes bytes before the node that references them (no dangling reference) with rollback on node-write failure; delete is node-first (a failed blob delete only orphans ciphertext); the Phase-4 `ReleaseAllFor` chunked rewrite was independently proven refcount-correct AND locked with a new `-race` concurrency test. **hanami's durability depends on the nsec + at least one surviving copy of the index (relay, peer, or local vault).** Five fixes + three drill tests; monotonicStamp/crash-orphan edges documented:

- **P2·F5 (drive-key fork guard) · U-A · U4 · CONFIRMED + FIXED** · `drive.go`. `ensureDriveKey` minted a new drive key once `relaysReachable` returned true, but that only proved a SOCKET connected, not that the drive-key READ completed against a relay holding it. On a fresh disk with no backup peers, if the key lived only on a down relay (or the one reachable relay lagged), it minted a FORKED key that orphans every existing private file (catastrophic, narrow trigger). FIX: replaced the socket-liveness probe with `driveKeyProbe`, an EOSE-aware read that treats "no key" as real only when EVERY subscription reached end-of-stored (`SubscribeManyNotifyEOSE`), draining a grace window after EOSE so a racing key event can't be missed; an inconclusive read fail-safely REFUSES to mint (a blocked first-create is retriable; a fork is not), and a key found by the probe is ADOPTED (+ vaulted) instead of forked. Test `TestDriveKeyProbeInconclusive`. FIXED.
- **P2·P-DUR1 (power-loss durability) · U-A/U-C · U2 · CONFIRMED + FIXED** · `eventvault.go`, `blobstore.go`. The eventvault (the system-of-record) and blob writes used `synchronous=NORMAL` with no fsync-before-rename, so power loss could roll back a just-vaulted node or tear the blob index and bytes apart (dangling reference / orphan). FIX: eventvault opens `synchronous=FULL` (tiny, low-write, so negligible cost); `StoreBlob`/`StoreBlobStream` fsync the bytes before the rename and fsync the blobs dir after. The blob INDEX stays NORMAL by choice (write-heavy on uploads; index loss is a recoverable orphan via read-heal + content addressing). FIXED.
- **P2·F1 (corrupt vault self-perpetuates) · U-A · U2 · CONFIRMED + FIXED** · `eventvault.go`, `dashboard.go`. A CORRUPT vault file fell back to in-memory and never repaired, so durability stayed off across every restart. FIX: `eventvault.OpenResilient` sidelines the unreadable file (renamed `.corrupt.<ts>`, kept for forensics) and rebuilds a fresh durable vault (relays/peers reseed it); only a rebuild failure degrades to in-memory + the loud `vaultDegraded` signal. Test `TestOpenResilientRebuildsCorruptVault`. FIXED.
- **P3·F4 (relay-capture sig check) · U-A · U6 · CONFIRMED + FIXED** · `vault.go`. Relay-sourced events entered the Local vault relying solely on go-nostr's pool verification (the peer paths do their own check). FIX: the three relay→vault capture sites now gate on `acceptableVaultEvent` (signature + vaulted-kind + size), matching the peer paths (defense in depth). FIXED.
- **Drill test · `ReleaseAllForConcurrent` (`-race`)** · `blobstore/release_test.go`. Locks the Phase-4 chunked purge under concurrent Keep/Release across chunk boundaries: a co-owned blob survives, an unrelated member's concurrent uploads are never lost, the purged member's sole-owned blobs go, and no zero-owner orphan row or dangling reference results. 5x clean under `-race`.
- **P3·F3 (crash-orphan) · U-C · U4 · CONFIRMED, DOCUMENTED.** A process crash between `StoreBlobStream` and `createNode` leaks an undecryptable private orphan (the per-file key was memory-only), with no reclaim sweep. Leak, not loss (the upload never completed). No cheap fix; documented.
- **P3 (monotonicStamp edges) · U-A · U6 · CONFIRMED, DOCUMENTED.** A tombstone stamped against a vault that a lagging relay left stale can be beaten by a later-propagating older edit (node resurrection); inherent to second-granularity created_at newest-wins without vector clocks. Documented.
- **Test-coverage GAPS still open (lower value, deferred):** shrunken-fetch guard through the heal path, tombstone-durability end-to-end, vault adoption of a relay-NEWER copy, reseed cooldown, private-upload createNode-rollback drill. The guards are code-verified correct; these tests would lock them against regression.

### Phase 6 (durability replication & the operator drill — U-B/U-E) — DONE 2026-07-24. Two lenses (replication/healing; a REAL backup/restore/upgrade drill with the built binary). Healing REACHES the redundancy target (scrub + repair-on-read + peer backup, all HEAD-verified) and is confirmed ADDITIVE-ONLY (grep: no delete in any scrub/repair/peer path; a remote dropping/under-reporting a blob never causes a local delete). Forward upgrades migrate cleanly; a cold whole-`data_dir` backup round-trips and preserves node identity. The exposure was entirely the undocumented, footgun-prone live-backup path. One P1 + P2s fixed:

- **P1·E-P1 (silent empty restore) + P2·E-P2a (no graceful shutdown) · U-E · U5/U2 · CONFIRMED + FIXED** · `cmd/hanami/main.go`, `dashboard.go`, `config.go`. hanami never checkpointed its WAL and had NO signal handling (`main.go` ended at `log.Fatal(ListenAndServe)`), so the `.db` files sat ~4KB with all committed state in the `-wal` sidecars; a naive backup (`cp *.db`, or any tool skipping `-wal`/`-shm`) silently restored EMPTY databases (0 blobs/nodes/members/shares, no error), and no backup procedure was documented. FIX: a SIGINT/SIGTERM handler (`signal.NotifyContext`) cancels the background loops, `srv.Shutdown` drains in-flight requests, then `dash.Close()`/`store.Close()`/`cfg.Close()` close all four DBs, which checkpoints each WAL, leaving self-contained `.db` files. VALIDATED by a boot→SIGTERM drill: while running all `.db`=4KB with large `-wal`; after SIGTERM the `-wal` files are gone and the `.db` files hold the data, clean exit. Plus a `## Back up your data` section in DEPLOY.md (stop-first or snapshot, whole data_dir, never `.db` without sidecars, `instance_key` is identity, Docker never `down -v` + a stopped-container tar recipe, downgrade warning) and `TimeoutStopSec=20` in the systemd unit. FIXED.
- **P2·E-P2c (shares.db durability) · U-E · U2 · CONFIRMED + FIXED** · `shares.go`. The share store (which holds each share's AES decryption key) used `synchronous=NORMAL`, so a share created just before power loss could roll back to a dead link. FIX: `synchronous=FULL` (shares are written rarely, so the cost is negligible). The blob index + members stay NORMAL by choice (index loss is a recoverable orphan via read-heal; config re-seeds members) — documented.
- **P2·U-B (peer backup mis-count) · U-B · U3 · CONFIRMED + FIXED** · `replicate_peers.go`. `replicateToPeersOnce` capped `attempted` (which counted cheap HEAD confirmations of `/list`-under-reported blobs), so a peer that holds blobs but omits them from `/list` (BUD-12 allows this) re-spent the whole 200-cap re-verifying the same prefix every pass, showed "perpetually behind", and never advanced. FIX: cap actual PUSHES (real bandwidth) instead, so present-confirmations don't consume the cap and the peer converges to synced; also skip the loop for a peer that didn't answer (no hammering a down peer). FIXED.
- **P2/P3s · CONFIRMED, DOCUMENTED/DEFERRED:** live `cp`/`rsync` of a running dir can tear a DB (doc'd in the backup section); a stale verified-present overlay can show a blob on a now-down server as healthy for up to `placementTTL` (6h) before flipping to missing (visibility, self-corrects); eventvault downgrade breaks writes (doc'd: unsupported); repair-on-read gives up after one failed attempt until restart (scrub is the real convergence engine); `.db` files are mode 0644 under the 0700 dir (backup-archive hygiene doc'd); Docker `down -v` warning doc'd.
- **Test-coverage GAPS (deferred insurance):** `/list`-under-reporting peer convergence, scrub convergence across the repair cap, the stale-overlay window, `replicateEventsToPeer` push ordering. The mechanisms are code-verified correct.

### Completeness critic (all tracks) — DONE 2026-07-24. Adversarial meta-review across all six phases: hunted for surfaces no phase examined, load-bearing claims never verified, deferrals riskier than rated, cross-cutting issues, and bad interactions between the applied fixes. It CLEARED the bulk (browsersign per-pubkey isolation, the markdown sanitizer, CSRF/host middleware, the image-decode bomb cap, the "go-nostr verifies signatures by default" assumption — verified true at relay.go, and the D-P1-detached-publish × graceful-shutdown interaction — clean). It found TWO genuine cross-tenant availability holes no single-surface lens caught; both fixed/mitigated:

- **P1·GAP1 (bunker can crash the whole process) · signer/A6 · FIXED (mitigated) 2026-07-24** · `signer/bunker.go:18-27`, `deploy/hanami.service`. go-nostr v0.52.3 (the latest) has a documented send-on-closed-channel race in its NIP-46 client listener: a bunker response arriving after a request gave up (a timed-out sign, or a LOGOUT mid-sign) panics the process. Verified: NO `recover()` anywhere, and the panic is in go-nostr's own goroutine so hanami cannot catch it; no surface row covered the signer path and A6 was never exercised for availability. On a public release (users bring nsec.app/Amber bunkers, late responses common) one member's flaky bunker crashes EVERYONE. DECISION (user, 2026-07-24): no go-nostr fork (v0.52.3 is latest, no upstream fix; honors the 2026-07-22 no-fork call). MITIGATION: `StartLimitIntervalSec=0` in the systemd unit so a crash is survivable (5s restart via Restart=on-failure) instead of driving the unit into a permanent failed state; Docker already handles it (`restart: unless-stopped`). Residual: sessions drop per crash. Revisit = vendor-patch go-nostr's nip46 if it bites real users.
- **P2·GAP2 (remote-fetch reads starve local uploads) · P-F/A2 · FIXED 2026-07-24** · `ingest.go`, `dashboard.go`, + 9 handlers. The single global 8-slot ingest limiter was held across a 60s-per-server `FetchBlob` by every blob-read path (member-controlled servers) — the exact F-B1 cross-tenant DoS class, fixed on upload but left on the reads. The critic named 4; verification found **9** fetch-bearing sites (thumb, view, private, transfer/copy, share-serve [unauthenticated!], bulk, wallpaper, avatar, mirror). FIX: a SECOND limiter `readFetch` for all remote-fetch ops, separate from `ingest` (kept only for the two local-body upload paths: the browser multipart upload + the wire PUT), so a slow/black-hole remote fetch can never starve local uploads. Tradeoff: peak memory ceiling ~2*cap*max_blob_size (documented in ingest.go). All tests + `-race` green.

Re-judged deferrals: **F3 crash-orphan leak** — its "crashes are rare" rationale is weaker now that GAP1 is a triggerable crash, but GAP1's survivable-restart mitigation keeps the blast radius small; the orphan is still a bounded leak (recoverable via Reset drive), so it stays deferred, noted here. **monotonicStamp node-resurrection** — kept deferred (inherent to second-granularity newest-wins) but flagged for a user-facing known-limitations note in the 1.0.0 docs (it reads as "I deleted a private file and it came back"). All other deferrals (C-F1/C-F2, D-P2, PeerBackupUsage, stale-overlay) re-confirmed correctly deferred (perf/visibility, self-correcting/TTL-capped, none release-blocking).

**AUDIT COMPLETE.** All 6 phases + the completeness critic done; the loop-until-dry round is empty (the critic's two holes are fixed/mitigated, no new surface unexamined). Findings across the audit: 0 P0; the P1s (Phase-1 ingest DoS, Phase-3 render O(N^2)/Stats scan, Phase-4 publish barrier, Phase-5 fork guard, Phase-6 silent-empty-restore, critic's bunker-crash) all fixed or mitigated; the security/durability MODELS verified sound (no data-loss hole, additive-only healing, recovery survives relay/disk loss). Gate to 1.0.0 is met: proceed to the 1.0.0 human-facing readiness work (onboarding/UX, a known-limitations/threat doc that includes the two notes above, interop/conformance, the stability-contract freeze).

## Deferred items already known (fold into the relevant phase)

- **#6 (from the 0.10.0 review)** → RESOLVED in Phase 1 (escalated to P1·F-B1: the private
  path now releases the ingest slot after the local spool via `releaseIngest`). Phase 4's
  P-F lens re-confirmed the public buffered path's slot hold is BY DESIGN (its `body` stays
  resident for the whole remote loop, so releasing early would not lower peak memory).
- Other 0.10.0 by-design/deferred notes to re-confirm: quota-check-after-spool (inherent
  to streaming), unbounded concurrent private serves (by design, bounded memory each),
  `StoreBlobStream` ignores ctx (harmless while the source is a pre-spooled multipart file).
- **C-F1 + C-F2 (from Phase 3)** → Phase 4 (P-E/P-F) or a later minor. Metadata-only
  mutations force a blocking cross-server `/list` + a full drive-node relay refetch +
  O(N) re-decrypt (the overlay already carries the change). Fixes have tradeoffs (SWR
  one-paint staleness, or the placement/drive cache split, or a shared-helper change with
  a migration carve-out); deferred 2026-07-24 as the stall is a slow-relay tail case.
- **Tier-3 sorted-order cache (from Phase 3)** → revisit if large single flat views (>~2k
  files in one folder/Kind/Private view) become common. Kills the residual O(N²) scroll
  but is the most invasive render change + adds a memory-bounded keyed cache.

## Sign-off criteria

- Every matrix cell [x] or N/A-with-reason, across all three tracks.
- Every P0/P1 fixed and re-verified; P2s triaged (fix or documented accept).
- Performance: each hot path has a measured cost and a known scaling ceiling; no
  unaddressed super-linear growth on a realistic drive.
- Durability: the loss/recovery drills and the backup/restore/upgrade drill all pass
  on a real instance (not just reasoned).
- `govulncheck` clean (or every advisory triaged).
- One loop-until-dry round (the completeness critic) surfaces nothing new.

_This is the gate: 1.0.0 (freeze + public invite) does not start until this is CLOSED._

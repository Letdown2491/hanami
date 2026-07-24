# hanami 0.11.0 audit (whole-codebase: security + performance + durability)

Status: PLANNED 2026-07-24. Scaffold + coverage matrix only; the review has NOT run
yet. This doc is both the METHOD and the running COVERAGE RECORD: as the audit runs,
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
| S1 | Public Blossom wire (GET/HEAD/upload/media/mirror/delete/list) | blossomguard, `mirror.go`, khatru wrap | D1 D5 D8 D4 | [ ] |
| S2 | Sessions / auth / CSRF / host-guard / sign-in / nonces | `session/`, `csrf.go`, `auth.go`, `nonces.go` | D1 D6 D7 | [ ] |
| S3 | Peer federation + event vault | `peer_events.go`, `replicate_peers.go`, `peers/`, `eventvault/` | D1 D2 D3 D8 D7 | [ ] |
| S4 | Encrypted drive + app-data + DK | `drive.go`, `drive_adapt.go`, `appdata*.go`, DK lifecycle | D3 D2 D7 D10 | [ ] |
| S5 | **Streaming private blobs (NEW since 0.9.0)** | `privblob.go`, `privateupload.go`, `private.go`, `blobstore.StoreBlobStream`, `blossom.UploadStream` | D3 D8 D10 D2 | [ ] |
| S6 | Bloom migration | `drive_migrate.go` | D5 D3 D2 D7 D10 | [ ] |
| S7 | Share links (bearer + npub-gated, incl. new streamed serve) | `shares/`, `share.go`, `sharefolder.go` | D1 D3 D7 D6 | [ ] |
| S8 | Upload / resize / thumb / zip pipelines | ingest path, `imgresize.go`, `thumb.go`, folder-zip | D5 D8 D4 | [ ] |
| S9 | Dashboard mutation handlers (`/app/*`) | delete, move, rename, adopt, pin, folder ops | D1 D2 D5 D6 D10 | [ ] |
| S10 | Outbound / SSRF surface | `netguard`, `blossom` client, avatar/proxy, peer client, replication | D4 D7 | [ ] |
| S11 | Templates / rendering | all `*_template.go`, `html/template` usage | D6 D7 | [ ] |
| S12 | Config / startup / defaults / secrets at rest | `config/`, instance key, data-dir stores | D9 D1 D7 | [ ] |
| S13 | Dependencies | `go.mod`, `govulncheck` | D9 | [ ] |

### Performance surfaces (T-P)

| # | Surface | Key files | Dominant dims | Cov |
|---|---------|-----------|---------------|-----|
| P-A | Render / hydrate path | `doHydrate`, `driveModel`, `cachedView`, library.Load | P1 P2 P4 | [ ] |
| P-B | Drive tree assembly + node fetch | `loadDriveTree`, `cachedDriveNodes`, drive.Tree build | P1 P2 P3 | [ ] |
| P-C | `/list` + blob serve (public + streamed private/share) | `library.Load`, `FetchBlob`, `SegmentReader` serve | P1 P6 P3 | [ ] |
| P-D | Relay fetch fan-out | `FetchMany`, discovery, app-data, timeouts/dedup | P3 P2 | [ ] |
| P-E | Caches | view cache, pubMeta, kindCounts, serverCounts, invalidation | P4 P5 | [ ] |
| P-F | Concurrency / limiter / DB serialization | `d.mu`, `ingest` (#6), goroutines, MaxOpenConns=1 | P5 P7 | [ ] |
| P-G | SQLite / blobstore scans | blobstore queries, `store.All`, usage tallies, eventvault | P7 P2 | [ ] |

### Durability surfaces (T-D)

| # | Surface | Key files | Dominant dims | Cov |
|---|---------|-----------|---------------|-----|
| U-A | Eventvault system-of-record + reseed | `eventvault/`, `vault.go`, read-heal, reseed | U1 U6 | [ ] |
| U-B | Scrub / replication / peer-backup / Sunset repair | `scrub.go`, `replicate_peers.go`, durability driver | U3 U2 | [ ] |
| U-C | Blobstore refcount / delete / quota | `blobstore/`, Release, DeleteBlob, StoreBlobStream | U4 | [ ] |
| U-D | Recovery drills | relay-loss / server-loss / crash-mid-write / fresh-disk | U2 U1 U4 | [ ] |
| U-E | Backup / restore / upgrade drill | whole `data_dir`, schema migration, downgrade | U5 | [ ] |
| U-F | Consistency / reconciliation | newest-wins, vault↔relay, peer no-split-brain | U6 U4 | [ ] |

## Execution phases (run in order; fix/settle findings before the next)

Worked in risk/cost-clustered phases so findings are actionable incrementally. Each
phase: map → deep pass → adversarial-verify (or measure) each finding → report → fix →
next. The completeness critic reconciles across all phases + tracks at the end.

- [ ] **Phase 1 — Security of the new blob path.** S5, S7, S4, S6. The code the 0.9.0
  review never saw: streaming segmented AEAD, spool-to-store, share serve, DK, migration.
  Re-confirm the 0.10.0 four-lens findings stayed fixed. Dominant D3 D10 D2 D8.
- [ ] **Phase 2 — Security regression sweep of the rest.** S1, S2, S3, S8-S13. Re-run
  the 0.9.0 phases over anything that changed since; govulncheck (S13). Dominant D1 D2 D4 D6 D9.
- [ ] **Phase 3 — Performance hot paths & caches.** P-A, P-B, P-C, P-E. Per-request cost
  and cache behaviour on the render/serve paths. Dominant P1 P4 P6.
- [ ] **Phase 4 — Performance at scale & contention.** P-D, P-F, P-G. Large-drive scaling,
  relay fan-out, lock/limiter/DB contention (incl. #6), full-store scans. Dominant P2 P5 P7.
- [ ] **Phase 5 — Durability integrity & recovery.** U-A, U-C, U-D, U-F. Eventvault as
  system-of-record, refcount/delete, and the loss/recovery drills. Dominant U1 U2 U4 U6.
- [ ] **Phase 6 — Durability replication & the operator drill.** U-B, U-E. Scrub/
  replication/heal reach target redundancy; a real fresh-operator deploy + backup/
  restore/upgrade drill (binary AND docker). Dominant U3 U5.
- [ ] **Completeness critic (all tracks).** Which surface × dimension × actor × scale ×
  failure-mode was skipped? Its output is the next round. Loop until a round is empty.

## Findings log

Fill during the audit. Each: ID · track · surface · dimension · (actor/scale/failure) ·
severity (P0/P1/P2/P3) · file:line · scenario · fix · verify verdict.

_(empty — audit not started)_

## Deferred items already known (fold into the relevant phase)

- **#6 (from the 0.10.0 review)** → Phase 4 (P-F). The upload handler holds one ingest
  slot across the streaming remote-upload network phase (up to `uploadTimeout` 120s/server);
  8 slow uploads can stall other ingest-gated ops. Candidate fix: release the slot after
  the local spool (once-guarded); trade-off: drops the concurrency bound during the
  network phase. Decide here.
- Other 0.10.0 by-design/deferred notes to re-confirm: quota-check-after-spool (inherent
  to streaming), unbounded concurrent private serves (by design, bounded memory each),
  `StoreBlobStream` ignores ctx (harmless while the source is a pre-spooled multipart file).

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

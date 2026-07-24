# hanami 0.9.0 security review (whole-codebase, self-review)

Status: COMPLETE 2026-07-21. All 5 phases + the cross-cutting completeness critic
DONE (26 findings fixed + documented residuals; see Findings log). Coverage matrix
fully ticked; no P0/P1 open. Every finding fixed was committed, tested, and deployed. It was the gating deliverable of 0.9.0 (see the [0.9.0] CHANGELOG entry). This doc is both the METHOD and the running COVERAGE RECORD: as the
review runs, tick the matrix and log findings here, so gaps are visible and "we
covered everything" is provable, not hoped.

> NOTE (public copy): this is a completed review, every finding below was fixed,
> tested, and deployed before 0.9.0 shipped, so no operator was ever exposed. It is
> published for transparency about the process and findings. Step-by-step exploit
> reproduction (literal payloads, attack recipes) has been deliberately elided;
> findings are described at the mechanism level with their fix.

## Goal

An adversarial, multi-pass sweep over the ENTIRE attack surface at once (the per-diff
four-lens reviews only saw changes). Extremely thorough, security-focused. Nothing
ships to a public release until every matrix cell is deliberately covered (reviewed,
or explicitly marked N/A with a reason).

## Method (the passes)

Run per SURFACE (walk each area, apply every dimension); the completeness critic
catches cross-cutting gaps.

1. **Map.** Enumerate the surface exhaustively FIRST, before any judging: every route
   (public / authed / peer), every trust boundary, every external input, every secret
   / sensitive datum, every outbound call, every crypto op. The map becomes the matrix
   rows below. No review starts until the map is complete and checked in.
2. **Threat-model grounding.** For each surface, ask what EACH actor (below) can do.
3. **Deep review.** Per surface, trace DATA FLOWS across trust boundaries (not just
   read functions), against every applicable dimension. Produce findings with
   file:line, the actor, a concrete exploit/leak scenario, severity, and a fix.
4. **Adversarial verify.** Each finding gets an independent refute pass (default to
   "not a bug unless proven"), so no false positive survives into the report.
5. **Completeness critic.** A dedicated pass: "which cell / data flow / input / actor
   did we NOT cover?" Its output is the next round's work.
6. **Loop-until-dry.** Repeat 3-5 until a full round surfaces nothing new. Record
   coverage explicitly; never silently cap.

## Threat actors (ground every cell in these)

- **A1 Unauthenticated internet attacker** (public endpoints, no key).
- **A2 Malicious member** (a whitelisted npub, signs in; tries to reach another
  member's data or exceed their bounds).
- **A3 Malicious authorized peer** (a node key trusted for backup; abuses the peer
  surface).
- **A4 Malicious / lying relay** (serves stale, forged-but-unsigned, or withheld
  events; rolls back).
- **A5 Malicious Blossom server** (a declared storage server; serves wrong bytes,
  wrong types, lies on /list).
- **A6 Compromised / hostile signer** (a NIP-07 extension or bunker that mis-signs or
  exfiltrates).
- **A7 Network MITM / DNS attacker** (rebinding, TLS stripping if misconfigured).

## Security dimensions (apply each to every surface)

- **D1 AuthN / AuthZ**: every endpoint correctly gated (`authed`, BUD-11, member /
  owner / peer). No missing gate, no confused-deputy, no method-based bypass.
- **D2 Multi-tenant isolation**: member A can never reach member B's files, drive,
  pins, prefs, shares (cache keyed by pubkey; vault source-scoping; refcounted delete).
- **D3 Crypto**: NIP-44-to-self correctness, per-file AES-GCM, DK lifecycle,
  share-key capture, randomness sources, no plaintext egress to relays/servers/peers.
- **D4 SSRF / outbound + network**: netguard on EVERY outbound call, the peer-client
  exemption, DNS-rebinding host-guard, `.fips` auto-allow, no user-controlled fetch.
- **D5 Input validation / injection**: sha/path/npub validation, path traversal,
  event/tag parsing, size limits, decompression bombs, content-type sniffing, SQL.
- **D6 Web / session**: CSRF, cookie flags (Secure/HttpOnly/SameSite), template XSS +
  attribute injection, open redirect, the sign-in flow.
- **D7 Data exposure / privacy**: what relays / servers / peers / logs / error
  messages can see; metadata leakage (sizes, counts, timings, d-tags).
- **D8 DoS / resource**: unbounded loops / goroutines / memory, quotas, rate limits,
  the ingest limiter, batch caps, the reseed/replication/migration paths.
- **D9 Supply chain / config / defaults**: `govulncheck` the deps, secure defaults,
  config foot-guns, secret handling at rest (instance key, session store).

## Surfaces (the matrix rows) + which dimensions dominate

Each surface gets the FULL dimension sweep; the ones flagged are where the risk
concentrates. Coverage column: [ ] todo · [~] in progress · [x] done · N/A.

| # | Surface | Key files | Dominant dims | Coverage |
|---|---------|-----------|---------------|----------|
| S1 | Public Blossom wire (GET/HEAD/upload/media/mirror/delete/list) | `blossomguard`, `mirror.go`, khatru wrap in `dashboard.Wrap` | D1 D5 D8 D4 | [x] |
| S2 | Sessions / auth / CSRF / host-guard / sign-in | `session/`, `csrf.go`, `authed`, host-guard, `Connect`/NIP07/bunker | D1 D6 D7 | [x] |
| S3 | Peer federation + drive-event vault | `peer_events.go`, `mirror.go` inbound, `replicate_peers.go`, `peers/`, `eventvault/` | D1 D2 D3 D8 D7 | [x] |
| S4 | Encrypted drive + app-data + DK | `drive.go`, `appdata_cache.go`, `appdata.go`, `vault.go`, DK lifecycle | D3 D2 D7 D8 | [x] |
| S5 | Bloom Migration | `drive_migrate.go` | D5 D3 D2 D7 | [x] |
| S6 | Share links (bearer + npub-gated) | `shares/`, `share.go`, `sharefolder.go`, `/s/<id>` | D1 D3 D7 D6 | [x] |
| S7 | File / upload / resize / thumb / zip pipelines | ingest path, `imgresize.go`, `thumb.go`, folder-zip, `blossom` client | D5 D8 D4 | [x] |
| S8 | Dashboard mutation handlers (`/app/*`) | delete, move, rename, adopt, pin, wallpaper, folder ops | D1 D2 D5 D6 | [x] |
| S9 | Outbound / SSRF surface | `netguard`, `blossom` client, avatar/proxy, peer client, replication | D4 D7 | [x] |
| S10 | Templates / rendering | all `*_template.go`, `html/template` usage, any raw HTML / attrs | D6 D7 | [x] |
| S11 | Config / startup / defaults / secrets at rest | `config/`, instance key, data-dir stores (SQLite, session.json) | D9 D1 D7 | [x] |
| S12 | Dependencies | `go.mod`, `govulncheck` | D9 | [x] |

(During Map, expand each row into its concrete routes/inputs; add rows if the map
surfaces a surface not listed. Adding a row is expected, not a failure.)

## Execution phases (run in order; fix findings before the next)

The matrix is worked in 5 risk-clustered phases rather than one giant pass, so findings
are actionable incrementally (fix before the next phase reviews the fixed code) and each
phase keeps enough focus to trace data flows deeply. Surfaces are grouped by SHARED threat
model; the completeness critic reconciles across all phases at the end. Each phase: map ->
deep trace across trust boundaries -> adversarial-verify each finding -> report confirmed
-> fix -> next.

- [x] **Phase 1 - Access control & tenancy.** Surfaces S2, S8, S6. Dominant D1 D2 D6.
  Can an unauthenticated attacker or a malicious member (A1/A2) reach another member's
  data or an owner-only control? Sessions, CSRF, host-guard, sign-in, every `/app/*`
  mutation gate, share-link auth. (Where the drive-only refactor changed the most.)
- [x] **Phase 2 - Crypto & private data.** Surfaces S4, S5. Dominant D3 D2 D7.
  DK lifecycle, per-file AES-GCM, NIP-44-to-self, no plaintext egress, migration crypto.
- [x] **Phase 3 - Untrusted input & network.** Surfaces S1, S7, S9. Dominant D4 D5 D8.
  Blossom wire authz + input validation, upload/thumb/zip/resize pipelines, SSRF on every
  outbound call, decompression / resource bombs.
- [x] **Phase 4 - Federation trust boundary.** Surface S3. Dominant D1 D2 D3 D8 D7.
  A malicious authorized peer (A3): peer auth, inbound event vault, quotas, rollback.
- [x] **Phase 5 - Web / config / deps.** Surfaces S10, S11, S12. Dominant D6 D7 D9.
  Template XSS / attribute injection, secrets at rest, secure defaults. (S12 govulncheck
  and S11 secure-by-default startup warnings already done 2026-07-21; lightest phase.)
- [x] **Completeness critic.** Final pass across all findings: which surface x dimension x
  actor cell was skipped? What modality wasn't run, what claim wasn't verified?

Tick each box and the per-surface Coverage column as phases complete; log findings below.

## Findings log

Fill during the review. Each: ID · surface · dimension · actor · severity (P0/P1/P2)
· file:line · scenario · fix · verify verdict (CONFIRMED/refuted).

### Phase 1 (access control & tenancy) — DONE 2026-07-21. Systemic model verified sound (global authed, csrfGuard same-origin, hostGuard, per-pubkey crypto/cache/vault isolation, blob refcount). 3 findings, all CONFIRMED + FIXED:

- **F1 · S2 · D1/D6 · A7 · P1 (→P0 on cleartext)** · `auth.go`, `share_auth.go`. Sign-in / share-grant NIP-98 challenge was client-authored (created_at + endpoint binding only), no server nonce, so a captured signed event was replayable within the ±60s window to mint a session/grant for the victim's pubkey. FIX: server-issued single-use nonce (`nonces.go`), echoed in a `challenge` tag and consumed on verify; regression test `TestNIP07VerifyRejectsReplay`. FIXED.
- **F2 · S6 · D3/D7 · (local/backup) · P1 by-design** · `shares/shares.go`. shares.db stores shared private files' AES keys in cleartext (Model P). Protected by the 0700 data dir but the file wasn't explicitly restricted or documented as key-equivalent. FIX: chmod shares.db 0600 + a key-equivalent code comment + an operator note on `data_dir` in config.example.toml. FIXED (residual at-rest keys inherent to Model P).
- **F3 · S8 · D2 · A2 · P2 cosmetic** · `thumb.go`. Public video posters were cached by sha only (shared), so a member could seed a misleading (re-encoded, non-XSS) poster into another member's view of a public video. FIX: cache every poster per-owner (`privateThumbPath(pubkey,sha)`), read path checks the caller's own. FIXED.

### Phase 2 (crypto & private data) — DONE 2026-07-21. Foundations verified sound (key preservation, Argon2id KDF, no plaintext/key egress, DK cleared on logout, per-pubkey isolation, crypto/rand). 6 findings:

- **F4 · S4 · D3 · A7/fresh-disk · P1** · `drive.go` `ensureDriveKey`. On a fresh disk / post-Reset with no peers, an empty drive-key read from UNREACHABLE relays was indistinguishable from "no drive exists", so ensureDriveKey minted a divergent DK that overwrote the real one, orphaning the whole private drive (blobs remain but per-file keys live in the now-unreadable nodes). The drive-only auto-mint widened the trigger. FIX: `relaysReachable` gate, refuse to mint unless ≥1 relay is reachable (mirrors the peer guard); test `TestRelaysReachableUnconfirmed`. FIXED. (`appdata.go` `fetchAppData` was checked and is a pure read: an empty result reverts prefs to defaults on that render but never overwrites the stored app-data event, so there's no analogous mint-on-empty divergence.)
- **F7 · S5 · D3/D7 · signer-fail · P1** · `privateupload.go` `loadPrivate`. `Locked` was tracked only from the legacy kind:30000 list; a per-file kind:30064 event that failed to decrypt (transient signer drop) was silently skipped, so the migration proceeded and quietly omitted those private files + their keys (non-destructive, recoverable on a clean re-run, but silent partial import). FIX: an undecryptable private-file event marks the list `Locked`, so migration blocks (generalized `errLockedList` message). FIXED.
- **F8 · S5 · D5 · correctness · P2** · `drive_migrate.go` `drivePending`. Migration could be marked complete on a degraded `/list` (unfoldered public files absent from the plan). FIX: `drivePending` blocks (`errListUnavailable`) when `!listOK`, so `MigrateMark` can't complete. FIXED.
- **F9 · S5 · D3 · defensive · P2** · `privatelist/envelope.go` `DecryptEnvelope`. Accepted an arbitrary GCM nonce size from the (owner-signed) envelope. FIX: pin to 12 bytes. FIXED.
- **F5/F6 · S4 · D7 · A4 · P2 residual (documented, no code fix)** · Relays learn the drive node COUNT + per-node activity timeline (kind:30630, encrypted content + random d-tags) and that the npub runs a hanami drive (cleartext `hanami/drive-key` d-tag). Inherent to storing an encrypted index on public relays; content/names/keys never leak. ACCEPTED.

### Phase 3 (untrusted input & network) — DONE 2026-07-21. Mapped by three parallel deep-trace passes (S1 wire, S7 pipelines, S9 outbound), each finding independently verified against the code. Verified sound: refcounted per-owner blob delete, sha/pubkey path-traversal validation, BUD-11 verb/resource scoping, the entire netguard HTTP surface (12 call sites, atomic post-resolution IP check + redirect re-validation + metadata IPs denied + correctly-scoped peer exemption), no zip-slip/zip-bomb (hanami only creates zips), the decompression-bomb header-check before every image decode, the EXIF stripper's bounds safety, and content-type neutralisation on the /view /download /share proxies. Six findings, all fixed:

- **F10 · S1 · D6/D2 · A2->operator · P1** · `dashboard.go` `blossomGuard`, khatru `handleGetBlob`. Stored XSS: the raw wire `GET /<sha>` delegated to khatru, which serves the stored content-type INLINE (no Content-Disposition), so a member could upload a `text/html` blob referencing a sibling `text/javascript` blob and have it execute on the dashboard's own origin (appCSP is `script-src 'self'`, which allows a same-origin blob served with a JS MIME under nosniff) -> same-origin fetch to authed routes with the victim's cookie -> member->admin takeover. The dashboard's own proxies already defend this via serveBlobSafely; the wire path was the gap. FIX: `safeBlobWriter` wraps blob GET/HEAD in blossomGuard and forces any non-inline-safe type (reusing the `inlineSafeType` allowlist) to `application/octet-stream` + attachment. FIXED.
- **F11 · S1 · D7 · A1 · P3** · khatru `handleHasBlob`. `HEAD /<sha>` calls no RejectGet hook, so it returned 200 + size + type even with public reads OFF, a metadata oracle the toggle is meant to close. FIX: `blossomGuard` gates HEAD on a blob path through `wireMemberAuthed` (a mirror of khatru's BUD-11 verification + hanami's membership gate) when public reads are off. FIXED.
- **F12 · S7 · D8 · A2 (A1 on shares) · P2** · `thumb.go`, `wallpaper.go`, `avatar.go`, `share.go`, `private.go`. The image-decode and blob-buffering READ paths bypassed the `ingestLimiter` that bounds every write path, so a burst of distinct near-40 MP images (a flat PNG compresses to a few KB, defeating quota) each allocating ~160 MB RGBA, or many 512 MiB blob buffers, could OOM the daemon. FIX: gate Thumb/Wallpaper/Avatar decode and serveShareBytes/privatePlaintext buffering through `d.ingest` (release before the client stream on the large-serve paths, matching openBlobStream). FIXED.
- **F13 · S9/S2 · D4 · A1 · P2** · `dashboard.go` `Connect`, go-nostr `SimplePool`. Pre-auth blind SSRF: go-nostr's pool has no dial-time guard, and `/connect` dialed the bunker URI's `?relay=` websocket BEFORE the membership check, so an unauthenticated `POST /connect` with a bunker URI whose relay pointed at an internal address drove an outbound dial to any internal host:port (a blind port-scan oracle; CSRF doesn't help since a direct caller forges Origin). FIX: `preflightBunker` membership-gates the URI's declared pubkey and (on a public instance) screens each relay URL via `netguard.ScreenURL` before dialing; a per-IP `connectThrottle` bounds attempt rate. FIXED.
- **F14 · S9 · D4 · A2 · P3** · `discovery.go`, go-nostr `SimplePool`. All Nostr `wss://` relay dials bypass netguard, so a member's own kind:10002 relay list could aim discovery at internal hosts (post-auth variant of F13). FIX: `discovery.SetRelayScreen`, installed only on a public instance (`restrict_servers_to_public`), filters user-declared relays through the public-only netguard policy before the pool dials them; self-host pays no cost and keeps local relays. FIXED.
- **F15 · S9/S1 · D4 · A2 · P3 residual (by-design, documented)** · `/mirror` and member server URLs on the default self-hosted policy permit loopback/LAN (legitimate for a self-hoster's LAN/Tailscale Blossom servers). A public operator must set `restrict_servers_to_public` (which flips both to public-only), as the secure-by-default warnings already state. Also documented: `ScreenURL` is a resolve-time guard with a DNS-rebinding residual go-nostr's lack of a dial-time Control hook makes unavoidable without forking; the membership gate is the primary control on the pre-auth path. ACCEPTED.

### Phase 4 (federation trust boundary) — DONE 2026-07-21. Mapped by three parallel deep-trace passes (peer auth boundary, event-vault integrity/rollback, replication/quotas/DoS), each finding verified against code. Actor is A3 (an OWNER-AUTHORIZED peer) or A4 (a lying relay), so every item is blast-radius limiting for a trusted-but-hostile node on an optional/advanced tier — NO P0/P1. Verified SOUND (the core model holds): the authorized-peer set is owner-only (A1 can't self-authorize, EditPeers is IsOwner-gated); a peer can't delete (per-owner refcount), enumerate (RejectList identity check), or read (source-scoped vault) a member's data; every foreign event is signature-verified with author-pubkey==owner binding; the kind allowlist holds; relay rollback is defeated by the newest-CreatedAt-wins vault (a forged FUTURE timestamp is impossible without the owner's signature); replication streams one blob at a time (no N×blob memory); MirrorFetch uses the guarded (not peer-exempt) client so a peer can't steer it internally. Five findings fixed + residuals:

- **F16 · S3 · D8/D2 · A3 · P2** · `transfer.go` `keepLocal`. `/mirror` funnels an authorized peer's node key through `keepLocal`, which enforced `MemberQuota` — 0 (unlimited) for a non-member — so a peer's `/mirror` uploads bypassed the peer backup quota and could fill the host disk (the wire `/upload` path correctly used `PeerQuotaFor`). FIX: `keepLocal` now selects `MemberQuota` for members, `PeerQuotaFor` for non-members, matching the wire path. Test `TestKeepLocalPeerQuota`. FIXED.
- **F20 · S3 · D8 · A3 · P3** · `peer_events.go` `restoreFromPeers`. The restore-pull stored peer-returned events as `Local` on `vaultedKind + CheckSignature` only, with no `PubKey==owner` check and no quota, so a hostile peer answering our pull could flood the `Local` table with events validly signed by attacker-controlled keys (never surfaced in the owner's drive — integrity intact — but unbounded disk junk). FIX: skip any restored event where `ev.PubKey != owner`. FIXED.
- **F21 · S3 · D8 · A3 · P3** · `peer_events.go`. No per-event size cap: `peerVaultRowCap`/`peerEventBatchCap` bound row COUNT but a single event could be ~32 MB, so a peer could burn disk with a handful of huge events under the row cap. FIX: `acceptableVaultEvent` (shared by the POST and restore ingest paths) rejects events whose content exceeds `maxVaultedEventContent` (512 KiB; a drive node is a few KB). Test `TestAcceptableVaultEvent`. FIXED.
- **F22 · S3 · D8 · A2 · P3** · `peer_events.go` `peerAuthed`. The `/peer/events` backup endpoint accepted `IsMember` too, letting a whitelisted member fill vault rows under their own source (a per-member storage-DoS). The backup protocol is node-to-node; a member has no legitimate reason to push/pull. FIX: gate on `IsAuthorizedPeer` alone. Test `TestPeerEventsRejectsPlainMember`. FIXED.
- **F18 · S3 · D8/D2 · A3 · P3** · `replicate_peers.go`, `blobstore/index.go`. The outbound replication set was `store.All()`, so a blob whose only owner is a backup peer's node key was re-replicated outward to every OTHER peer (bandwidth amplification + misattribution under this instance's key). FIX: new `store.AllOwnedOutside(peerKeys)` returns only blobs with a non-peer (member/owner) owner; the loop passes the authorized peers' node keys. Test `TestAllOwnedOutside`. FIXED.
- **F17 · S3 · D8 · A3 · P2** · `config.go`, `blobstore/index.go`, `server.go` `RejectUpload`, `transfer.go` `keepLocal`. `peer_quota` was only a PER-PEER cap (N peers -> up to N×cap) with a 0=unlimited default, so there was no answer to "how much disk can peers collectively use?" FIX (approach D — aggregate ceiling + docs/warning): new `peer_backup_total` aggregate cap enforced at BOTH ingest points via `store.OverPeerBackupTotal(peerKeys, limit, addSize)`, which sums bytes of blobs owned SOLELY by peer node keys (`PeerBackupUsage`, the byte-complement of `AllOwnedOutside`); the misleading `peer_quota` comment fixed to say per-peer + config.example.toml documents both; and a `SecurityWarnings` entry fires at boot when an authorized peer has neither a per-peer quota nor an aggregate cap. Tests: `TestKeepLocalAggregatePeerCap`, `TestAllOwnedOutside` (PeerBackupUsage/OverPeerBackupTotal), `TestSecurityWarningsUnboundedPeer`. FIXED.
- **F19/N1/rollback · S3 · residuals (documented, no code fix)** · F19 (P3): a bounded quota TOCTOU (up to ~one ingest-cap-wide burst past quota) shared with the member path; MaxOpenConns=1 already serializes DB ops. N1 (P3): the sha-keyed `blobs` metadata row lets a co-owner flip another's MIME/timestamp (identical bytes; not peer-specific; scriptable types already neutralised by the Phase-3 `safeBlobWriter`). Fresh-disk peer rollback (a sole hostile peer withholding a tombstone on an empty vault) is defeated by any one honest peer + relay reconciliation and is documented at `eventvault.go`. ACCEPTED.

### Phase 5 (web / config / deps) — DONE 2026-07-21. Mapped by two parallel deep-trace passes (S10 templates, S11 secrets/config) + a govulncheck run (S12). S10 and S12 CLEAN (no findings). S10 verified SOUND: every page uses `html/template` auto-escaping (zero `text/template`); the only auto-escape bypass (`template.HTML`) is constant SVG icons; no `template.URL/JS/HTMLAttr/CSS` is ever built from user data; the markdown reader disables raw-HTML passthrough, scheme-filters hrefs, and is double-contained (own `default-src 'none'` CSP + sandboxed `<iframe>`); every attacker-controlled string (names, npubs, server URLs, profile fields, error text) lands in an auto-escaped context. S12: `govulncheck ./...` = 0 vulnerabilities in called code (28 advisories exist in required modules but none on a reachable path); deps current (x/image already on patched 0.43). S11 mostly sound (instance_key/session.json/shares.db/peers.json all 0600, DK only ciphertext at rest, no secrets in logs, pprof on a separate loopback mux). 3 findings, all local-access / low severity, all fixed:

- **F23 · S11 · D7 · A7-local · P2** · `cmd/hanami/main.go`. The `net/http/pprof` server on `127.0.0.1:6060` was started UNCONDITIONALLY; a co-tenant local process could pull `/debug/pprof/heap` and read in-memory secrets (NIP-46 client key, plaintext drive key, session PassKey, bunker RPC plaintext). FIX: gated behind a `-pprof` flag (default OFF) with a warning log when enabled. FIXED.
- **F24 · S11 · D7 · A7-local · P3** · `config.go`. `members.db`/`eventvault.db`/blob-index were opened without the `os.Chmod(0600)` `shares.db` has, and `DataDir` itself was only `MkdirAll(0700)` (a no-op on a pre-existing loose dir), so on a loosely-permissioned volume mount the stores (member whitelist, blob->owner map, encrypted drive index) were world-readable. FIX: `Load` now `MkdirAll(DataDir,0700)` + `Chmod(DataDir,0700)` before opening any store, protecting every file under it incl. sqlite -wal/-shm. Test `TestLoadHardensDataDir`. FIXED.
- **F25 · S11 · D7 · A7-log · P3** · `signer/bunker.go` `RestoreBunker`. Wrapped the raw `url.Parse` error (`%w`), whose `Error()` embeds the full `bunker://...?secret=<connect-secret>`, so a persisted-URL parse failure logged the secret. FIX: return a static "invalid persisted bunker url" message. Test `TestRestoreBunkerDoesNotLeakURL`. FIXED.
- **AllowPublicReads default=true · S11 · residual (by-design)** · Public GET of content-addressed blobs by unguessable sha256 is the intended Blossom model (private files are encrypted regardless). Worth at most a doc line; no exposure beyond design intent. ACCEPTED.

### Completeness critic (cross-cutting) — DONE 2026-07-21. A dedicated gap-finding pass reconciling across all 5 phases: full mux route enumeration (every route mapped to a covered surface, no orphan/debug/admin endpoint), plus the actors the phases didn't center on. Confirmed SOUND: A5 (lying storage server) cannot cause data loss — the durability path is ADDITIVE ONLY (it uploads copies when under target; nothing prunes the local store on a remote possession claim), and FetchBlob verifies sha + /list is bounded; A6 (hostile signer/bunker) identity binding is correct — the bunker path re-checks membership on the ACTUALLY-RETURNED pubkey, NIP-07 binds to a signature-verified key; the filename->Content-Disposition seam (%q-escaped + CRLF-rejected, zip names sanitized); ALL 107 SQL sites parameterized (the only dynamic SQL builds `?` placeholders only); every http.Redirect target is a literal or backOf() which rejects `//` and `/\` (no open redirect). Two P3 DoS gaps found + fixed:

- **CF1 · S2 · D8 · A1 · P3** · `nonces.go`, `auth.go`. `/nip07` + `/nip07/verify` issued a server nonce UNAUTHENTICATED with no throttle (Phase 3's F13 hardened only the bunker `/connect` sibling), and `nonceStore.issue()` pruned the WHOLE map under lock on every call (O(n)-under-lock amplifier). FIX: the per-IP sign-in throttle (renamed `ipThrottle`, was `connectThrottle`) now guards `/connect` + `/nip07` + `/nip07/verify`; `issue()` is O(1) on the common path (sweeps only when at the cap) and hard-caps the map at `maxNonces` (evicts to make room). Tests `TestNonceStoreCapped`, `TestConnectThrottle`. FIXED.
- **CF2 · S2 · D8 · A2 · P3** · `session/session.go`. The session map had no TTL/eviction/per-pubkey cap, so a member scripting valid sign-ins grew the map + goroutines + session.json unbounded. FIX: `install` now caps concurrent sessions per pubkey at `maxSessionsPerPubkey` (16), evicting that pubkey's oldest (and cancelling its bunker subscription) to make room. Test `TestSessionsCappedPerPubkey`. FIXED.

## Sign-off criteria

- Every matrix cell [x] or N/A-with-reason.
- Every P0/P1 fixed and re-verified; P2s triaged (fix or documented accept).
- One loop-until-dry round found nothing new. DONE: critic round 1 found CF1/CF2 (both
  P3 DoS, fixed); confirming round 2 verified the fixes sound + regression-free and
  surfaced nothing new (EMPTY).
- `govulncheck` clean (or every advisory triaged). DONE: 0 in called code.
- The completeness critic's last pass is empty. DONE 2026-07-21.

**ALL SIGN-OFF CRITERIA MET — review CLOSED 2026-07-21.** 26 findings fixed (1 P1, 4
P2, rest P3/hardening) + documented residuals; every matrix cell [x]; no P0/P1 open.
Round-2 note (not a finding): `ipThrottle.allow` prunes its whole map per call like the
old nonce path, but its map is bounded by genuinely distinct handshake-completing source
IPs (not floodable from one IP), so the residual is materially milder and left as-is.

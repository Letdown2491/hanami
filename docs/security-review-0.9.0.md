# hanami 0.9.0 security review (whole-codebase, self-review)

Status: planned, not started (2026-07-21). The gating deliverable of 0.9.0 (see
`plan-0.9.0.md`). This doc is both the METHOD and the running COVERAGE RECORD: as the
review runs, tick the matrix and log findings here, so gaps are visible and "we
covered everything" is provable, not hoped.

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
| S1 | Public Blossom wire (GET/HEAD/upload/media/mirror/delete/list) | `blossomguard`, `mirror.go`, khatru wrap in `dashboard.Wrap` | D1 D5 D8 D4 | [ ] |
| S2 | Sessions / auth / CSRF / host-guard / sign-in | `session/`, `csrf.go`, `authed`, host-guard, `Connect`/NIP07/bunker | D1 D6 D7 | [ ] |
| S3 | Peer federation + drive-event vault | `peer_events.go`, `mirror.go` inbound, `replicate_peers.go`, `peers/`, `eventvault/` | D1 D2 D3 D8 D7 | [ ] |
| S4 | Encrypted drive + app-data + DK | `drive.go`, `appdata_cache.go`, `appdata.go`, `vault.go`, DK lifecycle | D3 D2 D7 D8 | [ ] |
| S5 | Bloom Migration | `drive_migrate.go` | D5 D3 D2 D7 | [ ] |
| S6 | Share links (bearer + npub-gated) | `shares/`, `share.go`, `sharefolder.go`, `/s/<id>` | D1 D3 D7 D6 | [ ] |
| S7 | File / upload / resize / thumb / zip pipelines | ingest path, `imgresize.go`, `thumb.go`, folder-zip, `blossom` client | D5 D8 D4 | [ ] |
| S8 | Dashboard mutation handlers (`/app/*`) | delete, move, rename, adopt, pin, wallpaper, folder ops | D1 D2 D5 D6 | [ ] |
| S9 | Outbound / SSRF surface | `netguard`, `blossom` client, avatar/proxy, peer client, replication | D4 D7 | [ ] |
| S10 | Templates / rendering | all `*_template.go`, `html/template` usage, any raw HTML / attrs | D6 D7 | [ ] |
| S11 | Config / startup / defaults / secrets at rest | `config/`, instance key, data-dir stores (SQLite, session.json) | D9 D1 D7 | [ ] |
| S12 | Dependencies | `go.mod`, `govulncheck` | D9 | [ ] |

(During Map, expand each row into its concrete routes/inputs; add rows if the map
surfaces a surface not listed. Adding a row is expected, not a failure.)

## Findings log

Fill during the review. Each: ID · surface · dimension · actor · severity (P0/P1/P2)
· file:line · scenario · fix · verify verdict (CONFIRMED/refuted).

_(none yet)_

## Sign-off criteria

- Every matrix cell [x] or N/A-with-reason.
- Every P0/P1 fixed and re-verified; P2s triaged (fix or documented accept).
- One loop-until-dry round found nothing new.
- `govulncheck` clean (or every advisory triaged).
- The completeness critic's last pass is empty.

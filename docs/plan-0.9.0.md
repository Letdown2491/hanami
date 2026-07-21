# hanami 0.9.0: First public release (feature-freeze + hardening)

Status: planned, not started. Comes AFTER 0.8.0 (app-data). Decided 2026-07-19.

0.9.0 is hanami's first publicly available release, made for other people to
self-host and expose to the internet. **Feature-freeze after 0.8.0**; 0.9.0 is
entirely about hardening and readiness, not new features. Real-world issues from
0.9.0 operators define 1.0.0 (a beta -> stable arc).

## Already in place (do not re-plan, just verify/refresh)

- `LICENSE` (confirm which), CI (`.github/workflows/ci.yml`, minimal), `Dockerfile`
  + `docker-compose.yml`, `deploy/PUBLIC-DEPLOYMENT.md`, `deploy/Caddyfile.example`,
  `deploy/hanami.service`.
- Secure-ish defaults: `listen_addr` defaults to `127.0.0.1:8787`, upload
  concurrency limiter, SSRF guard (netguard), client-side private-file crypto,
  member / BUD-11 auth, refcounted deletion, session cookie `Secure` via
  TLS / trusted_proxies.

## Headline: whole-codebase security review

The single most important 0.9.0 deliverable. The per-release four-lens reviews look
at diffs; going public demands an adversarial pass over the ENTIRE attack surface
at once. Surface to cover:

- Public Blossom wire (GET surface, BUD-11 auth, upload / delete / mirror / list)
- Sessions / cookies, CSRF + host-guard (DNS rebinding), the `.fips` auto-allow
- SSRF (netguard) end to end, including the peer-client exemption added in 0.6.0
- Share-link server-mediation (bearer + npub-gated), private-file crypto,
  avatar / proxy gates
- Peer federation auth (`IsMember || IsAuthorizedPeer`), quotas, and the drive-event
  vault surface added in 0.8.0 (`POST`/`GET /peer/events`, source scoping, per-peer
  quota, the restore/ensureDriveKey divergent-key guard)
- Encrypted drive: NIP-44 v2 node crypto, the drive key lifecycle, migration
  legacy-read completeness, and the durability vault (relay re-seed, peer restore)
- File handling (decompression bombs, path traversal, content-type sniffing, the
  resize / thumbnail pipelines)
- Abuse / DoS resistance on public endpoints (rate limits)

## Supporting workstreams

1. **Secure-by-default audit + config validation.** A naive operator must not be
   able to foot-gun themselves: warn at startup on risky configs (cookie `Secure`
   without TLS, binding `0.0.0.0` unproxied, the implications of public reads).
2. **Community + legal gaps.** `SECURITY.md` (a real disclosure channel, essential
   for a security-sensitive public project), `CONTRIBUTING.md`, issue templates.
   Confirm the LICENSE choice.
3. **CI hardening.** `ci.yml` is tiny; add `go vet`, `staticcheck`, `-race` tests,
   and `govulncheck` against the ~49 dependencies.
4. **Deploy story verified as a fresh operator.** Stand up the Docker / compose path
   clean, confirm `PUBLIC-DEPLOYMENT.md` is complete and current, document
   backup/restore (instance_key + blobs + members.db) and the upgrade path
   (data-dir / event-kind stability).
5. **Docs.** An operator quickstart and a plain "what hanami protects and what it
   does not" threat-model note (e.g. the byte host still sees ciphertext sizes).

## Open decisions (NOT yet answered, decide before/at 0.9.0)

1. **Distribution.** Build-from-source only, or tagged GitHub releases with prebuilt
   binaries + a published Docker image on a registry? Shapes the whole release
   process.
2. **Security-review approach.** Self-review (thorough, adversarial, multi-pass) vs
   budgeting an external audit before 1.0.0. External eyes are the gold standard for
   a security product but cost money/time.
3. **Make the drive the default.** The encrypted drive shipped in 0.8.0 (with its
   durability vault) but is gated behind `drive_enabled`, off by default. 0.9.0 flips
   it on as the standard model: this is a prerequisite of the drive-model docs
   (README / Help already describe the drive as the reality) and a gate on the
   whole-codebase review confirming the drive + migration + vault are safe for every
   operator, not just opt-in testers. (Supersedes the old "drive-key timing" question,
   now answered by the drive itself.)
4. **1.0.0 stability contract.** Going public means committing to compatibility.
   0.9.0 should DECLARE what 1.0.0 will freeze: config format, the custom event kinds
   (**30630** the drive node, plus **30078** app-data `d`-tags), and the data-dir
   layout (now including `eventvault.db`), so operators can trust upgrades. (Only
   30630 needs reserving; the pre-drive internal kinds never shipped publicly.)

## Sequence

0.8.0 (app-data) -> **0.9.0 (public hardening, this)** -> 1.0.0 (stable = 0.9.0 +
real-world operator fixes + the compatibility commitment above).

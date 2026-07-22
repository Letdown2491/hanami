# hanami 0.9.0: First public release (feature-freeze + hardening)

Status: SHIPPING as 0.9.0, 2026-07-21. The drive-only refactor, all hardening +
distribution work, and the whole-codebase security review (5 phases + completeness
critic, 26 findings fixed, see `security-review-0.9.0.md`) are DONE and deployed to
prod. Decided 2026-07-21 to CUT the UX-review track from 0.9.0 and ship the
security-hardened base now; the UX review moves to **0.9.5** (see `ux-review-0.9.5.md`).
Comes AFTER 0.8.0 (shipped + tagged + deployed 2026-07-20). Decided 2026-07-19.

0.9.0 is hanami's first publicly available release, made for other people to
self-host and expose to the internet. **Feature-freeze after 0.8.0**; 0.9.0 is
almost entirely about hardening, distribution, and readiness, not new features
(the two exceptions below are readiness fixes, not features). Real-world issues
from 0.9.0 operators define 1.0.0 (a beta -> stable arc).

## Already in place (do not re-plan, just verify/refresh)

- `LICENSE` (confirm which), CI (`.github/workflows/ci.yml`, minimal), `Dockerfile`
  + `docker-compose.yml`, `deploy/PUBLIC-DEPLOYMENT.md`, `deploy/Caddyfile.example`,
  `deploy/hanami.service`.
- Secure-ish defaults: `listen_addr` defaults to `127.0.0.1:8787`, upload
  concurrency limiter, SSRF guard (netguard), client-side private-file crypto,
  member / BUD-11 auth, refcounted deletion, session cookie `Secure` via
  TLS / trusted_proxies.

## Headline: whole-codebase security review (self-review)

The single most important 0.9.0 deliverable. The per-release four-lens reviews look
at diffs; going public demands an adversarial pass over the ENTIRE attack surface
at once.

**Approach DECIDED (2026-07-21): thorough, adversarial, multi-pass SELF review**
(the four-lens method scaled to the whole codebase), not a paid external audit. An
external audit stays a possible pre-1.0 option, but self-review is the call for a
solo self-hosted project.

Surface to cover:

- Public Blossom wire (GET surface, BUD-11 auth, upload / delete / mirror / list)
- Sessions / cookies, CSRF + host-guard (DNS rebinding), the `.fips` auto-allow
- SSRF (netguard) end to end, including the peer-client exemption added in 0.6.0
- Share-link server-mediation (bearer + npub-gated), private-file crypto,
  avatar / proxy gates
- Peer federation auth (`IsMember || IsAuthorizedPeer`), quotas, and the drive-event
  vault surface added in 0.8.0 (`POST`/`GET /peer/events`, source scoping, per-peer
  quota, the restore/ensureDriveKey divergent-key guard)
- Encrypted drive: NIP-44 v2 node crypto, the drive key lifecycle, migration
  legacy-read completeness (**weight this heavily** -- it is a one-way operation and
  0.8.0 shipped a real data-stranding bug in it, since fixed), and the durability
  vault (relay re-seed, peer restore)
- File handling (decompression bombs, path traversal, content-type sniffing, the
  resize / thumbnail pipelines)
- Abuse / DoS resistance on public endpoints (rate limits)

## Readiness fixes (not features, but not pure hardening either)

These are the two things this arc *changes behaviour* for, both driven by 0.8.0
real-world use:

1. **Signer connection state: fix the restart rough edge + show the user what's
   happening.** A NIP-07 (browser) signer's bridge drops whenever the service
   restarts; `/list` then fails to sign and the drive silently falls back to the
   legacy/passphrase view until the user reconnects -- it reads as data loss. This
   bit us repeatedly in 0.8.0 testing and will bite every operator who restarts,
   which matters more once the drive is the default. Fix:
   - **Surface the signer state.** During sign-in / connection, disable the login
     button and show a connecting indicator (reuse the loading-bar style); once
     connected, a clear connected state; when the bridge drops, an explicit
     "reconnect your signer" banner instead of a silent fall-through.
   - **Distinguish "signer disconnected" from "no drive"** so the drive view shows
     "reconnecting..." rather than the legacy/passphrase view on a transient drop.
   - **Nudge toward bunker (NIP-46)** for restart-resilience (it auto-reconnects; no
     bridge to drop), documented as the recommended signer for a self-hosted box.

2. **Make the drive the default.** The encrypted drive shipped in 0.8.0 (with its
   durability vault) gated behind `drive_enabled`, off by default. 0.9.0 flips it on
   as the standard model and drops the "experimental" tag. This is DE-RISKED: it has
   been validated end to end on real production data (migration, durability, daily
   use). New operators start with an empty drive and no migration; the Bloom
   Migration is purely the **upgrade path** for a pre-drive hanami (essentially the
   original author + a few early testers), not a universal first-run step. Gate this
   flip on the whole-codebase review confirming the drive + migration + vault are
   safe for every operator.

## Supporting workstreams

1. **Secure-by-default audit + config validation.** A naive operator must not be
   able to foot-gun themselves: warn at startup on risky configs (cookie `Secure`
   without TLS, binding `0.0.0.0` unproxied, the implications of public reads).
2. **Community + legal gaps.** `SECURITY.md` (a real disclosure channel, essential
   for a security-sensitive public project), `CONTRIBUTING.md`, issue templates.
   Confirm the LICENSE choice.
3. **CI hardening.** `ci.yml` is tiny; add `go vet`, `staticcheck`, `-race` tests,
   and `govulncheck` against the dependencies. Also build the release artifacts (see
   distribution) in CI.
4. **Distribution + releases (DECIDED 2026-07-21).** Source-first, PLUS a GitHub
   Releases package so people can download-and-run without a Go toolchain. hanami
   needs only the static (CGO-free) binary + a `config.toml`; everything else (data
   dir, instance key, SQLite files) is created on first run. Release assets:
   - the `hanami` binary, **linux/amd64 baseline + linux/arm64** (ARM VPSes / Pi),
   - a `config.toml` template (operator fills in `owner_npub`, `service_url`, domain),
   - a short `DEPLOY.md` (edit three fields, run it, put Caddy in front for TLS),
   - the existing `hanami.service` + `Caddyfile.example` for the production path.
   - a **Docker image published to GitHub Container Registry (ghcr.io)**, multi-arch,
     tied to the repo/tag.
   Cut these in CI on a tag so a release is reproducible.
5. **Deploy story verified as a fresh operator.** Stand up the download package and
   the Docker / compose path clean, confirm `PUBLIC-DEPLOYMENT.md` is complete and
   current, document backup/restore (instance_key + blobs + members.db +
   eventvault.db + shares.db) and the upgrade path (data-dir / event-kind stability).
6. **Docs.** An operator quickstart and a plain "what hanami protects and what it
   does not" threat-model note (e.g. the byte host still sees ciphertext sizes; the
   recommended signer; that the drive index lives on your relays with a durable local
   copy).

## 1.0.0 stability contract (declare in 0.9.0)

Going public means committing to compatibility. 0.9.0 should DECLARE what 1.0.0 will
freeze: the config format, the custom event kinds (**30630** the drive node, plus
**30078** app-data `d`-tags), and the data-dir layout (now including `eventvault.db`),
so operators can trust upgrades. Only 30630 needs reserving via a Nostr PR (the
pre-drive internal kinds never shipped publicly). This is the one item still to
*write*, not decide.

## Resolved decisions

- **Distribution:** source + GitHub Releases (binary + config + deploy doc +
  service/Caddyfile) + ghcr.io Docker image; amd64 + arm64. (2026-07-21)
- **Security-review approach:** thorough self-review. (2026-07-21)
- **Drive as default:** yes, in 0.9.0; de-risked on real prod data. (2026-07-21)

## Sequence

0.8.0 (app-data + drive, SHIPPED) -> **0.9.0 (public hardening, this)** -> 1.0.0
(stable = 0.9.0 + real-world operator fixes + the compatibility commitment above).

Within 0.9.0: settle the stability contract wording, then the readiness fixes
(signer state + drive default), the distribution/CI/community/deploy workstreams,
and the whole-codebase security review as the gating headline before tagging.

# hanami 0.9.5 UX review (whole-product, heuristic + hands-on)

Status: planned, not started (2026-07-21). Originally scoped for 0.9.0; on 2026-07-21
the UX track was CUT from 0.9.0 so the security-hardened base could ship, and moved to
**0.9.5** as its own release. The companion `security-review-0.9.0.md` (a different,
adversarial mindset) is DONE and shipped in 0.9.0; this is the empathetic "where does a
real user get stuck" pass. Plan + running COVERAGE RECORD.

## Goal

Walk every flow and state as if we were a new user, on desktop AND mobile, against a
checklist, so the first public release feels finished. **Mobile is first-class**, not
an afterthought: every flow is reviewed in a phone viewport too.

What we can do: a rigorous heuristic / expert review + the author's hands-on testing
(the screenshot feedback loop, which already surfaced the signer-restart confusion,
the reset-modal wording, the view toggle, and the folder count this session). What we
cannot do here: real multi-user testing (needs actual users). Heuristic + hands-on
catches the large majority.

## Method (the passes)

Run per FLOW (walk it end to end in both viewports, apply every dimension); a
completeness critic catches cross-cutting gaps.

1. **Map.** Enumerate every flow and every state first (the matrix rows). No review
   until the map is complete.
2. **Persona grounding.** Walk each flow as each context (below).
3. **Heuristic walk.** For each flow, in DESKTOP and MOBILE viewports, go step by
   step against every dimension; note friction, confusion, dead-ends, missing
   feedback, inconsistency, with a screenshot or a precise repro and a proposed fix.
4. **Hands-on confirm.** The author runs the flow on the real instance (phone +
   desktop) to confirm the heuristic findings and catch what only shows live.
5. **Completeness critic.** "Which flow / state / viewport / context did we not
   walk?" Feeds the next round.
6. **Loop-until-dry.** Repeat until a round finds nothing new; record coverage.

## Contexts / personas (walk every flow as each)

- **C1 New operator, desktop**: fresh install, first sign-in, first upload, empty
  drive.
- **C2 New operator, mobile**: the same, on a phone (first-class).
- **C3 Returning user, desktop**: daily use, existing library.
- **C4 Returning user, mobile.**
- **C5 Upgrading user**: a pre-drive hanami running the Bloom Migration (upgrade path
  only; not new operators).
- **C6 Share-link recipient, no account**: desktop AND mobile.

## Dimensions (apply each to every flow)

- **U1 Onboarding / first-run**: install to first successful upload without hand-holding.
- **U2 Sign-in & signer state**: the connection flow (NIP-07 + bunker), the new
  loading/disabled-button indicators, the "reconnect your signer" state, errors.
- **U3 Clarity of core flows**: upload, organize (folders / move / merge / rename /
  drill-down), private files, share, are the paths obvious?
- **U4 States**: empty, loading, error, offline (relay/server down), disconnected
  signer: each is designed, not a blank or a raw error.
- **U5 Feedback & recovery**: every action confirms (toast / progress); errors are
  actionable and specific; destructive actions confirm and are recoverable.
- **U6 Discoverability**: features are findable (adopt, pin, customize, reset drive,
  share policy, durability).
- **U7 Consistency & polish**: modals, buttons, copy, iconography, the warm sumi-e
  aesthetic; no odd wording (the reset-modal reuse was one).
- **U8 Accessibility**: keyboard nav, visible focus, aria labels, contrast, reduced
  motion.
- **U9 Responsive & mobile**: touch-target sizes, no horizontal body scroll, mobile
  nav / sidebar, the `⋯` menus and modals on a phone, thumb reach, viewport meta.

## Flows (the matrix rows)

Each flow is walked in DESKTOP and MOBILE. Coverage: [ ] todo · [~] wip · [x] done.

| # | Flow | Dominant dims | Desktop | Mobile |
|---|------|---------------|---------|--------|
| F1 | First run / onboarding (config -> sign in -> empty state -> first upload) | U1 U2 U4 | [ ] | [ ] |
| F2 | Sign in (NIP-07 + bunker; connection indicators; error / disconnect) | U2 U4 U5 | [ ] | [ ] |
| F3 | Browse & organize (folders, move, rename, merge, drill-down, view toggle, sort, search) | U3 U6 U9 | [ ] | [ ] |
| F4 | Upload (single, bulk, resize-on-upload, progress) | U3 U5 U9 | [ ] | [ ] |
| F5 | Private files (upload, unlock, view, share) | U3 U4 U7 | [ ] | [ ] |
| F6 | Sharing (create link, bearer vs npub-gated, expiry, revoke, Shared view) | U3 U5 U6 | [ ] | [ ] |
| F7 | Migration (Bloom import, unlock, progress, Reset drive) [upgrade path] | U4 U5 U7 | [ ] | [ ] |
| F8 | Pins & folder customize (color / emoji) | U6 U7 | [ ] | [ ] |
| F9 | Settings (appearance, uploads, storage, servers, relays, peers, members) | U3 U7 U9 | [ ] | [ ] |
| F10 | Durability / storage (targets, repair, status) | U4 U5 U6 | [ ] | [ ] |
| F11 | Share-link recipient (no account) | U3 U4 U9 | [ ] | [ ] |
| F12 | Error / offline states (relay down, signer disconnected, server unreachable) | U4 U5 | [ ] | [ ] |

(Add rows if the map surfaces a flow not listed.)

## Findings log

Each: ID · flow · dimension · context · severity (blocker / polish / nit) · precise
location or screenshot · what confuses / breaks · proposed fix.

_(none yet)_

## Sign-off criteria

- Every flow [x] in BOTH desktop and mobile, or N/A-with-reason.
- Every blocker fixed; polish items triaged (fix or backlog).
- The sign-in / signer-state readiness fix (see `plan-0.9.0.md`) is in and validated
  on a real phone + desktop.
- The completeness critic's last pass is empty.

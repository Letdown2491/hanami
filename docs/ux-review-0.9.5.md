# hanami 0.9.5 UX review (whole-product, heuristic + hands-on)

Status: IN PROGRESS. Round 1 mobile pass DONE + user-validated on prod 2026-07-21 (all 12 flows mobile [x]; see Findings log). Remaining: a desktop UX pass, the deferred nits, and a completeness critic, then tag 0.9.5. Originally scoped for 0.9.0; on 2026-07-21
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
| F1 | First run / onboarding (config -> sign in -> empty state -> first upload) | U1 U2 U4 | [ ] | [x] |
| F2 | Sign in (NIP-07 + bunker; connection indicators; error / disconnect) | U2 U4 U5 | [ ] | [x] |
| F3 | Browse & organize (folders, move, rename, merge, drill-down, view toggle, sort, search) | U3 U6 U9 | [ ] | [x] |
| F4 | Upload (single, bulk, resize-on-upload, progress) | U3 U5 U9 | [ ] | [x] |
| F5 | Private files (upload, unlock, view, share) | U3 U4 U7 | [ ] | [x] |
| F6 | Sharing (create link, bearer vs npub-gated, expiry, revoke, Shared view) | U3 U5 U6 | [ ] | [x] |
| F7 | Migration (Bloom import, unlock, progress, Reset drive) [upgrade path] | U4 U5 U7 | [ ] | [x] |
| F8 | Pins & folder customize (color / emoji) | U6 U7 | [ ] | [x] |
| F9 | Settings (appearance, uploads, storage, servers, relays, peers, members) | U3 U7 U9 | [ ] | [x] |
| F10 | Durability / storage (targets, repair, status) | U4 U5 U6 | [ ] | [x] |
| F11 | Share-link recipient (no account) | U3 U4 U9 | [ ] | [x] |
| F12 | Error / offline states (relay down, signer disconnected, server unreachable) | U4 U5 | [ ] | [x] |

(Add rows if the map surfaces a flow not listed.)

## Findings log

Each: ID · flow · dimension · context · severity (blocker / polish / nit) · precise
location or screenshot · what confuses / breaks · proposed fix.

### Round 1 — mobile-responsiveness heuristic audit (2026-07-21)

Four parallel deep-trace passes (library shell, settings/durability, modals, entry/
share surfaces) over the templates + `finder_css.go`, verified against code. **The
mobile foundation is genuinely strong** (see SOUND list): a slide-in drawer nav, a FAB
with safe-area inset, all 25 modals convert to scrollable bottom sheets, all desktop
toolbar actions re-exposed via `⋯`/FAB/avatar menu, designed empty/error states, correct
viewport meta with pinch-zoom preserved. The gaps are specific. Anything visual is tagged
[needs-device] for on-phone confirmation.

**BLOCKERS (a flow is broken/unreachable on a phone):**
- **B1 · F3 · U9 · grid multi-select unreachable on touch.** `finder_css.go:619-620`: grid `.selbox` is `opacity:0;pointer-events:none`, revealed only by `.cell:hover`. Touch has no hover, so in the default grid view selection + the whole batch-action bar are dead. FIX: `@media(hover:none){.selbox{opacity:1;pointer-events:auto}}` (touch-specific, not width). [needs-device]
- **B2 · F3 · U9 · list-view table clips the Actions column.** `finder_css.go:305-320`: the 6-col `.list` table has no mobile handling; `.main` overflow-x is visible but `body` is `overflow-x:hidden`, so a too-wide table is CLIPPED (not scrollable) and the right-most per-item `⋯` can go off-screen. FIX: in `@640`, hide low-value columns (Kind/Servers/Size), keep Name + Actions. [needs-device]
- **B3 · F11 · U9 · share-recipient Download button is unstyled.** `share_template.go:145` + `:134`: share pages load `styleCSS+shareExtraCSS` but NOT `finderCSS`, where `.btn-go` lives — so the primary Download CTA on the one page a no-account visitor sees renders as a bare ~20px text link. FIX: add a `.btn-go` rule (full-width, min-height 44px) to `shareExtraCSS`.
- **B4 · F11/F2 · U2 · npub-gated share dead-ends on mobile.** `share_template.go:166` + `template.go:80`: the only control (Sign in with Nostr) is inside `.needs-ext` (hidden unless a NIP-07 extension is present), and `shareAuthHTML` has no bunker fallback — a phone recipient with no extension gets prose and no way to proceed. FIX: add a bunker fallback / designed "open on a device with a signer" state.
- **B5 · F9 · U9 · iOS input auto-zoom (systemic, see T2).** `settings_template.go:52,64`: `.sinput` (13px) / `.sselect` (14px) are < 16px, so iOS Safari zooms on focus on every settings field and doesn't zoom back. FIX: global mobile `input,select,textarea{font-size:16px}`.
- **B6 · F9 · U9 · servers-pane row crushes the URL.** `settings_template.go:85-90`: the server row is one non-wrapping flex line (URL + a 9em name input + reorder buttons); at phone width the fixed items leave the URL ~14px. FIX: `flex-wrap`/stack the name-edit + reorder onto a second line in `@640`.

**SYSTEMIC THEMES (cut across clusters — fix once, benefit everywhere):**
- **T1 · U9 · sub-44px touch targets, pervasive.** Under the ~44px guideline across the app: `.modal-x` ~22px; action buttons (`.btn-go`/`.btn-ghost`/`.sbtn-copy`) 26-35px; `⋯` menu rows (`.ab-menu`) ~31px; drawer nav rows (`.sb-item`) ~24px; settings reorder `.ra-btn` 24px (destructive `×` adjacent → mis-tap deletes a server); `.cz-chip` 26px / `.cz-emoji` 36px pickers; hamburger 34px, avatar-btn 31px, per-tile `.cmenu-btn` 24px. FIX: one coordinated `@640` pass bumping interactive min-heights toward 44px + spacing the destructive reorder `×`. (`.fab` 52px + NIP-07 button ~46px already meet it.)
- **T2 · U9 · form controls < 16px → iOS auto-zoom** (B5 generalized): also `.modal-url input` etc. FIX: the same global mobile 16px rule.
- **T3 · U9/U7 · long unbreakable strings overflow non-wrapping rows.** Server URLs (B6), the peers-pane `.fips` code strings (`settings_template.go:363`, no word-break → clipped, operator can't read the address to copy), the Storage `service_url` row (`:320`). FIX: `overflow-wrap:anywhere`/`word-break` on these + let the rows wrap.

**POLISH (per-surface):**
- P1 · F3 · breadcrumbs: long/deep folder names wrap (grow the toolbar) or clip; `dashboard.go` buildCrumbs + `.crumbs` have no truncation. FIX: collapse to current folder + a back affordance on mobile, or ellipsis crumbs.
- P2 · F7 · migration sheet re-animates every 2s: `migrate_template.go:10` polls `h-swap="inner"` on `#modal`, replacing `.modal-card` (which has `animation:sheet-up` in `@640`), so the sheet slides up + scroll resets each tick. FIX: point the poll at an inner progress region so the sheet node persists.
- P3 · all modals · close `×` is top-right only (worst on the details modal, which has no bottom action row) — far from the thumb on a tall bottom sheet. FIX: enlarge/pin `×` or add a bottom Close on the details modal.
- P4 · all modals · bottom sheet ignores `env(safe-area-inset-bottom)` (`finder_css.go:578`), so the last CTA can fall under the home-indicator gesture area. FIX: `padding-bottom:calc(… + env(safe-area-inset-bottom))`.
- P5 · F9 · `.srow` never stacks on mobile, so a label + a wide segmented control (`Default sort` = 4 buttons, `Direction` = 2 long buttons) clips. FIX: apply `.srow.stack` behavior to all `.srow` in `@640`.
- P6 · F6/F2 · share/login modal actions right-aligned (`.modal-actions{justify-content:flex-end}`) instead of full-width in the sheet. FIX: stack/stretch in `@640`.
- P7 · F1/F2 · new mobile operator (no NIP-07) lands on a bare `bunker://…` field; `.needs-ext` hides the button + divider and the fine print still leads with extension advice. FIX: a mobile-appropriate label + reorder the copy so bunker leads.

**NITS:** upload has no byte-progress on mobile (hypermedia limit); busy-spinner contrast on the soft-accent button; the modal drag-handle implies a swipe-to-dismiss that isn't wired; members row gets visually busy (wraps, functional); share standalone pages omit the `overflow-x:hidden` guard; the owner's Shared-links pane (F6) is a 5-col table not restructured for mobile.

**VERIFIED SOUND (the foundation — do not re-flag):** all desktop toolbar actions re-exposed on mobile (`⋯` menu + FAB + avatar menu, nothing stranded); per-item `⋯` menus reachable on grid + escape clipping via anchored fixed positioning; drawer nav mechanics + 4 zones + ellipsis labels; all 25 modals → bottom sheets (`max-height:90dvh`, `overflow-y:auto`, `max-width:100%` media); media previews fit width; empty states fully designed (strong first-run, reduced-motion honored); signer "Connecting…" banner reflows with `aria-live`; error/offline are designed states (mapped `?e=` messages, dedicated "link unavailable" page); primary NIP-07 button ~46px; grid math yields 2 clean columns at 320px; viewport meta correct (pinch-zoom preserved); durability modal reflows (column meters); settings pane switcher reuses the drawer; the folder-share page styles its own actions correctly.

**Coverage:** F1-F12 heuristically reviewed on mobile (this round). Desktop pass + the [needs-device] confirmations + a completeness critic remain.

**Round 1 FIXES APPLIED + VALIDATED on-device 2026-07-21 (user-confirmed on prod phone pass):** all 6 blockers (B1 `@media(hover:none)` reveals the grid selbox · B2 hides Kind/Servers/Size list columns on mobile · B3 `.btn-go` styled in shareExtraCSS · B4 `.no-ext` fallback block on the gated-share page + a bunker label on sign-in · B5/T2 global mobile `input,select,textarea{font-size:16px}` in styleCSS · B6 `.elist li{flex-wrap:wrap}`) + the 3 systemic themes (T1 a batch of `min-height` bumps toward 44px on modal-x/buttons/menus/nav/reorder/pickers · T2 the 16px rule · T3 `overflow-wrap:anywhere` on fips/url/service_url) + polish (P1 crumb ellipsis · P2 `no-anim` class on the running migration modal · P3 a mobile bottom Close on the details modal · P4 `env(safe-area-inset-bottom)` padding on the sheet · P5 `.srow:has(.seg)` stacks · P6 modal actions stack full-width · P7 no-ext bunker label) + N1 (share pages `overflow-x:hidden`). Build/gofmt/vet/staticcheck/tests clean. DEFERRED nits: busy-spinner contrast on the soft-accent button, the decorative drag-handle implying swipe-dismiss, the members-row visual density, and the owner's Shared-links table (F6, mirror B2 next round).

## Sign-off criteria

- Every flow [x] in BOTH desktop and mobile, or N/A-with-reason.
- Every blocker fixed; polish items triaged (fix or backlog).
- The sign-in / signer-state readiness fix (see `plan-0.9.0.md`) is in and validated
  on a real phone + desktop.
- The completeness critic's last pass is empty.

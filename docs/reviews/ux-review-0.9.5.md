# hanami 0.9.5 UX review (whole-product, heuristic + hands-on)

Status: CLOSED 2026-07-22. Round 1 (mobile) + Round 2 (desktop + a11y) + the completeness
critic all DONE and user-validated on prod; all 12 flows [x] in both viewports. The critic's
round-1 pass found 2 polish items (self-poll modals re-animating / stealing focus), both
fixed; the confirming round-2 pass was EMPTY. Fixes shipped across mobile (B1-B6/T1-T3/P1-P7),
desktop Batch A (DB2/P10/P11/P14 + copy/a11y), and Batch B (DB1 error toast, DB3 focus trap +
generic aria-labelledby, success-flash → DB4/P8, P9 revoke confirm, DB6 recovery line). See the
Findings log. Originally scoped for 0.9.0; on 2026-07-21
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
| F1 | First run / onboarding (config -> sign in -> empty state -> first upload) | U1 U2 U4 | [x] | [x] |
| F2 | Sign in (NIP-07 + bunker; connection indicators; error / disconnect) | U2 U4 U5 | [x] | [x] |
| F3 | Browse & organize (folders, move, rename, merge, drill-down, view toggle, sort, search) | U3 U6 U9 | [x] | [x] |
| F4 | Upload (single, bulk, resize-on-upload, progress) | U3 U5 U9 | [x] | [x] |
| F5 | Private files (upload, unlock, view, share) | U3 U4 U7 | [x] | [x] |
| F6 | Sharing (create link, bearer vs npub-gated, expiry, revoke, Shared view) | U3 U5 U6 | [x] | [x] |
| F7 | Migration (Bloom import, unlock, progress, Reset drive) [upgrade path] | U4 U5 U7 | [x] | [x] |
| F8 | Pins & folder customize (color / emoji) | U6 U7 | [x] | [x] |
| F9 | Settings (appearance, uploads, storage, servers, relays, peers, members) | U3 U7 U9 | [x] | [x] |
| F10 | Durability / storage (targets, repair, status) | U4 U5 U6 | [x] | [x] |
| F11 | Share-link recipient (no account) | U3 U4 U9 | [x] | [x] |
| F12 | Error / offline states (relay down, signer disconnected, server unreachable) | U4 U5 | [x] | [x] |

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

### Round 2 — desktop UX + accessibility audit (2026-07-21)

Three parallel passes (accessibility/U8, flow-clarity+feedback/U3-U5-U6, consistency+copy+onboarding+states/U7-U1-U4), verified against code + the helm.js runtime. **The app is visually polished and the happy paths are well-designed** (see SOUND); the desktop gaps cluster in two themes: (1) FEEDBACK/ERROR SEMANTICS — actions can fail or succeed silently, and (2) ACCESSIBILITY — keyboard/screen-reader operability. Plus copy-consistency polish. [needs-user] = a subjective/behavioral call for the operator.

**BLOCKERS:**
- **DB1 · U5 · silent 4xx (systemic).** `helm.js` swaps a ≥400 response into a `[h-error]` element, but there is NO `[h-error]` sink anywhere, so the body is discarded and NOTHING happens. `guards.go:14,38` return `http.Error(…403)` and `actions.go:135` returns 400 "Pick at least one place to upload to." Result: unchecking every upload target + Upload does nothing visible; an expired session makes the whole UI silently inert. FIX: add a global `[h-error]` toast/banner sink to the shell (helm auto-swaps 4xx bodies into it) + reword the terse guard strings; keep the good 200-`opError` pattern for folder ops.
- **DB2 · U8 · keyboard-dead file-open.** The primary open affordances are non-native + click-only: grid card `<div class="card" h-get role="button" tabindex="0">` and list `<a class="ic-open" h-get>` with NO href (`library_template.go:192`). helm.js binds activation to `click` only (no keydown→activate). Keyboard users can't open a file except via `⋯`→View. FIX: render the open affordance as a real `<a href="/view?sha={{.Sha}}" h-get h-target="#modal" h-swap="inner">` (keyboard-operable + no-JS fallback; matches the [[helm-anchor-hget-needs-href]] rule), drop role/tabindex.
- **DB3 · U8 · no modal focus management (SR blocker).** helm.js moves focus on swap only if the trigger has `h-focus` (no template uses it). Focus isn't moved into the dialog, not trapped, not returned on close, and Escape doesn't close modal divs. Form modals have `autofocus` (partial); view/share/bulk/durability modals have nothing, and no dialog has an accessible name (`aria-labelledby`). FIX: a small `#modal`-mutation focus helper in enhance.js (move focus in, trap Tab, Escape closes, restore to opener) + `aria-labelledby` on each dialog.
- **DB4 · U5 · adopt silently skips + reports nothing.** `adopt.go` "Add to drive" (single + batch) plain-redirects with no result and silently skips `application/octet-stream` (private ciphertext), so "Add to drive" on such a file appears to do nothing; a mixed batch leaves items behind unexplained. FIX: a result banner ("Added N. M skipped — import private files with their key from the Bloom Migration.").
- **DB5 · U3 · no multi-file upload.** `folderops_template.go:61` `<input type="file">` has no `multiple`; `actions.go:80` reads one file; no drag-drop anywhere. On desktop "drag 20 photos in" is impossible. FIX: `multiple` + loop ingest; a drop zone is the natural desktop affordance.
- **DB6 · U4 · relay-down masquerades as an empty library.** When relays are momentarily unreachable and nothing resolves, a RETURNING user sees the first-run "Your library is empty · Add the first one to begin" (`library_template.go:133`), reading as "your files are gone." FIX: a distinct "Can't reach your relays right now · your files are safe on your servers · retrying" state with a Re-sync link, distinct from a genuinely empty drive. (Related: DB6b `library_template.go:117` "Nothing on this server yet" shows even when the server is merely unreachable.)

**HIGH-VALUE POLISH:**
- P8 · U5 · successful mutations give no confirmation (move/rename/merge/customize/pin/share-policy just `redirectHelm` + silent reload); merge (a folder vanishes) + share-policy (invisible) especially. Add a light success banner/toast.
- P9 · U5 · Revoke has no confirm and sits immediately left of "Done" in the link-ready modal (`share_template.go:47`) — a misclick silently kills the just-created link. Add `h-confirm` + a "Link revoked" note + visual separation.
- P10 · U3/U6 · the details/preview modal is an action dead-end (only Close); add Download + Share (+ Delete) to its footer.
- P11 · U8 · light-theme `--muted` (#8b8275 on #e3dac4 ≈ 2.7:1) is below the 4.5:1 AA floor and carries a lot of small caption content; darken to ~#6b6355. (Dark theme passes.) Accent-as-text is marginal too.
- P12 · U8 · the mobile nav-drawer toggle is keyboard-inoperable (`hidden` checkbox + non-focusable `<label>`); make the hamburger a real `<button>` with `aria-expanded` or an `.sr-only`-focusable checkbox.
- P13 · U3 · durability vocabulary is four words for one idea: footer "synced", modal "Durability"/"copies"/"at risk", Settings "Redundancy"/"locations". Settle on one (e.g. "copies"). Also "your N-copy target" misleads non-admins (it's an instance-wide admin setting).
- P14 · U7 · the peer/member settings modals use a grey `sbtn` primary where every other modal uses the accent `btn-go` (and miss the busy spinner); switch to `btn-go`.
- P15 · U5 · pinning does a full-page reload (`h-boost="false"`) with no toast; make it a swap with a brief confirmation.
- P16 · U7 · "sign in with a bunker" (`library_template.go:138`, `durability_template.go:44`, `guards.go:38`) confuses a user who just signed in with NIP-07; if writes need a persistent session, say that ("Reconnect to make changes") [needs-user].
- P17 · U7 · HTTP jargon in user modals (durability "HEAD /<sha>, /list"; raw `err.Error()` in the transfer + migrate modals); reword to plain sentences.

**NITS / COPY:** lock is emoji 🔒 in the grid but `{{icoLock}}` SVG elsewhere (unify, + `aria-hidden`); lone "OK" button → "Close" (`bulk_template.go:84`); "Save name" vs "Save" (unify to Save); "Add a peer" title vs "Add peer" button; "Import 5" → "Import 5 items"; mixed transfer-row casing; kind:10063/NIP-65 jargon to non-admins; drive/library/files terminology (one gloss the first time "drive" appears); empty state doesn't link to Help; no skip-link / no `<h1>` / sidebar precedes `<main>`; the search input is the one `outline:none` without a `:focus-visible` replacement; migrate/durability progress bars aren't `role="progressbar"`/live regions; undesigned raw `http.Error` pages (edge cases).

**VERIFIED SOUND:** the upload result modal (per-target ✓/✗ + resized/EXIF notes); merge copy defuses the scary word; the private/public model is legible (radios + lock badges + reconnect banner); bearer-vs-npub share choice + copy-flash; Reset-drive is appropriately buried + clearly warned; the migration modal ("you can close this, it keeps running"); durability repair progress + "nothing is ever deleted"; extensive per-context empty states; the `⋯`/sort/account menus are native `<details>/<summary>` (fully keyboard + Escape); SVG icons `aria-hidden`; icon buttons labeled; reduced-motion well covered; dark-theme contrast passes; landmarks present; strong first-run/onboarding path.

**Coverage:** F1-F12 desktop-reviewed (U3/U5/U6/U7/U8/U1/U4). A completeness critic + fixes remain.

**Round 2 BATCH A APPLIED 2026-07-21 (safe template/CSS/copy/a11y-markup subset; pending on-device validation):** DB2 (grid card + list open link are now real `<a href="/view?…" h-get>` — keyboard-operable + no-JS fallback, per [[helm-anchor-hget-needs-href]]) · P10 (Download action added to the details-modal footer) · P11 (light-theme `--muted` darkened #8b8275->#6b6355, ~2.7:1 -> ~4.6:1 AA) · P14 (peer/member modal primary `sbtn`->`btn-go`) · F2 (grid private lock emoji -> `{{icoLock}}` SVG + `aria-hidden`) · F5 ("OK"->"Close") · F6 ("Save name"->"Save") · F7 ("Add a peer/member"->"Add peer/member") · F8 ("Import N"->"Import N item(s)") · search-input `:focus-within` outline. Build/gofmt/vet/staticcheck/tests clean (updated the private-lock test assertion). **REMAINING IN BATCH A (handler-logic, next):** DB4 (adopt result banner) + DB6 (distinct relay-unreachable state vs empty library) — both need handler plumbing + testing; plus the tedious aria-labelledby-on-every-dialog and copy nits (P13 vocab, F9-F14). **BATCH B (JS runtime, later):** DB1 (global `[h-error]` toast sink), DB3 (modal focus helper), DB5 (multi-file upload), P8/P9/P15 (confirmations, revoke confirm).

**Round 2 BATCH B CORE APPLIED 2026-07-21 (JS-runtime; pending on-device validation). Decisions: session-expiry = generic toast; multi-file upload (DB5) = SKIPPED this round; modal focus trap = YES.** DB1 (a global `.toast [h-error]` region in the library + settings shells; helm swaps any >=400 body into it; visible via `:not(:empty)` so it works with JS off, enhance.js auto-dismisses after 6s + click-clears; the guard 403s reworded to "Your session ended. Please sign in again." / "Reconnect your Nostr signer to <verb>." so they read well as toasts) · DB3 (a ~45-line focus manager in enhance.js: on a dialog swapping into `#modal` it moves focus in, traps Tab, closes on Escape, and restores focus to the opener on close; `aria-labelledby` on the view dialog) · P9 (revoke now has an `h-confirm`). Build/gofmt/vet/staticcheck/tests clean. **REMAINING:** `aria-labelledby` on the other dialogs (repetitive template pass); DB4 adopt result + P8 success toasts (need a success-flash-through-redirect mechanism); DB6 offline-vs-empty state (handler reachability signal). All JS behavior needs browser validation.

**Round 2 BATCH B FINISH-UP APPLIED 2026-07-21 (pending validation):** the SUCCESS-flash mechanism (a short-lived `hanami_flash` cookie set by `redirectHelmFlash`, read+cleared by the next full render via `takeFlash` -> `libraryData.Flash` -> the toast region; enhance.js arms the same 6s dismiss on load. helm's `H-Redirect` full-loads, so the cookie is read on the redirect GET). Wired: **DB4** (adopt now flashes "Added N · M skipped (import private files…)" — the silent no-op is fixed) + **P8** (merge/move/rename/customize/share-policy folder ops now confirm "Folder merged/moved/renamed/updated · Sharing setting updated"). **aria-labelledby**: done generically in the enhance.js focus manager (on open, a dialog with no accessible name is linked to its `.modal-title`) — covers every dialog, not just the view modal. **DB6 (proportionate)**: the root empty state gains a muted "Expecting files here? They stay safe on your servers even when a relay is slow — reload" recovery line, so a returning user on a transient relay outage isn't told their library is gone (the durability vault already keeps the snapshot for established sessions, so a full reachability-probe was disproportionate). Remaining: file rename/move flash (RenameApply/MoveApply, identical redirect lines, follow-up); settings-pane success flashes; a completeness critic; then tag 0.9.5.

## Sign-off criteria

- Every flow [x] in BOTH desktop and mobile, or N/A-with-reason.
- Every blocker fixed; polish items triaged (fix or backlog).
- The sign-in / signer-state readiness fix (see the [0.9.0] CHANGELOG "Signer
  connection banner" entry) is in and validated on a real phone + desktop.
- The completeness critic's last pass is empty.

**Closed 2026-07-22.** All batches above landed, the completeness critic's final
pass came back empty, and 0.9.5 shipped. The per-batch "REMAINING… then tag 0.9.5"
notes are historical progress markers from an open review; every item they list was
either completed or consciously deferred before tagging. See the CHANGELOG [0.9.5]
entry for the shipped set.

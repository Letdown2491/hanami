# Changelog

All notable changes to hanami are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.14.2] - 2026-12-23

A security and compatibility release: signed tokens only work for what they were signed for, mirrored files can't vanish with someone else's copy, and uploads to more Blossom servers are recognized as successful.

**Before you upgrade:** if you back up to a peer, that peer must list the address you reach it by in its `service_url` or `allowed_hosts`. File backups already needed this; backups of the drive index now do too.

### Security
- **Upload tokens only work for the file they were signed for.** hanami checked who signed an upload token but not which file it named, so someone who got hold of a member's token could store other files with it until it expired. `/upload` and `/media` now answer 403 unless the token has an `x` tag for the file, as the Blossom spec requires. An app that leaves the tag out can't upload until it's updated. Copies from other hanami servers aren't affected.
- **Peer backup tokens can't be reused on another server.** The endpoint that stores drive index backups didn't check which server a token was meant for, so a hostile peer could replay yours at another peer, to read the encrypted events you had backed up there or fill your space with junk. It now checks the server and the action.
- **Tokens get two more checks.** A token dated more than five minutes in the future is refused, and on a private server only a read token can check whether a file exists.

### Fixed
- **Mirroring a file someone else already stored here.** hanami answered that the copy was safe but never recorded it as yours, so it disappeared if the other member deleted theirs. It now counts as your file, and towards your quota.
- **Mirroring with one token for several files.** If hanami already had one of the files, it could answer with that one instead of the file you asked for, and not fetch yours.
- **Uploads to servers that answer "201 Created".** The Blossom spec has servers answer 201 for a new file and 200 for one they already had. hanami only accepted 200, so it reported successful uploads to those servers as failed.
- **Apps can see what hanami supports.** `OPTIONS` requests now list the methods each Blossom endpoint really accepts, and an unsupported method gets a 405 with the same list. Browser apps may also send any request header.

### Changed
- **`/report` answers 405 instead of 501.** Reporting still isn't supported, and this is how the spec now asks servers to say so.
- **Updated `golang.org/x/crypto`, `golang.org/x/image` and `modernc.org/sqlite`.** CI now also runs weekly, to catch new vulnerabilities in dependencies.

### Notes
- hanami itself still answers 200 for a new file, because 0.14.1 and earlier treat 201 as a failed upload. That changes in 0.15.0, so update every hanami you copy between before then.

## [0.14.1] - 2026-12-23

A maintenance release: security updates for three libraries, and uploads now work from apps that follow the Blossom spec's token encoding.

### Security
- **Updated three libraries with published security flaws.** A crafted WebP image could make `golang.org/x/image` use excessive memory (GO-2026-6222). `andybalholm/brotli` had a similar memory flaw (GO-2026-6888), and `klauspost/compress` could crash on certain compressed data (GO-2026-6865).

### Fixed
- **Uploads from apps that follow the Blossom spec's token encoding.** BUD-11 requires sign-in tokens in URL-safe base64 without padding, but hanami only read standard base64 and answered 401 "authorization is not valid base64". It now accepts both, on every Blossom endpoint. Tokens hanami sends to other servers are unchanged.

## [0.14.0] - 2026-08-01

An audio player that keeps playing while you use the rest of hanami, plus the
navigation and quota work that makes that possible.

### Added
- **A player bar that survives navigation.** Play an audio file from its ⋯ menu and it
  keeps playing while you browse folders, open Settings, or search. Play/pause, scrub,
  elapsed time, and OS-level controls: media keys, the lock screen, and the notification
  shade all work, because the player publishes itself through the Media Session API.

  The bar is pinned to the bottom and sized to match the window rather than spanning the
  browser, and the window gives back the space it takes so nothing is covered.

- **Folder-as-queue.** Playing a track adopts the queue of whatever you are looking at,
  with previous, next, and automatic advance to the following track. It is the *view*,
  not strictly the folder: a folder queues that folder, Kinds → Audio queues every track
  you have, and a search queues what matched. Your current sort is the play order.

  Previous restarts the current track when you are more than a few seconds in, and only
  steps back a track near the beginning, which is what every music player does. The end
  of a queue stops rather than looping back to the top.

  The queue is complete regardless of how far you have scrolled: it is built from the
  whole view server-side, not from the tiles currently on screen, so a folder with more
  than a page of tracks plays all the way through instead of stopping at the first
  screenful.

  Encrypted files stored on this server stream and scrub exactly like public ones,
  a direct payoff from the segmented encryption added in 0.10.0. Encrypted files that
  live only on remote servers, and files still in the pre-0.10.0 whole-file format,
  are fetched and decrypted whole before they play, as they were before.

- **`nip11_contact`** publishes an administrative contact in the NIP-11 relay document.
  NIP-11 validators flag a document without one, so it now defaults to your owner npub,
  which was already public in that document's `pubkey` field. Set an email or URI to
  publish that instead.

### Changed
- **Settings, Help, Shared, the peer links, pinning and search no longer reload the
  page.** They navigate in place like the rest of the app, so they are faster and no
  longer interrupt playback. Those links opted out of in-place navigation because each
  page inlined a different stylesheet, and swapping only the page body would have left
  the new page wearing the old one's CSS; the three pages now share one bundle, which
  removes the reason. Costs about 8.6 KB on the library page against the 62 KB it already
  inlined, and saves the round trips a real page load spends revalidating scripts.

  Plenty still reloads on purpose, including sign out, downloads, and every form in
  Settings. The theme and layout controls in particular cannot become in-place
  navigation yet, because they set an attribute on the document root and swapping the
  page body never touches it.

### Performance
- **Quota checks no longer scan a member's whole library on every upload.** The check
  summed the size of every blob a member owns, on the single database connection, each
  time anything was stored, so it grew with the library and a long scan queued unrelated
  blob reads behind it. Now memoized per member and recomputed only when that member's
  ownership actually changes. Invisible unless you set quotas, and most instances do not.

### Notes
- A genuine page load still stops playback: a browser refresh, or one of the few
  remaining controls that reload deliberately. The queue and position are saved, so the
  player comes back paused where you left it rather than losing the track.
- Track names come from the filename. Reading titles, artists and cover art from the
  files themselves is the next phase of this work, not in this release.

## [0.13.1] - 2026-07-31

**Security release.** Closes an authentication bypass that let anyone sign in as any
member, including the owner, and a related escalation that let an existing member claim
the owner's identity. Both came from trusting a signer's word about who it speaks for.
Also brings NIP-46 conformance for the bunker sign-in: your signer can now name hanami
instead of showing a bare pubkey, and it is told when a session ends.

### Security
- **Sign-in accepted a NIP-05 address, which let anyone take any member's session.**
  Alongside `bunker://` URIs, the sign-in box also accepted a `user@example.com`
  identifier, resolving the signer's pubkey and relays from that domain's
  `.well-known/nostr.json` (older NIP-46 allowed this; the spec has since removed it).
  That form has no identity binding: the domain owner serves the well-known document AND
  answers the `get_public_key` request hanami takes the session identity from, so they
  could claim to be any member. Since npubs are public, an attacker could point hanami at
  a domain they control and land in the **owner's** dashboard, with the admin powers that
  carries: adding and removing members, changing quotas, and purging a member's files.
  Private file contents were never exposed, because reading those needs genuine NIP-44
  decryption a fake signer cannot perform.

  `bunker://` was never affected: the URI names the signer's pubkey, and every NIP-46
  request is encrypted to it, so completing the handshake proves possession of that key.
  hanami now accepts only `bunker://`, which is also what NIP-46 now specifies. The
  sign-in UI never advertised the NIP-05 form.

  **Upgrade if your instance is reachable by anyone but you.** There is no workaround on
  an older build short of blocking `/connect`, and the attempt is not distinguishable
  from an ordinary sign-in in the logs.

- **A signer's claimed pubkey is now proven, closing a member-to-owner escalation.**
  Refusing NIP-05 removed the unauthenticated path but not its root cause: hanami still
  took the session identity from the `get_public_key` reply without checking the far end
  held that key. NIP-46 deliberately allows a signer's own pubkey to differ from the user
  pubkey it reports, so one signer can serve several users, which means that reply is an
  unauthenticated assertion. For an ordinary NIP-46 client that is harmless, it only
  mislabels a display name. hanami feeds it to the member and owner checks, which made it
  an access-control decision.

  So an **existing member** could point hanami at their own bunker, passing the sign-in
  preflight on their own key, and have it report the owner's pubkey. They received an
  owner session: member and quota changes, settings, and purging another member's blobs
  off disk. Unlike the NIP-05 bypass this needed an account you had already whitelisted,
  so a single-owner instance was never exposed, and it could not sign or decrypt anything
  as the owner.

  hanami now proves the claimed key before it becomes an identity. When the signer's own
  pubkey is the one it reports (nsec.app, Amber, the common case) the handshake already
  proved it, so nothing changes and there is no extra prompt. When they differ, which is
  legitimate for a multi-user signer and also the shape of the attack, hanami encrypts a
  random nonce to the claimed key and asks the signer to decrypt it. Only the holder can.
  The challenge is a decryption rather than a signature on purpose, so no signed artifact
  is produced that could be replayed elsewhere.

  **Restoring a session re-proves it too, which is what makes this upgrade retroactive.**
  A session established on an older build carries a pubkey that was never proven, so
  checking a signer's answer against it would only confirm that the two agree, which is
  exactly what a signer lying consistently produces. Without this, anyone who had already
  escalated would have kept their session across the restart that deployed the fix. A
  signer that now fails to prove a persisted identity has that session dropped and logged
  rather than retried; a signer that is merely offline or slow is still retried as before,
  since only an answer actually received can convict. A refused sign-in is logged too,
  naming the signer key that attempted it.

### Fixed
- **Your signer shows "Hanami", not hanami's client pubkey.** NIP-46 lets a client send
  `optional_client_metadata` (name, url, image) with its `connect` request, and says to do
  so for `bunker://` connections precisely because that token carries nothing identifying
  the client. hanami sent none, because go-nostr's `ConnectBunker` only ever sends
  `[pubkey, secret]`, so hanami now issues `connect` itself. Sessions that already exist
  keep their old, unlabelled entry: sign out of hanami and sign in again with your bunker
  URI to get a labelled one, and note it appears as a NEW connection, because hanami mints
  a fresh client key per sign-in. Per the spec this is a display hint only: it is
  unauthenticated and a signer MUST NOT use it for authorization. The icon is served by
  the instance itself rather than the CDN the NIP-11 document uses: that default exists so
  relay-directory crawlers don't load the operator's server, but a NIP-46 icon is fetched
  by exactly one device, the user's own signer, so a CDN there would log their IP on every
  approval prompt.
- **Ending a session tells the bunker.** hanami sends NIP-46's `logout` whenever it
  destroys a client key for good: signing out, a key rejected at sign-in for not being a
  member, the owner removing a member, the oldest session dropping at the per-account
  session cap, and a restore abandoned after its handshake already succeeded. The signer
  can then release an approval nothing will ever use again. A restart deliberately does NOT send it: that session is meant to
  resume with the same client key and no re-approval. Best-effort and bounded, since an
  unreachable bunker must not delay anything, and the local client key is discarded either
  way.

- **A member's durability scrub stops when they can no longer sign for it.** A scrub
  signs every mirror and upload it performs, so once a member's last session ended its
  repair half could only fail, burning a 45-second bunker timeout per attempt with twelve
  in flight, for as long as their blob list lasted (the repair cap counts successes, so it
  never bounded a fully failing run). Its unsigned half kept going regardless: hanami went
  on probing a removed member's servers and pulling their blobs, still acting for someone
  it had been told to stop serving. A scrub is now cancelled when its member's last
  session ends, and an aborted run neither records itself as a completed verification nor
  leaves its partial counts on the durability panel.
- **A bunker sign-in no longer leaks its relay connections.** Every bunker sign-in that
  reached its signer's relay built a pool nothing ever closed, so the socket stayed open
  for the life of the process, along with its reader and writer goroutines and a 29-second
  keepalive ticker. That included attempts that were never approved and keys rejected as
  non-members after connecting. A fresh sign-in's pool now belongs to its session and is
  closed when the session ends or the attempt fails; a restored session instead rides the
  shared process pool, which is not per-sign-in and so never leaked. Closing needs both a
  relay close and a pool cancel, because go-nostr builds each relay on its own background
  context, so cancelling the pool alone leaves the socket up.

### Notes
- `switch_relays` and `nostrconnect://` are deliberately not in this release. The relay
  switch needs a live connection rebuilt (go-nostr fixes a bunker client's relays at
  construction) plus a change to the persisted session, and `nostrconnect://` is a new
  sign-in flow rather than a fix.

## [0.13.0] - 2026-07-30

Full Blossom protocol compliance. The hzrd149/blossom-compliance suite now passes clean:
0 warnings, 0 failures, and 8 skips that are all optional features reported honestly
rather than faked.
The suite was run locally against source with the test identity whitelisted as a member;
the previous deployed run scored 27 pass / 50 warn / 6 fail, almost all of it one root
cause: the CSRF guard answered unauthenticated Blossom probes with 403, so spec-following
clients never got the 401 that tells them to attach auth. Shipped with a four-lens review
(performance / security / DRY / philosophy) of the whole diff, its confirmed findings
fixed. No data or event-kind changes.

### Security
- **The raw wire `/upload` now reserves quota against in-flight uploads**, as the
  dashboard's own upload paths already did, closing the bounded overshoot a member could
  previously race by uploading concurrently.
- **Cross-server token replay is rejected.** hanami's client hands signed BUD-11 tokens
  (tagged with the target's hostname) to every Blossom server a member uses, but nothing
  inbound checked that a token was signed for *this* server, so a hostile or compromised
  server in a member's own server list could replay their list/upload/delete tokens here
  (enumerate their blobs, burn their quota, delete their files). Every wire gate now
  rejects a token whose `server` tag names none of the hosts this instance answers to:
  the host the client actually dialed, the configured `service_url`, and any
  `allowed_hosts` alias. Federation is unaffected, since a peer reached at a `.fips`,
  Tailscale, or LAN name signs for the name it dialed; tokens with no `server` tag at all
  (some third-party clients) are unaffected too.
- **Upload slots can no longer be held by strangers.** A self-signed (or replayed) valid
  token used to reach khatru's handler, which allocates the client-declared Content-Length
  and holds an ingest slot before running the member gate; wrong-audience and non-member
  tokens are now rejected before either.
- **A khatru delete crash is fenced off.** khatru's delete handler nil-dereferences on a
  missing token for any 65-char path; the guard's 401 pre-check now matches khatru's own
  route shape exactly (not just hex paths), so no deletable path reaches the panic.
- **Request headers are capped at 32 KB.** Go's 1 MB default let an unauthenticated
  client send an oversized BUD-11 token whose parsing and signature verification cost
  around 19 ms of CPU before any membership check could reject it.
- **A stale `/list` token can no longer be handed to the wrong server.** The signed-token
  cache keyed on a hostname derived with a plain `url.Parse`, which is empty for a
  scheme-less server URL, so every such server collapsed onto one cache entry and could
  receive a token signed for a different one.

### Added
- **NIP-94 file metadata in blob descriptors (BUD-08).** Upload, media, and mirror
  responses carry a `nip94` field (`url`, `m`, `x`, `size`) so a client can build a
  NIP-94 event from an upload without re-deriving it. hanami still publishes no
  standalone `kind:1063` events of its own, which stays a deliberate choice.
- **`PUT`/`HEAD /media` (BUD-05) as identity optimization.** hanami transcodes nothing, so
  the "optimized" result is the original bytes, stored under the member's ownership with
  the same size cap, ingest slot, and `X-SHA-256` verification (409 on mismatch) as
  `/upload`. Previously khatru redirected `/media` to `/upload`, whose `t=upload` check
  rejected every valid `t=media` token, so clients uploading via `/media` simply broke.
- **`GET /list/<pubkey>` pagination (BUD-12).** hanami now owns the list endpoint:
  `cursor`+`limit` pagination (descending by upload time, the cursor entry excluded, a
  vanished cursor ends the listing instead of re-sending duplicates), `since`/`until`
  filters, and 400 on malformed query parameters. khatru ignored every query parameter, so
  a paging client silently re-fetched the full list each page. Policy is unchanged:
  members only, and only your own list.
- **`Access-Control-Max-Age` on preflights**, so browsers cache the CORS answer for a day.

### Fixed
- **Unauthenticated Blossom wire requests now reach the protocol's own auth flow.** The
  Blossom mutating endpoints (`PUT /upload`, `/media`, `/mirror`, `/report`, `DELETE
  /<sha256>`) are CSRF-exempt by path: they never consult cookies (every mutation is gated
  on the BUD-11 signed event inside the handler), so there is no ambient authority for a
  CSRF page to ride, and blocking them broke the probe-then-authenticate flow every real
  client uses. Cookie-authed dashboard routes keep the full CSRF guard.
- **`Access-Control-Allow-Origin: *` on every response (BUD-01).** The dashboard routes
  (including `GET /`) lacked it; the wildcard never exposes credentialed responses, so
  cookie-authed pages stay unreadable cross-origin.
- **`PUT /upload` verifies a declared `X-SHA-256` against the actual bytes** and answers
  409 on mismatch (khatru ignores the header). Members only, so anonymous clients can't
  use the check as a memory lever.
- **`HEAD /upload` (and `/media`) validate the declared headers per BUD-06**: 411 for a
  missing `X-Content-Length`, 400 for a malformed length or missing/malformed `X-SHA-256`,
  413 over the size cap. khatru accepted anything.
- **Invalid or expired upload tokens draw 401, not khatru's hardcoded 404**, and an
  unauthenticated `DELETE` draws 401 instead of crashing khatru's handler (which
  nil-dereferences on a missing token; unreachable before the CSRF exemption, guarded now).
- **`DELETE` requires the token's `x` tag to name the blob being deleted.** khatru's
  `server`-tag fallback let a delete token for one blob remove any other blob the holder
  owned. Deleting a blob that doesn't exist is now a 404, not a silent 200.
- **`PUT /mirror` answers 409 (not 403) when the fetched bytes hash to nothing the token
  committed to**, per BUD-04, and the already-have-it fast path returns the stored blob's
  real size and type instead of zeroes.
- **`PUT /report` answers an honest 501.** khatru's handler reads zero body bytes and 400s
  every report while looking like support; hanami doesn't process reports, and now says so.

### Documentation
- **A BUD support table in the README**, stating per BUD what is implemented and what
  isn't (no `/report`, `/media` is identity-only so it strips no EXIF),
  plus the caveat the score hides: compliance means a whitelisted npub's client works, not
  that any stranger's client can upload.
- **`allowed_hosts` is documented as the Blossom token audience**, not just a Host
  allowlist.

### Changed
- **hanami owns `PUT`/`HEAD /upload` outright**, as it already did `/media`, `/mirror`,
  and `/list`. khatru re-buffered and re-hashed the blob a second time (doubling peak
  memory for any upload that declared `X-SHA-256`), re-verified a token just verified,
  and wrote a descriptor with no room for BUD-08's field. One implementation now serves
  `/upload` and `/media`, an upload that declares `X-SHA-256` holds one copy of the blob
  rather than two (hanami's own client never declared it, so its uploads were already
  single-copy), and the
  guard sheds the pile of pre-checks it needed to patch khatru's behavior from outside.
  khatru's `RejectUpload` hook is kept as a backstop for a bare relay, like `RejectList`.
- **Chunked uploads work.** khatru rejected any upload without a `Content-Length` with a
  400; they are now accepted and bounded by the same size cap.
- **Stored content types are more accurate, and a few change.** The type is derived by
  sniffing the bytes, with the client's declared type honored where sniffing is
  structurally blind: JSON, CSV and other text formats keep their real type instead of
  being flattened to `text/plain`, and an APK is no longer recorded as a plain zip.
  Extensions for common types are pinned rather than taken from the host's MIME table,
  which varied between machines. Existing blobs are untouched; this affects new uploads.

## [0.12.4] - 2026-07-25

Full audits of both remote-signer flows (NIP-07 browser bridge, NIP-46 bunker), closing
every drop window found, plus a four-lens review (performance / security / DRY /
philosophy) of everything shipped since 0.12.0, with its confirmed findings fixed. No data
or event-kind changes.

### Security
- **Removing a member now also voids their on-disk session.** Membership is re-verified
  whenever a persisted session is (re)installed (restart restore, and the new pending
  bunker-restore retry), and removal evicts pending restores too, so a member removed while
  their bunker was reconnecting can no longer be silently reinstalled by a later successful
  retry.
- **A stuck bunker session's stored credential now expires.** A bunker entry that keeps
  failing to reconnect is retried across restarts for 7 days, then dropped, so an abandoned
  bunker doesn't leave its key-equivalent client secret on disk indefinitely. The data-dir
  file inventory (session.json, profiles.json) is now documented in the threat model.

### Fixed
- **Relay reseeding retries promptly during an outage.** The per-event reseed cooldown was
  charged before publishing, unverified, so during a relay outage each failed reseed
  silently deferred the next real attempt by 10 minutes. The full cooldown is now charged
  only once a relay accepts; failures retry on a short window, so a recovering relay is
  repopulated promptly.
- **Stale signing jobs are no longer replayed to the next browser.** A queued sign whose
  waiter had already timed out could be handed to the next page's signer loop, burning
  extension work (possibly an approval prompt) on a result nobody was waiting for. Jobs now
  carry their deadline and expired ones are skipped.
- **Concurrent settings changes can no longer corrupt a prefs file.** The remaining
  fixed-temp-name persistence paths (durability prefs, instance prefs, peers, profiles) now
  share the same unique-temp atomic writer the session file already used.

### Changed
- **Background drive publishing is now a bounded, coalescing queue.** Instead of one
  background goroutine per mutation, pushes drain through a fixed worker pool, and a node
  edited again while a previous version still waits is replaced in place (drive nodes are
  replaceable events, only the newest version matters). A large import against a hanging
  relay stays flat on memory and converges to the newest state; overflow falls back to the
  durable-store reseed.
- **Auth-requiring Blossom servers are remembered.** After a server first answers `/list`
  with 401, later refreshes send the cached token upfront instead of paying a wasted
  unauthed request every time.

### Fixed
- **NIP-07: the signer no longer looks disconnected mid-session.** UI readiness (the
  reconnect banner, drive gating) keyed on the instantaneous poller count, which is
  legitimately zero between poll cycles and while the extension performs a job, so random
  renders flashed the banner or took the degraded path. Readiness now uses the same
  recent-activity rule the signing hub itself applies.
- **NIP-07: signing keeps up during navigations and approval prompts.** The page's signing
  loop now handles jobs concurrently with polling (an extension approval prompt no longer
  stops the heartbeat), posts results so they survive a page unload (keepalive + one retry),
  and fails any still-unanswered job fast when the page navigates, so the daemon retries
  against the next page instead of stalling out its 45s job timeout. The loop also waits
  briefly for a late-injecting extension, and the Help page now runs it too (sitting on Help
  used to leave the signer offline).
- **NIP-46: a silent bunker can no longer hang operations.** Bunker round-trips had no time
  bound of their own, they blocked until the caller gave up, which for a dashboard mutation
  meant the ~30-minute request timeout and for session restore meant forever. Every bunker
  call is now capped (45s, matching the browser bridge) and the restore handshake at 30s.
- **NIP-46: a bunker outage at startup no longer signs you out.** A failed bunker restore
  used to be pruned from disk, so a momentary relay or bunker hiccup while hanami started
  meant a full re-approval. The session is now kept, retried in the background (15s to 4m
  backoff), and preserved across restarts until it reconnects; only a permanently-broken
  entry (malformed URL) is pruned. Restores also run concurrently, so one slow bunker no
  longer delays other sessions.

## [0.12.3] - 2026-07-25

### Fixed
- **"Browser signer not connected" no longer fires during normal use.** The NIP-07 signing
  bridge is a single browser poll loop, so concurrent or rapid sign requests (notably a burst
  of cross-server `/list` authorizations for the durability view) raced the one poller and
  fast-failed whenever it was momentarily busy signing another job or between poll cycles.
  Signs now queue for the returning poller when the browser has polled recently, instead of
  failing, so they succeed (serially) rather than erroring. The graceful fallback for a
  genuinely absent browser (a closed tab, or the first render before the loop starts) is
  unchanged.
- **Listing external servers rarely needs the signer now.** hanami signed a BUD-11 `/list`
  token upfront for every declared Blossom server on every durability pass. It now tries
  `/list` unauthed first (most servers serve it publicly) and signs only when a server
  actually returns 401/403, so the common case makes no signing request at all, far fewer
  round-trips to the browser signer (and, ahead of the mobile app, far fewer signer prompts).
  A `/list` that can't sign because no browser is connected (an auth-requiring server at a
  page-load boundary) is now silent, it falls back to HEAD-based durability, so it no longer
  spams the log as a failure.
- **A wallpaper (or any preference) no longer silently reverts to an older value.** Setting a
  preference updates the browser immediately and then persists it in the background, which
  requires signing via the NIP-07 bridge. If that sign hit a momentary bridge gap (a reload
  or hard-refresh restarting the poll loop), the write was dropped, so the durable copy kept
  the old value and a later background refresh reverted to it. The background write now
  retries through a transient signer gap, so the change actually persists. (The write also now
  logs when it ultimately can't persist, instead of failing silently.)
- **A flaky sign-in no longer shows "1 copy, add a server" or a generic avatar.** Your Blossom
  servers (kind:10063), relays (kind:10002), and profile (kind:0) are resolved over relays via
  a first-to-answer lookup that a slow or unreachable relay can transiently miss, which left a
  new session with no servers (durability then counted only the built-in store) and no profile
  picture. Three fixes: a new session inherits the servers/relays already known for the same
  key instead of starting empty; background discovery retries when the server list comes back
  empty; and a resolved profile is persisted (and a transient empty kind:0 fetch no longer
  blanks an already-resolved avatar), so the header survives a restart or a discovery outage.

## [0.12.2] - 2026-07-25

### Changed
- **Drive changes apply instantly; relay publishing moved to the background.** Moving,
  adopting, renaming, deleting, or foldering a file (anything that updates the encrypted
  drive index) now returns the moment the change is written to the local durable store, then
  publishes to your relays in the background, instead of blocking on a relay round-trip per
  file. A bulk move of many files that could take ~45s is now near-instant. The change is
  still durable when it is made (the local vault is the system of record and reseeds relays),
  and a momentarily unreachable relay no longer stalls or fails the operation, it just
  catches up.

### Fixed
- **The desktop wallpaper no longer intermittently disappears.** It was painted with
  `background-attachment: fixed`, which some browsers drop after a scroll or compositing
  change (a page reload brought it back). It is now painted on a fixed, full-bleed layer
  behind the window, so it repaints reliably and stays put. No change to how a wallpaper is
  set or stored.

## [0.12.1] - 2026-07-25

A follow-up to 0.12.0's branding change. No breaking changes to data or event kinds; the
only config change is that the short-lived `icon_path` / `banner_path` keys are gone (they
were new in 0.12.0 and served only the sign-in-card image).

### Fixed
- **NIP-11 icon/banner no longer point at your own server.** 0.12.0 advertised the relay
  document's icon/banner as `service_url + /icon|/banner`, which made relay-directory
  crawlers (nostr.watch, clients) fetch those images from your instance instead of a CDN.
  They now default to a CDN again and are overridable with `nip11_icon_url` /
  `nip11_banner_url` (your own CDN for custom directory branding, or your `/icon` and
  `/banner` if you'd rather self-host and accept the crawler traffic). The sign-in card still
  serves its banner same-origin, as its strict CSP requires.
- **Removed the `icon_path` / `banner_path` config** added in 0.12.0. The sign-in card always
  shows the built-in hanami banner; NIP-11 directory branding is set with the `nip11_*_url`
  keys above. (The keys were new in 0.12.0 and served only the sign-in-card image, which no
  one needed to customize; dropping them keeps one obvious knob instead of two similar ones.)

## [0.12.0] - 2026-07-24

The first release intended for public use: readiness hardening and honesty. A documented
threat model, plus multi-tenancy and denial-of-service fixes. No breaking changes; the
config format, event kinds (30630/30078), and data-dir layout are unchanged.

### Added
- **A threat model** (`docs/threat-model.md`): hanami's trust boundaries, security
  guarantees, and honest known limitations (inherent, bounded residuals, and the
  bunker-crash availability note), cross-linked from SECURITY.md. The point-in-time review
  logs moved to `docs/reviews/`.

### Changed
- **First-run onboarding**, from a review of the fresh self-hosting-operator journey:
  - The sign-in page explains how to get a Nostr signer (Signet, Amber, Alby, nos2x),
    surfaces NIP-07 errors instead of a silently-vanishing spinner, and bounds the bunker
    connect to ~25s so a wrong relay shows a message instead of hanging. It also shows the
    instance banner as a header strip, served from the instance's own origin so it stays
    CSP-clean.
  - A single-server instance no longer reports its one copy as green "All synced": the seal
    line, durability modal, and settings now say "1 copy, add a server" and nudge a second
    location, rather than reassuring an operator who has zero redundancy.
  - Private is always visible in the sidebar (not hidden until you have a private file), the
    empty state links the quick guide, and the first-upload result teaches the next step
    instead of dead-ending.
  - Setup docs make `owner_npub` the one required field (the README no longer builds an
    instance with no admin), the Docker plaintext-HTTP warning is documented as expected,
    and the config placeholder fails loudly if left unedited.
- **Instance branding is operator-configurable and self-hosted.** The icon and banner ship
  embedded (no external image host), are served from the instance's own origin at `/icon`
  and `/banner`, and the NIP-11 relay info advertises those instead of a shared URL, so each
  deployment brands itself. Point `icon_path` / `banner_path` at your own image files to
  replace the built-ins; the content-type is sniffed from the file, not the extension.

### Fixed
- **Your own server is no longer treated as a second, remote copy.** When your instance's
  own URL is also in your NIP-65 server list, the "Copy to servers" pickers no longer offer
  it as a target (it is already "This server"), and the durability scrub no longer HEAD-
  probes and records it as a remote location. Recording it had double-counted the built-in
  store, so a file on This server plus one remote server showed "3x" instead of "2x".
- **A transient relay failure can no longer blank your server list.** The discovered
  Blossom server list (and relay list) is now persisted and restored on restart, and an
  empty discovery result (a slow or unreachable relay) never overwrites a good list. Before,
  a relay hiccup at startup could wipe your servers until the next successful discovery,
  which hid them from the sidebar and settings and made durability look broken.
- **Bootstrap relays are configurable** (`bootstrap_relays`). The relays hanami uses to
  discover your NIP-65 relay list are no longer a fixed hardcoded set: if the defaults are
  dead or unreachable from your host (say a network path to a relay provider goes down),
  point discovery at relays you can reach that hold your list, no code change or relay
  swapping. Together with the persisted server/relay list, discovery survives a relay
  outage instead of blanking.
- **A "single copy" warning no longer fires when you actually have redundancy.** The
  "add a server" nudge now keys on how many distinct locations you can reach (built-in store
  + remote servers + synced peers), not on a redundancy target you deliberately lowered, so
  a multi-server instance set to keep one copy is no longer told it has only one place. The
  Settings storage count now includes synced backup peers too, matching the durability panel.
- **Concurrent sign-in/discovery can no longer corrupt the session file.** Persisting the
  discovered server/relay list turned session saves into a background, per-session operation,
  so a restart (or several sign-ins at once) could write the file simultaneously and leave it
  unparseable, logging everyone out on the next start. Saves are now serialized and each
  writes a unique temp file before the atomic rename, and an unchanged list skips the write.

### Security
- **A co-owner can no longer shift another owner's file metadata.** On a multi-tenant
  instance, two members who upload the identical bytes share one content-addressed blob
  row, so one could change the other's displayed MIME type and upload time by re-uploading.
  Owner-facing display now reads the MIME and upload time from each owner's own (per-user,
  encrypted) drive node, falling back to the shared row only for unindexed blobs, which have
  no per-owner metadata by nature.
- **Storage quotas hold against simultaneous uploads.** hanami's own upload paths now
  reserve a member's (or backup peer's) quota under a lock before writing, so several
  uploads at once can no longer each pass a stale committed-only check and collectively
  overshoot. The raw Blossom `/upload` wire path keeps its existing pre-check, so a member
  deliberately racing the direct API can still overshoot their own quota by a bounded
  amount (roughly the concurrent-upload limit times the max upload size).
- **A finite whole-request timeout by default.** The server now applies a configurable
  read and write deadline (`request_timeout_sec`, default 30 minutes) so a slow client
  dribbling a request body or draining a response can no longer hold a connection
  indefinitely when no reverse proxy bounds it. It is generous because a max-size upload or
  download on a slow link is legitimate and no handler streams a long-lived response; the
  required reverse proxy should still set a tighter connection-level bound. Set it negative
  to disable.

## [0.11.0] - 2026-07-24

A whole-codebase security, performance, and durability audit (`docs/reviews/audit-0.11.0.md`)
plus operator-facing hardening. No breaking changes: the config format, event kinds
(30630/30078), and data-dir layout are unchanged.

### Added
- **Graceful shutdown.** On `SIGTERM`/`SIGINT` hanami drains in-flight requests and
  checkpoints its databases before exiting, so a clean stop leaves a self-contained,
  backup-safe `data_dir` (previously the SQLite write-ahead logs were left dirty).
- **A backup guide** (`## Back up your data` in DEPLOY.md): the exact files to back up,
  why to stop hanami first (or use a snapshot), and a stopped-container Docker recipe.
- **A valid NIP-11 relay information document**: the owner's pubkey (hex), the running
  version, a description, and a banner/icon, so relay explorers show hanami correctly.

### Changed
- **Faster uploads and edits.** Publishing a change now returns as soon as the first
  relay accepts it (and finishes the rest in the background) instead of blocking on the
  slowest relay, so a slow relay no longer stalls every folder/file action.
- **Faster library rendering on large drives**: memoized per-render derivations and
  page-window materialization cut a typical render by roughly 30%.
- **Stronger power-loss durability**: the drive-index vault and the share database now
  use `synchronous=FULL`, and blob writes fsync before the atomic rename.
- **Reads no longer starve uploads**: thumbnails, views, private reads, copy, and mirror
  use a separate concurrency limiter, so a slow remote fetch can't block uploads.
- **The interface no longer stalls on a slow signer.** Renders used to re-sign a `/list`
  token per server through your bunker on every refresh and unlock the drive key on the
  request path, so a slow bunker made pages take tens of seconds. Now list tokens are
  cached, the drive check never triggers a signer round-trip on the render path, and a
  page paints from the last-good view and refreshes behind it, so it never blanks to an
  empty folder while a refresh runs.
- **The library paints instantly after a restart.** The drive index and key are now read
  from the durable local vault first and the relays reconciled behind the paint, so a cold
  start (empty in-memory cache) renders your files from local storage in milliseconds
  instead of waiting on a NIP-65 relay read, which could leave the library looking empty
  for several seconds. A change made on another device still lands, captured from the
  relays on the next background reconcile.
- **Durability "at risk" now makes sense.** The redundancy target is capped at what you
  can actually reach (built-in store + your servers + backup peers), so a file on every
  place you have reads as safe instead of "at risk" against an impossible number, and a
  synced backup peer counts as a real off-instance copy.
- The **settings page loads immediately**: its durability counts load lazily instead of
  blocking the whole page on a full library scan.
- The **sidebar shows how many active share links you have**, next to "Shared".

### Fixed
- **Drive-key fork guard.** hanami no longer risks minting a second drive key (which
  would orphan your existing files) after an inconclusive relay read; it now requires a
  relay to authoritatively confirm no key exists before creating one.
- **Corrupt vault self-heal.** A corrupt drive-index vault is now sidelined and rebuilt
  (relays and peers reseed it) instead of silently dropping to a non-durable in-memory
  vault on every restart.
- A member purge no longer briefly freezes the whole instance; signing out no longer
  leaves your decrypted file list in memory; a per-render full-table scan was removed;
  and a backup peer that under-reports its list no longer shows as "perpetually behind".
- **The Shared links page no longer stacks duplicate copies of itself.** Its "a recipient
  profile is still resolving" poller re-rendered through a self-referential swap that
  appended a fresh copy of the pane on every tick; it now refreshes the pane in place via
  an out-of-band swap (the same pattern the Peers poller uses).
- **SVG images now show thumbnails and previews** (public and private files). They were
  routed through the raster thumbnailer (which can't decode SVG) and showed a broken
  image; they now render inline as images under a strict `Content-Security-Policy` that
  renders the vector art but neuters any embedded script or external reference.

### Security
- Closed a cross-tenant upload-starvation denial-of-service and hardened a NIP-46 bunker
  crash path (a bad bunker response now yields a survivable restart, not a hung unit).
  Full findings and the coverage record are in `docs/reviews/audit-0.11.0.md`.

## [0.10.0] - 2026-07-23

Implements the encrypted-drive NIP's private-blob format and streams private files
end to end, so hanami is spec-compliant and no longer memory-bound on file size.

### Added
- **Segmented AEAD for private files.** Private blobs are now encrypted with the
  streaming segmented AEAD format defined in the NIP: 64 KiB AES-256-GCM segments with
  a per-segment nonce derived from a counter plus a last-segment flag, concatenated
  into one content-addressed blob (`encv: 1`, no stored nonce). Reordering or
  truncating segments fails the tag. New private nodes also carry `ox` (the plaintext
  hash) for integrity and dedup.
- **Streaming large private files, no OOM.** Encryption and decryption run one segment
  at a time, so a multi-GB private file uploads and serves with bounded memory. Uploads
  spool the ciphertext into the local store as they encrypt (hashing on the fly), then
  stream it out to each remote server; serving a local private blob streams straight to
  the response and honors HTTP Range, so media seeks without decrypting the whole file.

### Changed
- Finalized the encrypted-drive NIP draft (`docs/nip-encrypted-drive.md`) and made the
  code implement it: the `encv` version marker (so the segment size can evolve), the
  optional `ox` plaintext hash, corrected private-blob rationale (ciphertext is never
  deduplicated; identity is the plaintext hash), reserved `v`/`history` for future
  optional versioning, preserve-unknown-fields, and the field names `blobHash`/`blobKey`.
- Bumped the FIPS backup-sidecar pin to **v0.4.1** (`deploy/fips-sidecar/Dockerfile.fips`),
  picking up its spanning-tree/MTU/bloom-filter fixes. v0.4.1 is wire-compatible with
  v0.4.0 and needs no config migration; FIPS remains an optional transport with no
  hanami code dependency.

### Fixed
- A four-lens review (crypto, concurrency/resource, security, correctness) of the new
  code found no high/critical issues; the low-severity findings are fixed: a failed
  local keep now shows the real reason instead of "stored"; an empty private non-image
  upload is rejected again; the share serve now also streams segmented private files
  (no whole-plaintext buffering); a failed drive-node publish rolls back the orphaned
  ciphertext; the read path treats an unknown `encv` as unsupported rather than a tag
  failure; and the empty-file segment's tag is authenticated on the streaming read
  path. Added tests pinning the segment-nonce layout and the ciphertext→plaintext size
  derivation.

### Compatibility
- New private uploads write the segmented format; existing private blobs in the old
  whole-file GCM format (pre-segmented, or Bloom-migrated) stay **readable** (the read
  path selects the format by whether a nonce is stored on the node). To move your own
  files fully onto the new format, delete and re-upload them. Public files are
  unaffected, they are plaintext blobs and were never encrypted.

## [0.9.7] - 2026-07-22

Internal cleanup and a full documentation-accuracy pass ahead of the 1.0.0
stability contract.

### Removed
- **Retired per-file reference events (kind:30064 / kind:30065).** These were a
  short-lived pre-public interim, superseded by the encrypted drive (kind 30630);
  nothing in the drive-only build read or wrote them, so their read/decode/delete
  machinery has been removed. The Bloom (`kind:30000`) → drive import is unchanged,
  so an existing Bloom library still migrates and a drive already in use is
  unaffected. (A drive index that ever held private files *only* as kind:30064 is no
  longer importable, that format only existed on pre-public developer instances.)

### Changed
- Documentation was brought fully in line with the shipped code. The drive spec's
  node schema is now complete (`deleted`, `servers`, `plainSha`, `dim`, `alt`) and
  its delete flow is documented as tombstone-first; the public-deployment backup
  guidance now covers the whole `data_dir` (the encrypted drive index and keys live
  in `eventvault.db`, `shares.db`, and `members.db`, not just `blobs/`); the systemd
  instructions create the `hanami` service user; and the README/DEPLOY docs surface
  the pre-built binary install path. Removed the implemented `plan-0.9.0.md` and the
  superseded `private-files.md`.

### Added
- A draft NIP for the encrypted drive (kind 30630) at `docs/nip-encrypted-drive.md`.

### Fixed
- The live NIP-46 (bunker) end-to-end tests are gated behind `HANAMI_BUNKER_E2E=1`
  so a known go-nostr listener race can't flake CI; the issue is documented in
  `internal/signer/bunker.go`.

## [0.9.6] - 2026-07-22

A release-engineering and documentation pass over the 0.9.5 base, the last polish
before the 1.0.0 stability contract. No behavior changes.

### Added
- **macOS and Windows binaries.** Releases now ship `darwin/amd64`, `darwin/arm64`,
  and `windows/amd64` alongside the two Linux builds (all pure-Go, statically linked),
  plus a `SHA256SUMS` file to verify downloads.

### Changed
- **Docker docs.** The README now leads with `docker pull ghcr.io/letdown2491/hanami`
  (the pre-built multi-arch image published on every release) as the quick path, with
  a `docker run` example, and keeps build-from-source Compose as an alternative.
- The config format was audited for the upcoming 1.0.0 freeze and confirmed complete
  and stable, no field changes.
- The published security-review document now elides step-by-step exploit reproduction
  while keeping the method and findings.

## [0.9.5] - 2026-07-22

A whole-product UX review pass (heuristic + hands-on, mobile first-class), polishing
the security-hardened 0.9.0 base. Every flow was walked in a desktop and a phone
viewport across onboarding, sign-in, browse/organize, upload, private files, sharing,
migration, settings, durability, and the public share-recipient page, then closed with
a completeness critic. The full method and findings log are in `docs/reviews/ux-review-0.9.5.md`.

### Added
- **Action feedback.** Failed actions now surface an error toast instead of silently
  doing nothing (e.g. uploading with no destination selected, or acting on an expired
  session), and successful folder operations (move / rename / merge / customize /
  sharing) and drive imports now confirm with a brief message.

### Changed
- **Mobile.** Touch multi-select works in the grid; the list view no longer clips its
  actions column; form fields no longer trigger iOS zoom-on-focus; touch targets are
  enlarged toward the 44px guideline; long server URLs, npubs, and `.fips` addresses
  wrap instead of overflowing; the settings server row and segmented controls reflow;
  and the public share page's Download button is a real, full-width button.
- **Copy + consistency.** Unified button labels ("Save", "Close", "Add peer/member",
  "Import N items"), a single line-art lock glyph, and the accent primary button on the
  peer/member dialogs; the "sign in with a bunker" guard messages are clearer.

### Accessibility
- Files open with the keyboard (the grid tile and list name are real links now).
- Modals move focus in on open, trap Tab, close on Escape, restore focus to the opener
  on close, and carry an accessible name; progress modals no longer steal focus on their
  self-refresh.
- Light-theme muted text was darkened to meet the WCAG AA contrast floor; the search
  field gained a visible focus ring.

### Fixed
- A private (unimportable) blob's "Add to drive" used to appear to do nothing; it now
  explains it was skipped and how to import it.
- The Bloom-migration and durability progress modals no longer replay their slide-up
  animation on every self-refresh on mobile.
- The Revoke-share action now confirms before revoking (it sat next to Done).

## [0.9.0] - 2026-07-21

hanami's first publicly available release: made for other people to self-host and
expose to the internet. This arc is about hardening, distribution, and readiness
rather than new features. Its headline is a whole-codebase security review; alongside
it, the encrypted drive becomes the default storage model and the project gains the
CI, secure-by-default warnings, community docs, and release tooling a public project
needs. The full security methodology and findings log live in
`docs/reviews/security-review-0.9.0.md`.

### Added
- **Distribution.** A release workflow builds multi-arch static binaries and a
  `ghcr.io` container image on a `vX.Y.Z` tag (guarded so the tag must match the
  built-in version), and `DEPLOY.md` documents a from-scratch reverse-proxied deploy.
- **Community + security process.** `SECURITY.md` (private vulnerability reporting),
  `CONTRIBUTING.md`, and GitHub issue templates.
- **Secure-by-default startup warnings.** hanami warns at boot about risky
  configurations: serving plaintext HTTP on a non-loopback interface, an HTTPS
  deployment whose reverse proxy is not in `trusted_proxies`, and authorized backup
  peers left without any storage quota.
- **`peer_backup_total`** config: an aggregate cap (bytes) across all authorized
  peers' backups combined, so the total disk peer backups can consume is bounded
  regardless of how many peers you authorize (`peer_quota` remains the per-peer cap).
- **`-pprof`** flag: the diagnostic pprof server is now opt-in (off by default),
  since a heap/goroutine dump can expose in-memory secrets to a co-tenant local user.

### Changed
- **The encrypted drive is now the default.** The `drive_enabled` config flag and the
  "experimental" tag are gone. A fresh instance auto-initializes an empty drive on
  first load, so new operators start on the drive with nothing to configure. An
  instance with a pre-drive (Bloom-format) library stays on the legacy view until you
  run the one-time, non-destructive Bloom import, which now surfaces only when there
  is legacy data to bring in.
- **Continuous integration** now enforces `gofmt`, `go vet`, `staticcheck`,
  `govulncheck`, and the race detector on every change.

### Security
A whole-codebase security review (5 risk-clustered phases plus a cross-cutting
completeness critic) covered the entire attack surface: the public Blossom wire,
sessions/auth, the encrypted drive and its crypto, peer federation, the file
pipelines, outbound/SSRF, templates, and secrets at rest. 26 findings were fixed
before release (no operator was ever exposed, since this is the first public build).
The operator- and user-relevant hardening:
- **Blob serving cannot execute as script.** The raw Blossom wire `GET`/`HEAD` now
  forces any non-media content-type to a download (matching the dashboard's proxy
  paths), closing a stored-XSS vector where a member could upload HTML/JS served on
  the dashboard's own origin.
- **SSRF hardening.** Nostr relay URLs (bunker sign-in and discovery) are screened,
  and `/connect` is membership-gated and rate-limited before it dials, so an
  unauthenticated request can't drive the server into probing internal hosts. A
  public instance (`restrict_servers_to_public`) screens member-supplied relay and
  server URLs to public addresses only.
- **Drive + private-file integrity.** The drive key can no longer be forked by a
  read from unreachable relays; a private file that can't be decrypted blocks the
  Bloom import rather than being silently dropped; the private-list envelope pins a
  standard nonce size.
- **Federation limits.** `/mirror` now honors the peer quota, peer backups are
  size- and aggregate-capped, the drive-event backup endpoint is peer-only, and a
  peer's blobs are no longer re-replicated outward to other peers.
- **Resource bounds.** Image thumbnail/preview decoding and blob buffering are
  concurrency-limited (a burst of large images can't exhaust memory); the sign-in
  nonce and session stores are capped against floods.
- **Secrets at rest.** The data directory is tightened to `0700` on startup so its
  SQLite stores aren't world-readable on a loosely-permissioned volume, and a
  persisted bunker URL (which can carry a connect secret) is never written to the log.
- **Dependencies.** `govulncheck` reports no vulnerabilities in reachable code; an
  earlier update to `golang.org/x/image` cleared two WEBP-decoder advisories.

### Fixed
- **Signer connection banner.** When your Nostr signer (a NIP-07 browser extension)
  is not yet connected, notably right after the server restarts, the library now
  shows a "Connecting to your Nostr signer" banner and unlocks your drive
  automatically once it is ready, instead of silently falling back to a passphrase /
  legacy view that read as data loss.
- **Drive durability on upgrade.** A pre-`source` durability vault no longer fails
  open into a silent in-memory fallback (which lost durability on a version upgrade);
  it migrates the table and reports loudly if the on-disk vault can't be used.

## [0.8.0] - 2026-07-20

Two bodies of work: a NIP-78 app-data layer that makes your preferences,
pinned favorites, and server names follow your Nostr account instead of the
browser; and an experimental encrypted drive that unifies files and folders under
one private-by-default event kind. The drive is gated behind `drive_enabled` (off
by default) while it is hardened, so a stable instance is untouched; the app-data
features apply everywhere.

### Added
- **Encrypted drive (experimental, `drive_enabled`).** Files and folders become
  one encrypted event kind (`30630`), private by default: the node's content, its
  name, parent, and per-file keys, is NIP-44-encrypted under a per-user drive key
  unlocked once per session, so relays and Blossom servers see only opaque
  ciphertext and never learn your folder structure. Folder moves are O(1)
  (id-based parents), and the library is defined by the drive index rather than
  reassembled from separate folder and private-list events, which it supersedes.
  Recent writes overlay instantly and are confirmed against relays, and deletes are
  tombstoned so they survive where NIP-09 is not honored. Hardened by an adversarial
  review before release.
- **Bloom Migration.** A one-way, non-destructive tool imports a Bloom-format
  library (folders, public and private files) into drive nodes, with a progress
  bar. Private files carry their keys across from the private list; when that list
  is passphrase-locked the modal prompts for the passphrase inline (the drive view
  no longer shows the library's unlock bar). Your original Bloom events are left
  intact so it can be re-run. It lives on its own `drive_enabled`-gated Settings
  page. Mutations are refused while a migration runs, so a concurrent change can't
  be lost to or resurrected by the import. Foldered public files import from their
  folder membership and metadata even if a server list momentarily fails, and the
  tool refuses to run when no server can be listed, so a disconnected signer can't
  produce a half-migrated drive. A **Reset drive** action wipes the drive (leaving
  your Bloom events and blobs untouched) so you can re-import from a clean slate.
- **Your settings follow your account.** Layout, sort, upload and share defaults,
  wallpaper, and Blossom-server display names now sync through an encrypted NIP-78
  app-data record keyed to your npub, so a new browser or device inherits them once
  you sign in. A per-account toggle keeps them device-local in a cookie instead, as
  before. Server names are encrypted to yourself, so relays never see which servers
  you use or what you call them.
- **Pinned favorites.** Pin any file or folder to a dedicated Pinned section in the
  sidebar for quick access. Pins are part of the synced app-data, so they follow
  your account across devices.
- **Folder color and emoji (drive).** Give a folder a muted tag color and an emoji
  badge to tell it apart at a glance. The styling lives on the folder's drive node,
  so it follows your account too.
- **Unindexed view and Add to drive (drive).** Blobs on your servers that have no
  drive node (uploads from other Nostr apps, or bytes not yet migrated) collect in
  a separate Unindexed area, so nothing looks lost. "Add to drive" adopts one or
  many into your library, and moving, renaming, or pinning an unindexed file adopts
  it too. Private ciphertext is never made public this way; it is steered to the
  Bloom Migration instead.
- **Durable drive index (drive).** The drive key and drive nodes, which otherwise
  live only on your Nostr relays, are now also kept in a durable local store (and,
  if you run peers, backed up to them) and re-seeded to any relay that has dropped
  them. So a relay pruning or losing events can no longer take your library structure
  or your private-file decryption keys with it: the next load heals from the local
  copy (or, on a fresh disk, from a peer) and repopulates the relays.

### Fixed
- **Folder counts reflect the whole subtree.** A folder's "N items" now counts its
  own files plus everything in its subfolders, so a container folder (files only in
  subfolders) no longer reads "0 items."
- **Library icon/list toggle.** Switching back to icon view from a saved list view
  now works; the Icons button carries an explicit view that overrides the saved
  preference instead of falling back to it.

## [0.7.0] - 2026-07-19

### Changed
- **Sidebar reorganized into zones.** The single flat list is now four labeled
  sections: Library (All Files, Private, Shared), Folders, Browse (Kinds, Servers),
  and Peers, so navigating your files, slicing them by facet, and watching backup
  infrastructure no longer read as one undifferentiated list. Folders and Peers are
  collapsible zones (each zone header doubles as its fold toggle) rather than nested
  parent rows.
- **Shared links is now a sidebar view.** "Shared" sits in the Library zone and
  renders inside the main shell (sidebar + chrome) instead of a separate window,
  and it left the account menu. The list is unchanged: each link with its audience,
  expiry, and revoke.

### Fixed
- **Peer backup log now names the failure.** An unreachable backup peer logged a
  bare `unreachable`; it now includes the underlying transport error
  (`unreachable: <error>`), matching the detail its sibling log lines carry. The
  sidebar's "unreachable" status is unchanged.
- **Corrected inaccurate UI and documentation copy** (a whole-project accuracy
  pass ahead of going public). Most notably the private-file description: files are
  encrypted by your hanami server with a per-file key before storage, not "on your
  device / before they leave your browser." Also fixed: sharing is on by default
  (not admin-gated), the Upload control (not the ＋ button), that revoking a share
  doesn't un-publish a public file already fetchable by hash, that uploads fan out
  to all your servers (the top is only repair-priority), the FIPS peer URL now uses
  the instance's real listen port, and Docker config-example defaults (scrub
  interval 0 is not "off", 100 MB blob cap). Across the Help page, Settings, README,
  and the empty states.
- **Empty-state mark is the hanami blossom, not the enso.** The enso (a different
  project's logo) was replaced with the five-petal blossom, blooming in on entry.

## [0.6.0] - 2026-07-19

### Fixed
- **Peer backups over a private/ULA transport (e.g. FIPS `.fips`) were blocked on
  hardened instances.** With `restrict_servers_to_public = true`, the anti-SSRF
  guard (which exists for member-supplied server URLs) also blocked outbound peer
  replication to a peer on an `fd00::/8` mesh address, logging it "unreachable".
  Configured peers are operator-trusted, so peer replication now uses an
  always-relaxed client and is exempt from that policy, so a public instance can
  back up to a FIPS peer without dropping `restrict_servers_to_public`.

### Added
- **Resize large images on upload**: an optional cap in Settings → Uploads
  (Off / 2048 / 2560 / 4096 px) downscales any image past that on its longest
  edge and re-encodes it (JPEG at quality 85, PNG stays PNG) so the stored blob
  is smaller. Runs before hashing and before the public/private split, so private
  files are resized in plaintext and then encrypted. JPEG/PNG only: GIF, WebP,
  and images already within the cap pass through untouched, and it never inflates
  a file.
- **Merge folders**: a "Merge into…" action in a folder's menu dissolves it into
  another folder: its files land in the destination and its subfolders map onto
  the destination's same-named subfolders (unioning members, deduped by hash),
  recursively; the source folder is then removed. Non-destructive: it only edits
  Nostr folder lists (hash references), never your blobs or private files.
- **FIPS-friendly federation**: `.fips` mesh hostnames are auto-allowed by the
  host guard, so a peer reachable over a FIPS transport needs no `allowed_hosts`
  entry (safe: `.fips` names resolve only via the local FIPS resolver, never
  public DNS, so they're not a rebinding vector). The node-key file
  (`<data_dir>/instance_key`) now accepts a bech32 `nsec1…` as well as raw hex, so
  one identity can drive both hanami and a FIPS sidecar. Settings → Peers shows
  the instance's `<npub>.fips` address, and `deploy/fips-sidecar/` ships an
  experimental docker-compose sidecar (the FIPS daemon reads hanami's node key,
  so there's no secret to copy). Documented in the README.

## [0.5.0] - 2026-07-18

Mobile-native pass: the file manager now feels like an app on a phone, not a
desktop window shrunk down.

### Added
- **Help page**: a new task-focused guide reachable from the account menu, in the
  same two-pane window as Settings (category nav + content). Covers getting
  started, signing in, files and folders, sharing, private files, storage and
  backups, peers, relays, and a collapsible troubleshooting FAQ. Renders the same
  on desktop and mobile.
- **Member names and an add/edit dialog**: Settings → Members now uses an
  add/edit dialog (like Peers) instead of a single inline field. Each member can
  have an optional display name and a storage cap set at the moment you add them,
  and both are editable later. Backed by a new `name` column, migrated in place on
  first run.
- **Account menu on every page**: the avatar dropdown (Shared links, Help,
  Settings, Sign out) now appears on the Settings, Shared links, and Help pages,
  not just the library.

### Changed
- **Settings reorganized**: General and Layout are merged into one **Appearance**
  pane (the read-only Identity card is gone; your full npub is now click-to-copy
  from the account menu). Your Blossom servers move out of Storage into their own
  **Servers** pane, mirroring Relays, and the two endpoint lists sit next to each
  other in the nav. **Advanced** is renamed **About**, since it's read-only
  instance info, not adjustable settings.
- **Mobile-native layout**: on a phone the file manager fills the whole screen
  (no desktop window frame, and the wallpaper controls are hidden since there's no
  backdrop to show). Navigation moves into a
  hamburger-triggered slide-in drawer, a floating action button handles upload,
  and a ⋯ overflow menu carries the view / sort / new-folder controls. Every modal
  rises as a bottom sheet. The header and footer are decluttered to fit a narrow
  screen.
- **The logo is the home button**: the brand mark links home on both desktop and
  mobile, and the redundant "Home" breadcrumb is gone.
- **Decimal (SI) sizes and quotas**: file sizes, usage, and caps now use decimal
  units (kB / MB / GB / TB, where 1 MB = 1,000,000 bytes), so they match what
  macOS, Android, and drive labels show. Member and peer quotas are entered in GB,
  the per-upload blob cap is an even 100 MB, and the request cap is 200 MB. The
  library footer reads "… MB used here" to make clear it's this server's usage.

### Fixed
- **Dropdown menus opened past the screen edge on mobile**: the folder and toolbar
  ⋯ menus now stay within the viewport on both sides.
- **The account-menu npub was shown full-length** on the Settings, Shared links,
  and Help pages; it's now shortened to match the library.

## [0.4.0] - 2026-07-17

### Added
- **Federation peers (private backup tier)**: a new Settings → Peers pane for
  federating with your own other instances, kept private and out of your public
  kind:10063 server list. A peer is described by its **URL** (where this instance
  backs up to) and/or its **node key** (whose backups this instance accepts), so a
  relationship can be outbound, inbound, or both. Peers are a backup tier only,
  never browse locations. They can be seeded from `[[peers]]` in `config.toml`
  (pinned) or added in the UI (an "Add a peer" dialog, rename/remove inline).
- **Autonomous backup replication**: each instance generates a persistent **node
  key** (`instance_key` in the data dir) and, in the background, streams a copy of
  its blobs to every peer it has a URL for, with no signed-in user and no signer
  prompts. It preserves peer isolation by streaming the bytes itself rather than
  handing a peer any public-server URL (so a peer never learns your public servers,
  and it stays NAT-friendly). HEAD-before-push so it's idempotent, bounded per
  pass, and self-reschedules until a large backup catches up. Private files
  replicate as ciphertext.
- **Peer-key authorization**: a peer's node key authorizes its inbound backups on
  its own, so the member whitelist stays humans-only. Give a peer your node key
  (shown in the Peers pane) and it accepts your backups; add its key and you accept
  its. The Blossom upload/mirror gate now accepts a member **or** an authorized
  peer key.
- **Live backup status**: the sidebar's Peers section and the Peers pane show each
  peer's backup progress (`N/N`, a percentage that climbs during an initial
  backup, and a reachability dot), refreshed in place without a page reload.
- **Peer storage quotas**: cap how much an authorized peer may back up here.
  `peer_quota` (config) sets a global default in bytes (0 = unlimited), and a
  per-peer `quota` overrides it. Both are editable in Settings → Peers, via an
  add/edit peer dialog that also handles the URL, node key, and name.

### Changed
- **Sidebar rework**: the sections (Folders, Kinds, Servers, Peers) are now
  collapsible, with the fold state remembered per browser. Content filters
  (Folders, Kinds) sit above storage locations (Servers, Peers); section headers
  are row-weight and carry a count. Counts abbreviate at scale (`1.2k`, `1.2M`) so
  a large library never overflows the column. Peers are surfaced as their own
  section showing backup status, distinct from the browsable server list.

### Fixed
- **A restored NIP-07 sign-in came back mislabeled as a bunker session** (and, when
  a startup race went the wrong way, with no working signer). Session restore now
  runs after the browser-signer factory is installed, so a persisted NIP-07 session
  rebuilds its browser-bridge signer and is identified correctly.

## [0.3.0] - 2026-07-16

### Added
- **Public files are shareable too**: public files now get "Share…" (server-
  mediated, Anyone/npub + expiry) alongside "Copy public link". A public share
  carries no key and is served as-is at `/s/<id>/raw` (no sha leak), so a link
  holder's access really is gated by expiry/revoke; the dialog is honest that a
  public blob stays reachable by anyone who already has its hash. Single-file
  sharing no longer needs a live signer (a public file has no key to capture).
- **Per-folder share policy**: a folder menu toggle ("Don't allow sharing" /
  "Allow sharing") that marks a folder non-shareable. It rides on the folder
  event's Bloom `share-policy` tag (preserved through rename/move), and inherits
  down the whole subtree: a non-shareable folder blocks the folder share, the
  private-file "Share…", and "Copy public link" for every file inside it and its
  subfolders.
- **Folder shares**: share a whole folder as one link. At creation hanami
  snapshots the folder's subtree (every public and private file under it,
  capturing private decryption keys while you're signed in) under one
  expiry/revoke/npub policy. The link is a read-only browsable page; each file is
  served at `/s/<id>/f/<sha>` (public proxied, private decrypted on the way out).
  Snapshot, not live: files added later need a re-share. "Share…" is on the
  folder menu.
- **Sharing settings**: a new Settings → Sharing pane. Owner controls (live +
  persisted in `instance.json`): whether public files are fetchable by hash
  without signing in (`allow_public_reads`, now a runtime toggle on the
  `GET /<sha>` gate), and a master switch for share links (off hides every
  "Share…" action and makes existing `/s/` links stop resolving). Per-user Share
  dialog defaults (recipient mode + expiry). Public files gain a **Copy public
  link** action.
- **Share links (private files)**: mint a link that lets someone view one of your
  private files, until it expires or you revoke it. Server-mediated by design, a
  link that carried the key could never expire, so hanami records the file's
  decryption key at creation and the public `/s/<id>` endpoint checks the policy
  and decrypts-and-serves. Two modes: **anyone with the link** (a bearer link,
  the recipient needs only a browser) or **restricted to a specific npub** (the
  recipient signs in with that Nostr key, the same NIP-98 dance as member sign-in
  but issuing only a share grant, never a member session). The link works while
  your instance is online at a public URL. "Share…" on a private file's menu
  picks the recipient + expiry; a full-width "Shared links" page (in the account
  menu) lists every link as a table, file, audience, expiry, and age, and revokes
  any of them. Restricted links name the recipient by their kind:0 profile (name
  + avatar, resolved via their own NIP-65 relays, no hardcoded indexer) instead of
  a raw npub, with a per-file-type glyph on each row.

### Fixed
- **Folder share honored per-folder policy inheritance in one direction only**
  (found in review). Sharing a parent folder bundled files (and captured
  decryption keys) from a descendant subfolder marked "don't allow sharing," and a
  subfolder of a blocked folder still offered "Share…". Both the folder-share
  gates and the bundle capture now use the ancestor-aware inheritance check, so a
  blocked folder truly blocks its whole subtree.
- **Toggling the sharing master switch could freeze `allow_public_reads`** into a
  sticky override in `instance.json`, silently shadowing a later `config.toml`
  edit. The public-read value is now persisted only once it's been explicitly
  changed in the UI.
- The share npub-challenge/verify endpoints now also honor the sharing master
  switch (defense-in-depth; the data paths already did).
- **Dead bootstrap relays could stall sign-in and remote `/list`** (found in
  production). The NIP-65 discovery bootstrap set dropped `relay.nostr.band`
  (offline) and swapped `relay.damus.io` (returning 503s) for `relay.primal.net`,
  leaving `relay.primal.net`, `purplepag.es`, and `nos.lol`. A relay outage had
  been surfacing as slow loads, remote media servers showing 0 files, and bunker
  sign-in hanging.
- **A single stalled NIP-65 relay could freeze every render for minutes**: the
  dashboard "loading forever," the settings page taking 15+ minutes (found in
  production, diagnosed via a goroutine dump). go-nostr's pool query waits for all
  relay subscriptions and does not honor context cancellation for a relay that is
  connected but silent, so no request timeout could bound it. View hydration is now
  **stale-while-revalidate**: a render serves the last-good view instantly and
  refreshes it in the background (single-flight per session), so a stalled relay
  churns harmlessly out of band instead of blocking the request. `FetchFileEvents`
  also gained the read timeout its sibling fetches already had.
- **The instance's own server showed up twice in the sidebar**: once as "This
  server" (online) and again as its `service_url` from your kind:10063 list, grayed
  out "offline" because a `/list` request to itself carries no auth. Its own URL is
  now folded into "This server," which also removes a redundant `/list` request to
  our own endpoint and a double-counted location in the durability counts.
- Vendored an updated `hext.js` that honors the `H-Redirect` / `H-Location` /
  `H-Refresh` navigation headers on the sign-in continuation.
- **"Copy public link" now includes the file extension** (`/<sha256>.png`).
  Nostr clients decide whether to inline-render a URL by its extension, not its
  `Content-Type`, so a bare-hash link showed as a plain link instead of the image.
  The extension is derived from the file's name or MIME type; Blossom ignores it
  for lookup (BUD-01), so the blob served is unchanged.

### Performance
- Share-policy lookups on the library render are now O(1) via a per-render folder
  path-index instead of rescanning the folder list per file/folder (matters at
  large folder counts), and the whole-library "Kinds" tally is memoized on the
  view cache instead of recomputed on every render.

## [0.2.0] - 2026-07-15

### Added
- **Folder rename and download-as-zip**: rename a folder as a real path-rename
  (re-addresses the folder and its whole subtree so path and label stay in sync),
  and download a folder's public files as one proxied, content-addressed archive.
- **Video thumbnails**: grid posters for videos, captured client-side (the browser
  already decodes the video, so no ffmpeg/CGo and the pure-Go static binary
  stays), then cached locally like an image thumbnail and never uploaded to a
  Blossom server. Public posters are shared by hash; private videos are captured
  from the decrypt-served stream and cached per-owner, served only back to that
  member. A play badge marks video posters, and pdf/doc/archive tiles get a
  cleaner page-style placeholder.
- **Guarded inbound `PUT /mirror`** (BUD-04): hanami's own handler, replacing
  khatru's (whose mirror fetches the client URL unguarded and gates membership
  only afterward, a pre-gate SSRF). It verifies the auth event, gates to a member
  first, then fetches through the SSRF-guarded, size-bounded client, verifies the
  bytes against a committed hash, and stores under the member's quota.
- **Live-adjustable background scrub**: the owner can change the durability scrub
  interval, or turn it off, in Settings > Storage without a restart
  (`scrub_interval_min` now only seeds the default). Plus a warm-on-view scrub
  that fires the first time you open your library each session, so counts are
  HEAD-accurate within seconds of a boot or restart instead of waiting for the
  periodic tick.
- **Durability read/upload interop**: reads retry once with a BUD-11 token if a
  server gates them (401/403), and uploads skip a BUD-06 `HEAD /upload` pre-check
  rejection (413/415) rather than waste the transfer.
- **About row** (Settings > Advanced): the running version, build revision (when
  the binary carries a VCS stamp), and this session's signing mode.

### Changed
- Dark-mode readability + folder/file tiles: brighter muted tone so counts,
  sidebar icons, labels, and the footer read clearly on the dark ground; a new
  filled folder icon (soft macOS-style silhouette that fills the tile) and a
  larger paper-style file placeholder, both drawn from the warm panel palette so
  they sit in the same ink wash as the sidebar in either theme.

## [0.1.0] - 2026-07-14

### Added
- **Multi-member support**: multiple whitelisted npubs can sign in, each with an
  isolated space (own files, lists, settings; identical uploads are not deduped
  across members). Owner admin section to add/remove members, set per-member
  storage quotas, and remove with keep-or-purge of their files. Isolation is
  real: refcounted deletion so removing a shared blob never affects another
  member's copy, per-member enumeration, and `/list` scoped to the caller.
- **Upload concurrency cap** (`max_concurrent_uploads`, default 8): bounds
  simultaneous in-flight blob ingestions so peak memory stays roughly
  `max_concurrent_uploads * max_blob_size` instead of unbounded.
- **Built-in Blossom server** (`khatru/blossom`) over a content-addressed
  filesystem byte store with a SQLite ownership index (pure-Go
  `modernc.org/sqlite`, so the single static binary is preserved; listing and
  per-member usage are indexed queries that scale to many thousands of blobs),
  gated to a trusted npub allowlist, BUD-01/02 (get / upload / list / delete)
  with BUD-11 (kind:24242) auth. Inbound `/mirror` shipped disabled, pending a
  safe implementation (khatru's fetches the client URL pre-gate).
- **Keyless sign-in**: NIP-07 browser extension (Alby, nos2x, …) with full
  parity to a NIP-46 bunker; the daemon never holds your key. Any whitelisted
  member can sign in; `owner_npub` is the admin.
- **Cross-server library**: your blobs across every server in your kind:10063
  list, deduped by hash, each showing where it lives, corrected with
  HEAD-verified placement.
- **Folders** (NIP-51 `bloom-folder:` lists): create, move (re-addresses the whole
  subtree via NIP-09), and delete (recursive, NIP-09), with drill-down navigation
  and folder-tree pickers, a single-file/batch move picker and a move-folder
  destination picker, with member counts and an inline "New folder".
- **Private files**: encrypted on your device before upload (the server only
  ever stores ciphertext); passphrase- or NIP-44-unlock, decrypt-and-serve with
  Range support for media seeking, healing across servers by hash.
- **File metadata twins**: kind:30064 (private, encrypted) and kind:30065
  (public, plaintext) addressable events carrying NIP-94 vocabulary; rename any
  file (foldered or loose) as a metadata edit, never a re-upload.
- **Bulk actions**: multi-select with batch delete, copy-to-servers, move, and
  zip download, all zero-JS (helm `h-include`).
- **Durability**: a configurable redundancy target backed by a HEAD-verified
  placement overlay treated as the source of truth (BUD-12 marks `/list` optional
  and servers under-report it), kept fresh by a background scrub that runs by
  default (`scrub_interval_min`, negative to disable). Seal-line status is a
  colour dot + "x of y synced · verified <ago>"; "All Files" counts the whole
  library and scopes down per folder/server/kind; sidebar and server-view counts
  reflect what a server actually holds; and a check-&-repair panel tops up
  under-replicated files.
- **Set as wallpaper**: use any image as the desktop backdrop behind the floating
  window (per-browser preference; served downscaled and metadata-stripped through
  the proxy, so the browser never hits a remote host).
- **Server display names**: name your Blossom servers (NIP-78 kind:30078,
  plaintext tags) so the sidebar and every server picker show "Primal" / "My NAS"
  instead of bare hostnames; the names follow your npub, empty reverts to the
  hostname.
- **Inline preview**: images (proxied, resized thumbnails), and text / Markdown
  / code rendered with an owned CommonMark-subset renderer (no goldmark
  dependency); private text preview decrypts on demand.
- **Context-aware empty states** with an ensō brush mark and the right call to
  action per view (first-run, folder, private, kind, server, search).
- **Public-deployment hardening**: CSRF (same-origin), anti-DNS-rebinding host
  allowlist, strict CSP (no inline script), SSRF dial-time IP guard (with
  `restrict_servers_to_public` to also reject member server URLs pointing at
  loopback/LAN/CGNAT), content re-hashing on remote fetch, path-traversal and
  decode-bomb guards, cookie sessions, and `trusted_proxies` / `allowed_hosts`
  config. See [deploy/PUBLIC-DEPLOYMENT.md](deploy/PUBLIC-DEPLOYMENT.md).
- Docker image and `docker compose` setup; example Caddyfile and systemd unit.

### Changed
- Sumi-e visual identity throughout: parchment/ink ground, a single cinnabar
  seal, serif + mono, light/dark theme-aware.
- Accent restraint: the cinnabar seal is a soft wash on selections and primary
  buttons (selected sidebar item, active view/segment toggles, Upload,
  check-&-repair, settings actions) rather than a solid fill, so it reads as one
  calm accent instead of competing blocks; semantic reds (danger actions,
  critical/missing durability, the private-file lock) stay saturated because they
  signal risk.
- Every action self-refreshes the grid and the sidebar/seal-line counts in place
  (out-of-band swaps), no full-page reloads.
- Kinds count globally across all folders and servers, not just the current view.
- Durability status is now a single colour dot (green synced / amber below target
  / red single-copy) plus "x of y synced · verified <ago>", replacing the meter
  bar and the abstract "% protected"; the seal line and the panel read the same
  overlay-corrected, view-scoped number.
- `/list` is paginated with the BUD-12 cursor as a best-effort accelerator (a
  server that caps a page, e.g. nostr.build at 100, is fully enumerated); the
  authoritative blob set is still your own nostr events + HEAD verification.
- Sidebar folders share one folder icon (the cosmetic public/private lock was
  dropped: a folder is a public list either way, so the glyph implied a privacy
  it doesn't have; real privacy is per-file).
- Local blob reads (`/blob`, `/download`) stream off disk with Range instead of
  buffering the whole file; remote heal-fetches are bounded by the ingest limiter.
- File cards: unnamed files show a muted monospace hash id (not a title), and
  the copy count is a compact colour-coded indicator (health by colour).
- Sign-in shows a live connecting state for both the bunker handshake and NIP-07
  signing.
- File-kind classification falls back to the filename extension when a blob's
  MIME is missing or the generic `application/octet-stream`, so a hash-named
  image or video is never miscategorised as "Other".

### Fixed
- Files no longer classify as "Other" (losing their thumbnail and in-app
  preview) after a durability check & repair. A repair could store a local copy
  without a content-type; the type is now sniffed from the bytes on repair,
  carried from kind:30065 metadata, and never downgraded to empty. A one-time
  startup backfill heals blobs stored before the fix.
- Move-to-folder no longer redirects to a bare partial fragment; a moved file no
  longer appears in both its folder and the root list.
- Sign-in server/relay discovery no longer stalls or comes back empty when one
  declared relay is unreachable: it uses first-to-answer (`QuerySingle`) again
  rather than waiting for every relay, so a dead relay can't starve the lookup.
- Durability counts no longer snap back to the misleading `/list` estimate a few
  minutes after a check: HEAD-verified placement is trusted for hours and
  re-verified by the background scrub, and the panel/sidebar read the overlay
  instead of raw `/list`.
- The seal line's file count is the built-in store's holdings ("N files · <size>
  on this server"), a stable this-server status, rather than the current view's
  item count, which read a contradictory "0 files" at "All Files" (where every
  file is filed into a folder) next to the whole-store size.

### Security
- Private uploads keep `application/octet-stream` on the wire so the server
  learns nothing about the plaintext type.
- Argon2id-hardened passphrase envelopes; NIP-44 v2 verified against the
  official reference vectors, and private-blob / envelope decryption verified
  against WebCrypto golden vectors, so on-wire formats stay byte-compatible.

[Unreleased]: https://github.com/Letdown2491/hanami/compare/v0.13.1...HEAD
[0.13.1]: https://github.com/Letdown2491/hanami/releases/tag/v0.13.1
[0.13.0]: https://github.com/Letdown2491/hanami/releases/tag/v0.13.0
[0.12.4]: https://github.com/Letdown2491/hanami/releases/tag/v0.12.4
[0.12.3]: https://github.com/Letdown2491/hanami/releases/tag/v0.12.3
[0.12.2]: https://github.com/Letdown2491/hanami/releases/tag/v0.12.2
[0.12.1]: https://github.com/Letdown2491/hanami/releases/tag/v0.12.1
[0.12.0]: https://github.com/Letdown2491/hanami/releases/tag/v0.12.0
[0.11.0]: https://github.com/Letdown2491/hanami/releases/tag/v0.11.0
[0.10.0]: https://github.com/Letdown2491/hanami/releases/tag/v0.10.0
[0.9.7]: https://github.com/Letdown2491/hanami/releases/tag/v0.9.7
[0.9.6]: https://github.com/Letdown2491/hanami/releases/tag/v0.9.6
[0.9.5]: https://github.com/Letdown2491/hanami/releases/tag/v0.9.5
[0.9.0]: https://github.com/Letdown2491/hanami/releases/tag/v0.9.0
[0.8.0]: https://github.com/Letdown2491/hanami/releases/tag/v0.8.0
[0.7.0]: https://github.com/Letdown2491/hanami/releases/tag/v0.7.0
[0.6.0]: https://github.com/Letdown2491/hanami/releases/tag/v0.6.0
[0.5.0]: https://github.com/Letdown2491/hanami/releases/tag/v0.5.0
[0.4.0]: https://github.com/Letdown2491/hanami/releases/tag/v0.4.0
[0.3.0]: https://github.com/Letdown2491/hanami/releases/tag/v0.3.0
[0.2.0]: https://github.com/Letdown2491/hanami/releases/tag/v0.2.0
[0.1.0]: https://github.com/Letdown2491/hanami/releases/tag/v0.1.0

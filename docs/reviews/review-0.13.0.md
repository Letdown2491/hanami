# Multi-lens review that gated 0.13.0

Point-in-time record of the reviews that gated the 0.13.0 Blossom-compliance release.
Historical: it reflects the code as it was at that release. For the current security model
see [threat-model.md](../threat-model.md); for what shipped see
[CHANGELOG.md](../../CHANGELOG.md).

## Method

Four lenses (performance, security, DRY, philosophy), each an independent pass over the
whole diff, run in parallel, findings verified before any fix. 0.13.0 was reviewed in four
rounds because it grew in three steps, and each round reviewed the diff that step
introduced.

The compliance suite (hzrd149/blossom-compliance) was re-run after every round. **It passed
at every point, including the points where a round then found a real defect.** That is the
headline lesson of this release: the suite proves the protocol shape, not the behavior.

## Coverage

| Round | Diff reviewed | Perf | Security | DRY | Philosophy |
| --- | --- | --- | --- | --- | --- |
| 1 | `fb88758` compliance overhaul | yes | yes | yes | yes |
| 2 | `8a0ee06` token audience, header cap | yes | yes | yes | yes |
| 3 | `4f4534c` `/upload` takeover, BUD-08 | **skipped** | yes | merged | merged |
| 4 | `1a7d33b` follow-up | yes (late) | n/a | n/a | n/a |

Round 3 substituted a correctness/behavior-parity lens for the performance lens and merged
DRY with philosophy into one pass. The parity lens earned its place (it found the
content-type regression below), but swapping it in rather than adding it left `4f4534c` to
ship without a performance review; round 4 ran that lens afterwards and fixed what it
found. **Add lenses, do not swap them.**

## Findings by round

### Round 1, the compliance overhaul

- **Cross-server token replay** (security, medium). Nothing inbound checked that a BUD-11
  token's `server` tag named this instance, so a hostile server in a member's own server
  list could replay their signed list/upload/delete tokens. Fixed.
- **khatru's delete handler nil-dereferences** on a missing token for any 65-char path;
  the guard's 401 pre-check used a stricter hex predicate and missed it. Fixed by matching
  khatru's own route shape.
- **Ingest slot and memory taken before the member gate**: a stranger's self-signed token
  could hold upload slots while trickling a body. Fixed.
- **`GET /list` had no page cap**; a large library serialized unbounded. Capped.
- DRY/philosophy: invalid tokens returned 401 on some endpoints and 403 on others; error
  bodies used two formats; the "is this a member or peer" predicate was written three
  times. Unified. The guard was extracted from a 3000-line file into `blossomguard.go`
  with its own-vs-pre-check rule stated.

### Round 2, the token audience

- **The audience fix from round 1 opened a bypass** (security, high, proof-of-concept
  verified). It accepted the request's `Host` as proof of identity, but `hostGuard`
  admits any IP literal and any `.fips` name (neither is a DNS-rebinding vector), so an
  attacker advertising a Blossom server by IP or `.fips` name could replay a member's
  token behind a matching `Host`. Fixed by computing the audience from the instance's own
  identity (`config.IsOwnName` plus the machine's bound addresses), never from the
  request.
- **Blob `GET` and `HEAD /upload` lost their audience check** when it moved out of the
  khatru hook. Fixed.
- **A latent cache collision**: the `/list` token cache keyed on a hostname derived with a
  bare `url.Parse`, which is empty for a scheme-less URL, so every such server shared one
  entry and could be handed a token signed for a different one. Fixed.
- **Pre-existing, fixed here**: no `MaxHeaderBytes`, so an unauthenticated 1 MB
  `Authorization` header cost ~19 ms of CPU before any membership check. Capped at 32 KB.
- Documentation fact-check found four false claims (a wrong failure count, a patch snippet
  missing a load-bearing guard, a threat-model line describing the audience as a single
  hostname, an EXIF claim that read as global). All corrected.

### Round 3, the `/upload` takeover

- **Stored content types were silently changed** (parity, the most consequential finding
  of the release). `http.DetectContentType` answers `text/plain` for any printable bytes
  and `application/zip` for an APK, so JSON and CSV uploads lost their real type and
  landed with an `.asc` extension, and Android packages were recorded as plain zips. Fixed
  by deferring to the client's declared type exactly where sniffing is structurally blind,
  while still refusing to let binary be relabelled as text or the reverse.
- **Extensions were host-dependent**: the stdlib MIME table merges `/etc/mime.types`, so
  `text/plain` resolved to `.asc` on a developer desktop and `.text` in the slim container
  the Dockerfile uses, making a blob's URL depend on which machine stored it. Common types
  are now pinned.
- **Quota decided after the body was buffered**, where khatru's hook decided before, so an
  over-quota member could hold ingest slots indefinitely. Fixed.
- **The BUD-06 pre-flight disagreed with the enforcer**: it granted no dedup credit, so a
  member at quota re-uploading a blob they already own got a 413, which hanami's own
  client treats as final and never retries. Both now ask one shared question.
- A truncated or aborted upload returned a misleading 413 rather than 400. Fixed.
- Test gaps closed: a content-sniffing table over ten input classes, `HEAD /upload`'s
  BUD-06 codes and quota parity, `/upload` added to the audience-through-the-stack matrix,
  `nip94` on the mirror paths, and an end-to-end test driving hanami's own client against
  its own wire surface (every other client/server test mounts the bare relay and therefore
  exercised handlers production no longer reaches).

### Round 4, the performance lens run late

- **Quota checks are O(blobs owned)** and the index runs on a single SQLite connection, so
  a long scan also queues blob reads: measured 18 microseconds to 183 ms average for blob
  metadata under two concurrent scans on a 50k-blob store. Owning `/upload` had raised the
  checks per upload from 2 to 3, and per `/media` upload from 1 to 3. Mitigated by only
  asking before buffering for bodies over 4 MB; the O(1) fix is deferred (see residuals).
- Chunked uploads, newly reachable because khatru rejected them, skipped the buffer
  pre-size and grew by doubling. Given a floor.
- A comment claimed protection against a spoofed `Content-Length` that the code does not
  provide. Corrected, and the residual documented rather than asserted away.

## Accepted residuals

Each was found, judged, and left in place deliberately.

- **`Access-Control-Allow-Origin: *` is global.** No leak today (session and share cookies
  are `SameSite=Lax` and `HttpOnly`, and a wildcard cannot expose a credentialed
  response), but any future route authorized by something other than a cookie inherits
  cross-origin readability. Scoping it was offered and declined for 0.13.0.
- **The aggregate `peer_backup_total` ceiling is a non-atomic committed-only read**, so
  concurrent peer backups can overshoot it by roughly the concurrent-upload limit times
  the max blob size. Per-member quotas are reserved atomically; this one is not.
- **An upload's buffer is sized from the declared `Content-Length`** before the bytes
  arrive, so a member can hold that memory by sending one byte. Bounded by the size cap,
  the ingest semaphore, and `request_timeout_sec`, and it requires a whitelisted key.
- **Quota checks remain O(blobs owned).** The O(1) fix (cache used-bytes per pubkey behind
  a blobstore generation counter) is deferred to a later release with its own review.
- **The descriptor URL carries a file extension while the indexed URL is a bare hash.**
  Both resolve and no internal consumer reads the stored URL; making them agree means
  threading `ext` through `keepLocal`, whose callers pass it by inconsistent conventions.

## What the reviews did not cover

The dashboard was verified by hand in a browser rather than by these passes: the CSRF
middleware and the upload path that every dashboard file upload runs through are only
exercised end to end by a human session.

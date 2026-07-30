# Running the Blossom compliance suite

[hzrd149/blossom-compliance](https://github.com/hzrd149/blossom-compliance) checks a
Blossom server against the BUD specs and writes an HTML + JSON report. hanami passes it
clean as of 0.13.0. Re-run it before shipping any release that touches the wire surface
(`internal/dashboard/blossomguard.go`, `media.go`, `wirelist.go`, `mirror.go`,
`csrf.go`, or `internal/server/server.go`).

## The catch: the suite signs with a throwaway key

The suite generates a **random keypair per test** and has no flag or env var to pin it.
That is fine for a public server, but hanami is members-only: every upload, delete, and
list from an unknown npub is rejected 403, so most of the suite never gets far enough to
test the behavior it is actually checking, and the report fills with cascaded failures
that say nothing about compliance.

So a run needs two things: a pinned signing key, and an instance that whitelists it.

### 1. Patch the suite to accept a fixed key

Two lines in `helpers/nostr.ts` of a clone of the suite:

```ts
import { bytesToHex, hexToBytes } from "nostr-tools/utils";   // add hexToBytes

export function generateKeyPair(): KeyPair {
  // BLOSSOM_TEST_SK (hex): pin the signing key so members-only servers can
  // whitelist the test identity in advance. Falls back to a random key.
  const pinnedSk = typeof process !== "undefined" ? process.env.BLOSSOM_TEST_SK : undefined;
  const sk = pinnedSk ? hexToBytes(pinnedSk) : generateSecretKey();
  // …unchanged below
```

The `typeof process` guard is load-bearing: this file is also bundled into the suite's
browser build, where a bare `process.env` throws `ReferenceError`.

No test needs two distinct identities, so one pinned key is safe throughout. This patch is
generically useful for any whitelist-gated Blossom server, so it is worth carrying
upstream rather than keeping local.

### 2. Generate a test identity

```sh
bun -e 'import {generateSecretKey,getPublicKey,nip19} from "nostr-tools";
import {bytesToHex} from "nostr-tools/utils";
const sk=generateSecretKey();
console.log(JSON.stringify({skHex:bytesToHex(sk),npub:nip19.npubEncode(getPublicKey(sk))}))'
```

### 3. Boot a scratch instance that trusts it

Use a throwaway config and data dir, never your real one: the suite uploads real blobs
(it cleans up after itself, but a failed run can leave some behind). Making the test npub
the **owner** is the shortest path, since the owner is always a member.

```toml
# /tmp/compliance-config.toml
listen_addr = "127.0.0.1:8799"
data_dir    = "/tmp/compliance-data"
service_url = "http://127.0.0.1:8799"
owner_npub  = "npub1…"        # the npub printed above
members     = []
allow_public_reads = true
redundancy_target  = 1        # no outbound replication from a scratch instance
```

```sh
go build -o /tmp/hanami-compliance ./cmd/hanami
/tmp/hanami-compliance -config /tmp/compliance-config.toml
```

### 4. Run the suite

```sh
cd /path/to/blossom-compliance
BLOSSOM_TEST_SK=<skHex from step 2> bun run cli.ts http://127.0.0.1:8799
```

The report lands in `report/index.html` and `report/results.json`.

## Expected result

**0 warn, 0 fail, 10 skips, and 179-180 passes**, recorded 2026-07-29 against the 0.13.0
wire surface. Quote the date and the commit alongside any future number, since the report
itself is not committed and the suite is a moving target.

The pass total genuinely moves by a case or two between runs of the *same* build (179 and
180 both observed): a few BUD-12 pagination assertions only fire when enough blobs happen
to exist at that point in the run. **The zeroes and the skip count are the stable
signal**, so treat those as the contract and don't chase a one-case difference in passes.
Every skip is an optional feature reported honestly rather than faked:

| Skips | Why |
| --- | --- |
| BUD-01 `Sunset` header (1) | hanami never expires blobs, so it has no sunset time to advertise. It *parses* the header as a client, and the scrub flags remote blobs expiring soon. |
| BUD-02 `magnet` / `infohash` / `ipfs` descriptor fields (3) | Optional cross-protocol hints; hanami stores blobs itself and has no torrent or IPFS mirror to point at. |
| BUD-08 `nip94` field (2) | Not implemented. The blob descriptor for `PUT /upload` is written by khatru, so adding the field means owning that endpoint first. Planned. |
| BUD-09 `PUT /report` (4) | Not implemented; hanami answers 501. khatru's handler reads zero body bytes and 400s every report, which looks like support and isn't, so hanami replaces it with an honest refusal. |

A `warn` or `fail` means a real regression. Read the JSON rather than the summary line,
since one broken behavior cascades: a failed upload fails every later assertion that
needed the blob.

## Reading a run against a public deployment

Running the **unpatched** suite against a live members-only instance scores around 33%,
and that is correct behavior, not a regression. Everything that needs to write gets 403
"not a member or authorized peer of this hanami instance" because the suite's random key
isn't whitelisted. Note the pass/fail counts barely move between a compliant and a
non-compliant build, because either way the write path stops at a 403; what changes is
*which* 403. So what to check in that report is narrower:

- CORS headers and `GET`/`HEAD` of a blob work (those need no auth).
- The 403s carry a truthful `X-Reason`. If you instead see `cross-origin request blocked`,
  the CSRF guard is intercepting the wire surface, which is the bug 0.13.0 fixed: clients
  probe unauthenticated first and need the protocol's 401 to know to attach auth. See
  `isBlossomWireRequest` in `internal/dashboard/csrf.go`.
- Anything reachable without auth returning 5xx.

For a full-score run against a real deployment, whitelist the test npub temporarily, run
the patched suite, then remove it again.

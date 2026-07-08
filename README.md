# bloom-daemon (pilot)

The first vertical slice of Bloom re-imagined as a self-hosted, server-rendered
hypermedia daemon — see [`../bloom/MIGRATION.md`](../bloom/MIGRATION.md).

**What this pilot proves:** the three riskiest seams of the whole migration, end to
end — the NIP-46 signer, a ported protocol client, and the render/route skeleton.

**The flow:** sign in (bunker or npub) → discover your **NIP-65** relays → fetch your
**kind-10063** Blossom server list → list blobs on each server (**BUD-12**) → render one
server-side page. No React, no client state, ~zero JS shipped.

## Run

Requires Node ≥ 22.6 (tested on 26). No build step — Node runs the TypeScript directly.

```bash
pnpm install
pnpm start          # → http://127.0.0.1:8788
pnpm typecheck      # tsc --noEmit
```

Then open <http://127.0.0.1:8788> and sign in:

- **`npub1…`** — read-only; proves relay discovery + server list + blob listing + render.
- **`bunker://…`** — also exercises the server-side NIP-46 signer seam. Your nsec never
  reaches the daemon; it holds only an ephemeral client key and relays sign requests to
  your bunker.

## Layout (seeds the target architecture)

```
src/
  server.ts        # node:http routing
  html.ts          # escaping tagged-template (render substrate)
  render/page.ts   # server-rendered pages
  nostr/
    pool.ts        # relay pool (nostr-tools SimplePool)
    signer.ts      # NIP-46 bunker signer (server-side)
    kinds.ts       # event-kind constants
  blossom/
    list.ts        # BUD-12 blob enumeration (ported storage-layer seed)
```

## Deliberately deferred

- **NIP-46 signer:** uses nostr-tools' `BunkerSigner` to prove the seam with least code;
  the plan swaps in Satori's hardened signer (reconnect/queue) later.
- **BUD-12 `/list`** is used as the read path even though the spec marks it unrecommended;
  the migration replaces it with a client-side manifest (MIGRATION.md §9).
- **helm.js / hext.js**, upload, encryption, folders — Phase 2+.

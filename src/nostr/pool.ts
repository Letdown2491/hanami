// The relay pool — Bloom's window onto Nostr. nostr-tools' SimplePool uses the
// global WebSocket, which Node ≥22 provides, so no ws shim is needed here.
import { SimplePool } from "nostr-tools/pool";
import type { Event } from "nostr-tools";

export const pool = new SimplePool();

// Bootstrap relays used only to discover the user's own NIP-65 relay list; once
// we have that, all further reads go to the user's chosen relays.
export const BOOTSTRAP_RELAYS = [
  "wss://relay.damus.io",
  "wss://relay.nostr.band",
  "wss://purplepag.es",
  "wss://nos.lol",
];

export function withTimeout<T>(promise: Promise<T>, ms: number, label: string): Promise<T> {
  return Promise.race([
    promise,
    new Promise<T>((_, reject) =>
      setTimeout(() => reject(new Error(`${label} timed out after ${ms}ms`)), ms),
    ),
  ]);
}

/** Fetch a single replaceable event (e.g. kind 10002, 10063) for a pubkey. */
export async function getReplaceable(
  relays: string[],
  kind: number,
  pubkey: string,
): Promise<Event | null> {
  return withTimeout(pool.get(relays, { kinds: [kind], authors: [pubkey] }), 6000, `kind ${kind}`);
}

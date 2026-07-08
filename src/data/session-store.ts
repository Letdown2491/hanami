// Persists the current session so a refresh or restart doesn't force re-entering
// the bunker URI. Single-user daemon → a single session file.
//
// COMPLIANCE / SECURITY (MIGRATION.md §9, priority gap #3): the bunker client
// secret is stored here in CLEARTEXT. Acceptable for a localhost pilot; the
// production daemon MUST encrypt this at rest. `.data/` is gitignored.
import { readFile, writeFile, rm, mkdir } from "node:fs/promises";
import type { PersistedBunker } from "../nostr/signer.ts";

// Override with BLOOM_DATA_DIR so tests/dev don't clobber a real session.
const DIR = process.env.BLOOM_DATA_DIR ?? ".data";
const FILE = `${DIR}/session.json`;

export type PersistedSession = { kind: "npub"; pubkey: string } | PersistedBunker;

export async function saveSession(data: PersistedSession): Promise<void> {
  await mkdir(DIR, { recursive: true });
  await writeFile(FILE, JSON.stringify(data), "utf8");
}

export async function loadSession(): Promise<PersistedSession | null> {
  try {
    return JSON.parse(await readFile(FILE, "utf8")) as PersistedSession;
  } catch {
    return null;
  }
}

export async function clearSession(): Promise<void> {
  await rm(FILE, { force: true });
}

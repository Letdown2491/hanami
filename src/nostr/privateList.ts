// The encrypted private library: a kind-30000 list with d="private" whose content
// is NIP-44 self-encrypted (or passphrase-locked, v:2 PBKDF2). Ported from Bloom's
// privateList. We decrypt via the bunker (nip44_decrypt) to see private files —
// their names, sizes, and folderPath — without yet decrypting the blobs themselves.
import { pool, withTimeout } from "./pool.ts";

export const PRIVATE_LIST_KIND = 30000;
const PRIVATE_D = "private";

export type PrivateEntry = {
  sha256: string;
  name?: string;
  type?: string;
  size?: number;
  folderPath?: string;
  encryption?: { algorithm: string; key: string; iv: string };
  servers?: string[];
};

export type PrivateList = { locked: boolean; entries: PrivateEntry[] };

// Decrypting hits the bunker (possibly a per-call approval prompt), so cache the
// result briefly — folder browsing triggers many page loads in quick succession.
let cache: { pubkey: string; result: PrivateList; at: number } | null = null;
const CACHE_MS = 60_000;

export function clearPrivateCache(): void {
  cache = null;
}

/** A passphrase-locked list is a detectable JSON envelope, not NIP-44 ciphertext. */
function isPassphraseEnvelope(content: string): boolean {
  if (!content.trim().startsWith("{")) return false;
  try {
    const p = JSON.parse(content) as { v?: number; kdf?: string; data?: unknown };
    return p.v === 2 && p.kdf === "PBKDF2-SHA256" && typeof p.data === "string";
  } catch {
    return false;
  }
}

function sanitizeEntry(raw: unknown): PrivateEntry | null {
  if (!raw || typeof raw !== "object") return null;
  const source = raw as Record<string, unknown>;
  const sha256 = typeof source.sha256 === "string" ? source.sha256.toLowerCase() : null;
  if (!sha256) return null;
  const enc = source.encryption as Record<string, unknown> | undefined;
  const encryption =
    typeof enc?.algorithm === "string" && typeof enc?.key === "string" && typeof enc?.iv === "string"
      ? { algorithm: enc.algorithm, key: enc.key, iv: enc.iv }
      : undefined;
  const meta = source.metadata as Record<string, unknown> | undefined;
  const folderPath =
    typeof meta?.folderPath === "string" ? meta.folderPath.replace(/^\/+|\/+$/g, "") : undefined;
  const servers = Array.isArray(source.servers)
    ? source.servers.filter((v: unknown): v is string => typeof v === "string" && v.length > 0)
    : undefined;
  return {
    sha256,
    name: typeof meta?.name === "string" ? meta.name : undefined,
    type: typeof meta?.type === "string" ? meta.type : undefined,
    size: typeof meta?.size === "number" ? meta.size : undefined,
    folderPath,
    encryption,
    servers,
  };
}

/** Fetch + decrypt the private list. `locked` = passphrase-protected (can't read). */
export async function fetchPrivateList(
  relays: string[],
  pubkey: string,
  nip44Decrypt: (peer: string, ciphertext: string) => Promise<string>,
): Promise<PrivateList> {
  if (cache && cache.pubkey === pubkey && Date.now() - cache.at < CACHE_MS) {
    return cache.result;
  }
  const result = await decryptPrivateList(relays, pubkey, nip44Decrypt);
  cache = { pubkey, result, at: Date.now() };
  return result;
}

async function decryptPrivateList(
  relays: string[],
  pubkey: string,
  nip44Decrypt: (peer: string, ciphertext: string) => Promise<string>,
): Promise<PrivateList> {
  const event = await withTimeout(
    pool.get(relays, { kinds: [PRIVATE_LIST_KIND], authors: [pubkey], "#d": [PRIVATE_D] }),
    6000,
    "private-list",
  ).catch(() => null);
  if (!event || !event.content) return { locked: false, entries: [] };
  if (isPassphraseEnvelope(event.content)) return { locked: true, entries: [] };
  try {
    // Self-decrypt: the list is NIP-44-encrypted to the user's own pubkey.
    const decrypted = await nip44Decrypt(pubkey, event.content);
    const payload = JSON.parse(decrypted) as { version?: number; entries?: unknown[] };
    if (payload.version !== 1 || !Array.isArray(payload.entries)) return { locked: false, entries: [] };
    const entries: PrivateEntry[] = [];
    for (const item of payload.entries) {
      const entry = sanitizeEntry(item);
      if (entry) entries.push(entry);
    }
    return { locked: false, entries };
  } catch {
    return { locked: false, entries: [] };
  }
}

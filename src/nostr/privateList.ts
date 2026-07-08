// The encrypted private library: a kind-30000 list with d="private" whose content
// is either NIP-44 self-encrypted (decrypt via the bunker) or passphrase-locked
// (v:2 PBKDF2 → AES-GCM; decrypt with the user's passphrase). Ported from Bloom's
// privateList / privateListCrypto. We read the list to see private files — names,
// sizes, folderPath, and the per-file keys — without decrypting the blobs yet.
import { webcrypto } from "node:crypto";
import { pool, withTimeout } from "./pool.ts";
import { publishEvent } from "./publish.ts";
import type { SignEvent } from "./signer.ts";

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

// The runtime CryptoKey type without pulling the whole DOM lib into tsconfig.
type SubtleKey = Awaited<ReturnType<typeof webcrypto.subtle.importKey>>;

// Decrypting hits the bunker or PBKDF2, so cache briefly (folder browsing = many
// loads). The passphrase-derived key is kept in memory only, cleared on logout.
let cache: { pubkey: string; result: PrivateList; at: number } | null = null;
let unlocked: { key: SubtleKey; salt: Uint8Array; iter: number } | null = null;
const CACHE_MS = 60_000;

export function clearPrivateCache(): void {
  cache = null;
  unlocked = null;
}

const fromB64 = (value: string): Uint8Array => new Uint8Array(Buffer.from(value, "base64"));
const toB64 = (bytes: Uint8Array): string => Buffer.from(bytes).toString("base64");
// Copy into a plain ArrayBuffer so WebCrypto BufferSource params type-check.
const asBuffer = (bytes: Uint8Array): ArrayBuffer => {
  const out = new ArrayBuffer(bytes.byteLength);
  new Uint8Array(out).set(bytes);
  return out;
};

function isPassphraseEnvelope(content: string): boolean {
  if (!content.trimStart().startsWith("{")) return false;
  try {
    const p = JSON.parse(content) as { v?: number; kdf?: string; data?: unknown };
    return p.v === 2 && p.kdf === "PBKDF2-SHA256" && typeof p.data === "string";
  } catch {
    return false;
  }
}

async function derivePassphraseKey(
  passphrase: string,
  salt: Uint8Array,
  iterations: number,
): Promise<SubtleKey> {
  const baseKey = await webcrypto.subtle.importKey(
    "raw",
    asBuffer(new TextEncoder().encode(passphrase)),
    "PBKDF2",
    false,
    ["deriveKey"],
  );
  return webcrypto.subtle.deriveKey(
    { name: "PBKDF2", salt: asBuffer(salt), iterations, hash: "SHA-256" },
    baseKey,
    { name: "AES-GCM", length: 256 },
    false,
    ["encrypt", "decrypt"],
  );
}

async function decryptEnvelope(content: string, key: SubtleKey): Promise<string> {
  const env = JSON.parse(content) as { iv: string; data: string };
  const plain = await webcrypto.subtle.decrypt(
    { name: "AES-GCM", iv: asBuffer(fromB64(env.iv)) },
    key,
    asBuffer(fromB64(env.data)),
  );
  return new TextDecoder().decode(plain);
}

async function encryptEnvelope(
  plaintext: string,
  key: SubtleKey,
  salt: Uint8Array,
  iterations: number,
): Promise<string> {
  const iv = webcrypto.getRandomValues(new Uint8Array(12));
  const ciphertext = await webcrypto.subtle.encrypt(
    { name: "AES-GCM", iv: asBuffer(iv) },
    key,
    asBuffer(new TextEncoder().encode(plaintext)),
  );
  return JSON.stringify({
    v: 2,
    kdf: "PBKDF2-SHA256",
    iter: iterations,
    salt: toB64(salt),
    iv: toB64(iv),
    data: toB64(new Uint8Array(ciphertext)),
  });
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

function parsePayload(decrypted: string): PrivateList {
  const payload = JSON.parse(decrypted) as { version?: number; entries?: unknown[] };
  if (payload.version !== 1 || !Array.isArray(payload.entries)) return { locked: false, entries: [] };
  const entries: PrivateEntry[] = [];
  for (const item of payload.entries) {
    const entry = sanitizeEntry(item);
    if (entry) entries.push(entry);
  }
  return { locked: false, entries };
}

async function fetchEvent(relays: string[], pubkey: string) {
  return withTimeout(
    pool.get(relays, { kinds: [PRIVATE_LIST_KIND], authors: [pubkey], "#d": [PRIVATE_D] }),
    6000,
    "private-list",
  ).catch(() => null);
}

/** Try to unlock a passphrase-locked private list; caches the derived key on success. */
export async function unlockPrivateList(
  relays: string[],
  pubkey: string,
  passphrase: string,
): Promise<boolean> {
  const event = await fetchEvent(relays, pubkey);
  if (!event?.content || !isPassphraseEnvelope(event.content)) return false;
  const env = JSON.parse(event.content) as { salt: string; iter: number };
  const salt = fromB64(env.salt);
  const key = await derivePassphraseKey(passphrase, salt, env.iter);
  try {
    await decryptEnvelope(event.content, key); // validates the passphrase
    unlocked = { key, salt, iter: env.iter };
    cache = null;
    return true;
  } catch {
    return false;
  }
}

/** Remove a reference from the private list, re-encrypt, and republish it. */
export async function removePrivateEntry(
  relays: string[],
  pubkey: string,
  sha: string,
  signEvent: SignEvent,
  nip44Decrypt: (peer: string, ciphertext: string) => Promise<string>,
  nip44Encrypt: (peer: string, plaintext: string) => Promise<string>,
): Promise<{ ok: boolean; error?: string }> {
  const event = await fetchEvent(relays, pubkey);
  if (!event?.content) return { ok: false, error: "private list not found" };
  const passphrase = isPassphraseEnvelope(event.content);
  if (passphrase && !unlocked) return { ok: false, error: "unlock the private list first" };

  const decode = (content: string): Promise<string> =>
    passphrase ? decryptEnvelope(content, unlocked!.key) : nip44Decrypt(pubkey, content);
  const encode = (plaintext: string): Promise<string> =>
    passphrase
      ? encryptEnvelope(plaintext, unlocked!.key, unlocked!.salt, unlocked!.iter)
      : nip44Encrypt(pubkey, plaintext);

  let payload: { version?: number; entries?: Array<{ sha256?: string }> };
  try {
    payload = JSON.parse(await decode(event.content));
  } catch {
    return { ok: false, error: "could not decrypt the private list" };
  }
  if (payload.version !== 1 || !Array.isArray(payload.entries)) {
    return { ok: false, error: "unexpected private-list format" };
  }
  const before = payload.entries.length;
  payload.entries = payload.entries.filter(
    entry => (typeof entry?.sha256 === "string" ? entry.sha256.toLowerCase() : "") !== sha,
  );
  if (payload.entries.length === before) return { ok: false, error: "reference not found" };

  const newContent = await encode(JSON.stringify(payload));

  // SAFEGUARD: never publish a payload we can't read back to the expected shape.
  try {
    const check = JSON.parse(await decode(newContent)) as { version?: number; entries?: unknown[] };
    if (
      check.version !== 1 ||
      !Array.isArray(check.entries) ||
      check.entries.length !== payload.entries.length
    ) {
      return { ok: false, error: "safety check failed — not publishing" };
    }
  } catch {
    return { ok: false, error: "safety check failed — not publishing" };
  }

  await publishEvent(relays, signEvent, {
    kind: PRIVATE_LIST_KIND,
    content: newContent,
    created_at: Math.floor(Date.now() / 1000),
    tags: event.tags,
  });
  cache = null;
  return { ok: true };
}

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
  const event = await fetchEvent(relays, pubkey);
  if (!event || !event.content) return { locked: false, entries: [] };
  if (isPassphraseEnvelope(event.content)) {
    if (!unlocked) return { locked: true, entries: [] };
    try {
      return parsePayload(await decryptEnvelope(event.content, unlocked.key));
    } catch {
      return { locked: true, entries: [] };
    }
  }
  try {
    // Self-decrypt: NIP-44-encrypted to the user's own pubkey.
    return parsePayload(await nip44Decrypt(pubkey, event.content));
  } catch {
    return { locked: false, entries: [] };
  }
}

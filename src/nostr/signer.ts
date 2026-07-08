// NIP-46 bunker signer, running server-side. The daemon holds only an ephemeral
// *client* key and relays sign requests to the user's bunker — the user's nsec
// never touches this process.
//
// The pilot uses nostr-tools' own BunkerSigner. It now supports the two things we
// want from the current NIP-46 spec: client metadata in the `connect` request
// (4th param) and a real `logout` method. The migration plan still swaps in
// Satori's hardened signer later for reconnect/queue robustness and to request
// permissions up-front (nostr-tools' `connect()` sends metadata but not perms).
import { generateSecretKey } from "nostr-tools/pure";
import {
  BunkerSigner,
  parseBunkerInput,
  type ClientMetadata,
  type BunkerPointer,
} from "nostr-tools/nip46";
import type { EventTemplate, VerifiedEvent } from "nostr-tools";
import { pool } from "./pool.ts";

/** The one signing capability the rest of the daemon depends on. */
export type SignEvent = (template: EventTemplate) => Promise<VerifiedEvent>;

export type ActiveSigner = {
  pubkey: string;
  signEvent: SignEvent;
  nip44Decrypt: (peerPubkey: string, ciphertext: string) => Promise<string>;
  nip44Encrypt: (peerPubkey: string, plaintext: string) => Promise<string>;
  logout: () => Promise<void>;
};

/** What we persist to reconnect a bunker after a refresh or restart. */
export type PersistedBunker = {
  kind: "bunker";
  clientSecretHex: string;
  pointer: BunkerPointer;
  pubkey: string;
};

// Sent in the NIP-46 `connect` request so the bunker shows "bloom-daemon" on the
// approval instead of an anonymous client key. Per NIP-46 this is most useful for
// bunker:// flows, where the signer has no other source for it.
const CLIENT_METADATA: ClientMetadata = {
  name: "bloom-daemon",
  url: "https://github.com/Letdown2491/bloom",
};

const toHex = (bytes: Uint8Array): string => Buffer.from(bytes).toString("hex");
const fromHex = (hex: string): Uint8Array => Uint8Array.from(Buffer.from(hex, "hex"));

function activate(bunker: BunkerSigner, pubkey: string): ActiveSigner {
  return {
    pubkey,
    signEvent: template => bunker.signEvent(template),
    nip44Decrypt: (peerPubkey, ciphertext) => bunker.nip44Decrypt(peerPubkey, ciphertext),
    nip44Encrypt: (peerPubkey, plaintext) => bunker.nip44Encrypt(peerPubkey, plaintext),
    logout: () => bunker.logout(),
  };
}

export async function connectBunker(
  input: string,
): Promise<{ signer: ActiveSigner; persisted: PersistedBunker }> {
  const pointer = await parseBunkerInput(input);
  if (!pointer) throw new Error("Not a valid bunker:// URI or NIP-05 address.");
  const clientKey = generateSecretKey();
  const bunker = BunkerSigner.fromBunker(clientKey, pointer, { pool });
  await bunker.connect(CLIENT_METADATA);
  const pubkey = await bunker.getPublicKey();
  return {
    signer: activate(bunker, pubkey),
    persisted: { kind: "bunker", clientSecretHex: toHex(clientKey), pointer, pubkey },
  };
}

/**
 * Rebuild a signer from persisted state on startup — no re-entry, no re-approval.
 * `fromBunker` already opens the relay subscription, and `signEvent` works without
 * a fresh `connect()` because the bunker still recognises our restored client key.
 * So we do NO bunker round-trip here: startup can't hang or bounce us to sign-in.
 */
export function restoreBunker(persisted: PersistedBunker): ActiveSigner {
  if (!persisted.pubkey || !persisted.clientSecretHex || !persisted.pointer?.relays?.length) {
    throw new Error("incomplete persisted session — sign in again");
  }
  const bunker = BunkerSigner.fromBunker(fromHex(persisted.clientSecretHex), persisted.pointer, {
    pool,
  });
  return activate(bunker, persisted.pubkey);
}

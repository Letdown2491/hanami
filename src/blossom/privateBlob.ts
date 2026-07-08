// Decrypt a private blob on demand: fetch the ciphertext from one of the user's
// servers, AES-256-GCM decrypt it with the per-file key from the private list, and
// stream the plaintext. Ports Bloom's decryptPrivateBlob (random per-file AES key;
// the nsec is never involved — the key came from the NIP-44-decrypted list).
import type { ServerResponse } from "node:http";
import { webcrypto } from "node:crypto";

const MAX_BYTES = 200 * 1024 * 1024;
const fromB64 = (value: string): Uint8Array => new Uint8Array(Buffer.from(value, "base64"));

export async function serveDecryptedBlob(
  res: ServerResponse,
  servers: string[],
  sha256: string,
  encryption: { key: string; iv: string },
  type: string,
): Promise<void> {
  // Blossom is content-addressed: GET /<sha256> returns the (encrypted) bytes.
  let ciphertext: ArrayBuffer | null = null;
  for (const server of servers) {
    const base = server.replace(/\/+$/, "");
    try {
      const upstream = await fetch(`${base}/${sha256}`, { signal: AbortSignal.timeout(20_000) });
      if (!upstream.ok) continue;
      if (Number(upstream.headers.get("content-length") ?? 0) > MAX_BYTES) break;
      ciphertext = await upstream.arrayBuffer();
      break;
    } catch {
      /* try the next server */
    }
  }
  if (!ciphertext) {
    res.writeHead(404, { "content-type": "text/plain" }).end("encrypted blob not found");
    return;
  }
  try {
    const key = await webcrypto.subtle.importKey(
      "raw",
      fromB64(encryption.key),
      { name: "AES-GCM" },
      false,
      ["decrypt"],
    );
    const plain = await webcrypto.subtle.decrypt(
      { name: "AES-GCM", iv: fromB64(encryption.iv) },
      key,
      ciphertext,
    );
    const body = Buffer.from(plain);
    res.writeHead(200, {
      "content-type": type || "application/octet-stream",
      "content-length": String(body.length),
      "cache-control": "private, no-store",
    });
    res.end(body);
  } catch {
    res.writeHead(500, { "content-type": "text/plain" }).end("decryption failed");
  }
}

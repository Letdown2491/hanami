// Decrypt a private blob on demand: fetch the ciphertext from one of the user's
// servers, AES-256-GCM decrypt it with the per-file key from the private list, and
// serve the plaintext (with Range support, so <audio>/<video> can play + seek).
// Ports Bloom's decryptPrivateBlob; the nsec is never involved.
import type { ServerResponse } from "node:http";
import { webcrypto } from "node:crypto";

const MAX_BYTES = 300 * 1024 * 1024;
const fromB64 = (value: string): Uint8Array => new Uint8Array(Buffer.from(value, "base64"));

export async function serveDecryptedBlob(
  res: ServerResponse,
  servers: string[],
  sha256: string,
  encryption: { key: string; iv: string },
  type: string,
  range?: string,
): Promise<void> {
  const tag = `[private-blob ${sha256.slice(0, 8)}]`;
  // Blossom is content-addressed: GET /<sha256> returns the (encrypted) bytes.
  let ciphertext: ArrayBuffer | null = null;
  for (const server of servers) {
    const base = server.replace(/\/+$/, "");
    try {
      const upstream = await fetch(`${base}/${sha256}`, { signal: AbortSignal.timeout(20_000) });
      if (!upstream.ok) {
        console.log(`${tag} ${base} → HTTP ${upstream.status}`);
        continue;
      }
      if (Number(upstream.headers.get("content-length") ?? 0) > MAX_BYTES) break;
      ciphertext = await upstream.arrayBuffer();
      console.log(`${tag} fetched ${ciphertext.byteLength} bytes from ${base}`);
      break;
    } catch (err) {
      console.log(`${tag} ${base} → ${err instanceof Error ? err.message : err}`);
    }
  }
  if (!ciphertext) {
    console.log(`${tag} ciphertext not found on any of ${servers.length} server(s)`);
    res.writeHead(404, { "content-type": "text/plain" }).end("encrypted blob not found");
    return;
  }

  let body: Buffer;
  try {
    const key = await webcrypto.subtle.importKey("raw", fromB64(encryption.key), { name: "AES-GCM" }, false, ["decrypt"]);
    const plain = await webcrypto.subtle.decrypt({ name: "AES-GCM", iv: fromB64(encryption.iv) }, key, ciphertext);
    body = Buffer.from(plain);
    console.log(`${tag} decrypted → ${body.length} bytes (${type})`);
  } catch (err) {
    console.log(`${tag} DECRYPT FAILED: ${err instanceof Error ? err.message : err}`);
    res.writeHead(500, { "content-type": "text/plain" }).end("decryption failed");
    return;
  }

  const contentType = type || "application/octet-stream";
  const match = range ? /bytes=(\d*)-(\d*)/.exec(range) : null;
  if (match) {
    const start = match[1] ? Number(match[1]) : 0;
    const end = match[2] ? Number(match[2]) : body.length - 1;
    if (start >= body.length || start > end) {
      res.writeHead(416, { "content-range": `bytes */${body.length}` }).end();
      return;
    }
    const chunk = body.subarray(start, end + 1);
    res.writeHead(206, {
      "content-type": contentType,
      "content-range": `bytes ${start}-${end}/${body.length}`,
      "content-length": String(chunk.length),
      "accept-ranges": "bytes",
      "cache-control": "private, no-store",
    });
    res.end(chunk);
    return;
  }
  res.writeHead(200, {
    "content-type": contentType,
    "content-length": String(body.length),
    "accept-ranges": "bytes",
    "cache-control": "private, no-store",
  });
  res.end(body);
}

// The AES-256-GCM round-trip the private-blob decrypt relies on: encrypt like
// Bloom (random 32-byte key + 12-byte IV, base64-encoded), decrypt like the daemon.
import test from "node:test";
import assert from "node:assert/strict";
import { webcrypto } from "node:crypto";

const fromB64 = (s: string): Uint8Array => new Uint8Array(Buffer.from(s, "base64"));

test("AES-256-GCM private-blob round-trip (Bloom-compatible)", async () => {
  const key = webcrypto.getRandomValues(new Uint8Array(32));
  const iv = webcrypto.getRandomValues(new Uint8Array(12));
  const plaintext = new TextEncoder().encode("hello, private world — 日本語 🌸");
  const encKey = await webcrypto.subtle.importKey("raw", key, { name: "AES-GCM" }, false, ["encrypt"]);
  const ciphertext = await webcrypto.subtle.encrypt({ name: "AES-GCM", iv }, encKey, plaintext);

  // Decrypt exactly as serveDecryptedBlob does — from base64 key/iv.
  const decKey = await webcrypto.subtle.importKey(
    "raw",
    fromB64(Buffer.from(key).toString("base64")),
    { name: "AES-GCM" },
    false,
    ["decrypt"],
  );
  const decrypted = await webcrypto.subtle.decrypt(
    { name: "AES-GCM", iv: fromB64(Buffer.from(iv).toString("base64")) },
    decKey,
    ciphertext,
  );
  assert.equal(new TextDecoder().decode(decrypted), "hello, private world — 日本語 🌸");
});

test("wrong key is rejected (GCM integrity)", async () => {
  const iv = webcrypto.getRandomValues(new Uint8Array(12));
  const pt = new TextEncoder().encode("secret");
  const encKey = await webcrypto.subtle.importKey(
    "raw",
    webcrypto.getRandomValues(new Uint8Array(32)),
    { name: "AES-GCM" },
    false,
    ["encrypt"],
  );
  const ct = await webcrypto.subtle.encrypt({ name: "AES-GCM", iv }, encKey, pt);
  const wrongKey = await webcrypto.subtle.importKey(
    "raw",
    webcrypto.getRandomValues(new Uint8Array(32)),
    { name: "AES-GCM" },
    false,
    ["decrypt"],
  );
  await assert.rejects(() => webcrypto.subtle.decrypt({ name: "AES-GCM", iv }, wrongKey, ct));
});

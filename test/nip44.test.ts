// NIP-44 v2 conformance — the keystone compliance test (MIGRATION.md §9).
// Runs the OFFICIAL test vectors against the nip44 implementation the daemon
// depends on. NIP-44 underpins the private library, preferences sync, private
// links, the NIP-46 transport, and sealed DMs — one test guards five features.
//
// Vectors: test/fixtures/nip44.vectors.json (paulmillr/nip44 reference set).
import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { getConversationKey, encrypt, decrypt, v2 } from "nostr-tools/nip44";

const fromHex = (hex: string): Uint8Array => Uint8Array.from(Buffer.from(hex, "hex"));
const toHex = (bytes: Uint8Array): string => Buffer.from(bytes).toString("hex");

const vectors = JSON.parse(
  await readFile(new URL("./fixtures/nip44.vectors.json", import.meta.url), "utf8"),
).v2;

test("valid: get_conversation_key derives the expected key", () => {
  for (const v of vectors.valid.get_conversation_key) {
    assert.equal(toHex(getConversationKey(fromHex(v.sec1), v.pub2)), v.conversation_key);
  }
});

test("valid: calc_padded_len matches the padding scheme", () => {
  for (const [len, padded] of vectors.valid.calc_padded_len) {
    assert.equal(v2.utils.calcPaddedLen(len), padded);
  }
});

test("valid: encrypt reproduces the vector payload, decrypt recovers plaintext", () => {
  for (const v of vectors.valid.encrypt_decrypt) {
    const key = fromHex(v.conversation_key);
    assert.equal(encrypt(v.plaintext, key, fromHex(v.nonce)), v.payload, "encrypt must match vector");
    assert.equal(decrypt(v.payload, key), v.plaintext, "decrypt must recover plaintext");
  }
});

test("invalid: malformed ciphertext is rejected (strict on crypto)", () => {
  for (const v of vectors.invalid.decrypt) {
    assert.throws(
      () => decrypt(v.payload, fromHex(v.conversation_key)),
      `should reject: ${v.note}`,
    );
  }
});

test("invalid: bad conversation-key inputs are rejected", () => {
  for (const v of vectors.invalid.get_conversation_key) {
    assert.throws(() => getConversationKey(fromHex(v.sec1), v.pub2), `should reject: ${v.note}`);
  }
});

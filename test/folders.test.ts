// Unit tests for the ported folder parser (kind 30000, d="bloom-folder:*").
import test from "node:test";
import assert from "node:assert/strict";
import type { Event } from "nostr-tools";
import { parseFolder } from "../src/nostr/folders.ts";

const ev = (tags: string[][], content = ""): Event =>
  ({
    kind: 30000,
    tags,
    content,
    created_at: 0,
    pubkey: "0".repeat(64),
    id: "0".repeat(64),
    sig: "0".repeat(128),
  }) as Event;

test("parses path, name, shas (lowercased), and visibility", () => {
  const f = parseFolder(
    ev([
      ["d", "bloom-folder:photos%2Fvacation"],
      ["name", "Vacation"],
      ["x", "AABB"],
      ["x", "ccdd"],
      ["bloom", "visibility", "public"],
    ]),
  );
  assert.ok(f);
  assert.equal(f.path, "photos/vacation");
  assert.equal(f.name, "Vacation");
  assert.deepEqual(f.shas, ["aabb", "ccdd"]);
  assert.equal(f.visibility, "public");
});

test("root folder decodes to empty path, defaults to private", () => {
  const f = parseFolder(ev([["d", "bloom-folder:__root__"]]));
  assert.equal(f?.path, "");
  assert.equal(f?.name, "Root");
  assert.equal(f?.visibility, "private");
});

test("name falls back to the last path segment", () => {
  const f = parseFolder(ev([["d", "bloom-folder:a%2Fb%2Fdocs"]]));
  assert.equal(f?.name, "docs");
});

test("ignores non-folder kind-30000 lists (e.g. the private library)", () => {
  assert.equal(parseFolder(ev([["d", "private"]])), null);
  assert.equal(parseFolder(ev([["d", "mute"]])), null);
});

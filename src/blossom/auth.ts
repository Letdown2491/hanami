// BUD-11 authorization for Blossom requests: a kind-24242 event with the verb in
// a `t` tag, an `expiration`, and a bare-domain `server` tag scoping the token to
// one host. upload/get/delete also carry the blob hash in an `x` tag.
//
// COMPLIANCE: BUD-11 requires the `server` tag to be "a lowercase domain name
// only (e.g. cdn.example.com), not a full URL." Bloom's blossomClient emits a
// full URL — a latent non-compliance that strict servers (nostr.build) reject.
import type { EventTemplate } from "nostr-tools";
import type { SignEvent } from "../nostr/signer.ts";

const BLOSSOM_AUTH_KIND = 24242;
export type BlossomVerb = "list" | "upload" | "get" | "delete";

/** Build an `Authorization: Nostr <base64>` header for a Blossom action. */
export async function blossomAuthHeader(
  signEvent: SignEvent,
  verb: BlossomVerb,
  serverUrl: string,
  opts: { sha256?: string } = {},
): Promise<string> {
  const now = Math.floor(Date.now() / 1000);
  const domain = new URL(serverUrl).hostname.toLowerCase();
  const tags: string[][] = [
    ["t", verb],
    ["expiration", String(now + 300)],
    ["server", domain],
  ];
  if (opts.sha256) tags.push(["x", opts.sha256]);
  const template: EventTemplate = { kind: BLOSSOM_AUTH_KIND, content: "", created_at: now, tags };
  const event = await signEvent(template);
  return `Nostr ${Buffer.from(JSON.stringify(event), "utf8").toString("base64")}`;
}

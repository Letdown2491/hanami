// BUD-11 authorization for Blossom requests: a kind-24242 event with the verb in
// a `t` tag, an `expiration`, and a `server` tag scoping the token to one host so
// it can't be replayed elsewhere.
//
// COMPLIANCE: BUD-11 requires the `server` tag to be "a lowercase domain name
// only (e.g. cdn.example.com), not a full URL." Bloom's blossomClient currently
// emits a full URL here — a latent non-compliance that strict servers (nostr.build)
// reject with "server tags do not include this server". We emit the domain.
import type { EventTemplate } from "nostr-tools";
import type { SignEvent } from "../nostr/signer.ts";

const BLOSSOM_AUTH_KIND = 24242;

/** Build a `list`-scoped `Authorization: Nostr <base64>` header for GET /list/<pubkey>. */
export async function listAuthHeader(signEvent: SignEvent, serverUrl: string): Promise<string> {
  const now = Math.floor(Date.now() / 1000);
  const domain = new URL(serverUrl).hostname.toLowerCase();
  const template: EventTemplate = {
    kind: BLOSSOM_AUTH_KIND,
    content: "",
    created_at: now,
    tags: [
      ["t", "list"],
      ["expiration", String(now + 300)],
      ["server", domain],
    ],
  };
  const event = await signEvent(template);
  const base64 = Buffer.from(JSON.stringify(event), "utf8").toString("base64");
  return `Nostr ${base64}`;
}

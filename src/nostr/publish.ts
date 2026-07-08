// Sign an event template via the bunker and publish it to the relays. Resolves
// when at least one relay accepts; throws if every relay rejects.
import { pool } from "./pool.ts";
import type { EventTemplate } from "nostr-tools";
import type { SignEvent } from "./signer.ts";

export async function publishEvent(
  relays: string[],
  signEvent: SignEvent,
  template: EventTemplate,
): Promise<void> {
  const signed = await signEvent(template);
  try {
    await Promise.any(pool.publish(relays, signed));
  } catch {
    throw new Error("no relay accepted the event");
  }
}

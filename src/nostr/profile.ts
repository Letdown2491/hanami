// The user's kind-0 metadata (name, avatar, nip05) for the header.
import { pool, withTimeout } from "./pool.ts";

export type Profile = { name?: string; picture?: string; nip05?: string };

export async function fetchProfile(relays: string[], pubkey: string): Promise<Profile> {
  const event = await withTimeout(
    pool.get(relays, { kinds: [0], authors: [pubkey] }),
    6000,
    "profile",
  ).catch(() => null);
  if (!event) return {};
  try {
    const meta = JSON.parse(event.content) as Record<string, unknown>;
    const str = (v: unknown): string | undefined =>
      typeof v === "string" && v.trim() ? v.trim() : undefined;
    return {
      name: str(meta.display_name) ?? str(meta.name),
      picture: str(meta.picture),
      nip05: str(meta.nip05),
    };
  } catch {
    return {};
  }
}

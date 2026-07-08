// BUD-12 delete: DELETE /<sha256> with a BUD-11 delete-scoped auth token.
import { blossomAuthHeader } from "./auth.ts";
import type { SignEvent } from "../nostr/signer.ts";

export type DeleteResult = { server: string; ok: boolean; error?: string };

export async function deleteFromServer(
  server: string,
  sha256: string,
  signEvent: SignEvent,
): Promise<DeleteResult> {
  const base = server.replace(/\/+$/, "");
  try {
    const auth = await blossomAuthHeader(signEvent, "delete", base, { sha256 });
    const res = await fetch(`${base}/${sha256}`, {
      method: "DELETE",
      headers: { authorization: auth },
      signal: AbortSignal.timeout(30_000),
    });
    // 404 = already gone; treat as success so a partial delete can be retried.
    if (res.ok || res.status === 404) return { server, ok: true };
    const reason = res.headers.get("x-reason") ?? (await res.text().catch(() => "")).slice(0, 120);
    return { server, ok: false, error: `HTTP ${res.status}${reason ? ` · ${reason}` : ""}` };
  } catch (err) {
    return { server, ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

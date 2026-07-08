// BUD-12 blob enumeration: GET /list/<pubkey> → array of blob descriptors.
// This is the ported seed of Bloom's multi-server storage layer. NOTE: BUD-12
// marks /list "unrecommended" — the migration replaces this with a client-side
// manifest (see MIGRATION.md §9). For the pilot it's the simplest real read.
import { blossomAuthHeader } from "./auth.ts";
import type { SignEvent } from "../nostr/signer.ts";

export type BlobDescriptor = {
  sha256: string;
  url?: string;
  size?: number;
  type?: string;
  uploaded?: number;
};

export type ServerListing =
  | { server: string; ok: true; blobs: BlobDescriptor[] }
  | { server: string; ok: false; error: string };

export async function listServer(
  server: string,
  pubkey: string,
  signEvent?: SignEvent,
): Promise<ServerListing> {
  const base = server.replace(/\/+$/, "");
  try {
    // Many servers reject anonymous /list; send a signed BUD-11 token whenever a
    // signer is available. Servers that don't require it simply ignore it.
    const headers: Record<string, string> = { accept: "application/json" };
    if (signEvent) headers.Authorization = await blossomAuthHeader(signEvent, "list", base);
    const res = await fetch(`${base}/list/${pubkey}`, {
      headers,
      signal: AbortSignal.timeout(8000),
    });
    if (!res.ok) {
      // Blossom servers put a human reason in X-Reason or the body — surface it.
      const reason = res.headers.get("x-reason") ?? (await res.text().catch(() => "")).slice(0, 120);
      return { server, ok: false, error: `HTTP ${res.status}${reason ? ` · ${reason}` : ""}` };
    }
    const data: unknown = await res.json();
    if (!Array.isArray(data)) return { server, ok: false, error: "unexpected response shape" };
    const blobs = data
      .map(normalize)
      .filter((blob): blob is BlobDescriptor => blob !== null)
      .sort((a, b) => (b.uploaded ?? 0) - (a.uploaded ?? 0));
    return { server, ok: true, blobs };
  } catch (err) {
    return { server, ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

function normalize(raw: unknown): BlobDescriptor | null {
  if (!raw || typeof raw !== "object") return null;
  const record = raw as Record<string, unknown>;
  const sha256 = typeof record.sha256 === "string" ? record.sha256 : undefined;
  if (!sha256) return null;
  return {
    sha256,
    url: typeof record.url === "string" ? record.url : undefined,
    size: typeof record.size === "number" ? record.size : undefined,
    type: typeof record.type === "string" ? record.type : undefined,
    uploaded: typeof record.uploaded === "number" ? record.uploaded : undefined,
  };
}

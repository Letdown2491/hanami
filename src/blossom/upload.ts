// BUD-02 upload: PUT /upload with the raw file bytes and a BUD-11 upload-scoped
// auth token (carrying the blob's sha256 in the `x` tag), signed via the bunker.
import { createHash } from "node:crypto";
import { blossomAuthHeader } from "./auth.ts";
import type { SignEvent } from "../nostr/signer.ts";

export type UploadResult = { server: string; ok: boolean; url?: string; error?: string };

export const sha256Hex = (bytes: Uint8Array): string =>
  createHash("sha256").update(bytes).digest("hex");

export async function uploadToServer(
  server: string,
  bytes: Buffer,
  sha256: string,
  type: string,
  signEvent: SignEvent,
): Promise<UploadResult> {
  const base = server.replace(/\/+$/, "");
  try {
    const auth = await blossomAuthHeader(signEvent, "upload", base, { sha256 });
    const res = await fetch(`${base}/upload`, {
      method: "PUT",
      headers: { authorization: auth, "content-type": type || "application/octet-stream" },
      body: bytes,
      signal: AbortSignal.timeout(120_000),
    });
    if (!res.ok) {
      const reason = res.headers.get("x-reason") ?? (await res.text().catch(() => "")).slice(0, 140);
      return { server, ok: false, error: `HTTP ${res.status}${reason ? ` · ${reason}` : ""}` };
    }
    const descriptor = (await res.json().catch(() => null)) as { url?: string } | null;
    return { server, ok: true, url: descriptor?.url ?? `${base}/${sha256}` };
  } catch (err) {
    return { server, ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

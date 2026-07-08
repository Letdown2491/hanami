// Media proxy: the browser never connects to a third-party Blossom host — the
// daemon fetches the bytes and streams them back, so no IP / referrer leak.
// Forwards Range requests so video/audio can seek. SSRF-guarded.
import type { ServerResponse } from "node:http";
import { Readable } from "node:stream";
import { pipeline } from "node:stream/promises";

/** Reject non-http(s) and obvious private/loopback hosts (basic SSRF guard). */
export function isPublicHttpUrl(raw: string): boolean {
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    return false;
  }
  if (url.protocol !== "https:" && url.protocol !== "http:") return false;
  const host = url.hostname.toLowerCase();
  if (host === "localhost" || host.endsWith(".local")) return false;
  if (/^(127\.|10\.|192\.168\.|169\.254\.|0\.0\.0\.0|::1$)/.test(host)) return false;
  if (/^172\.(1[6-9]|2\d|3[01])\./.test(host)) return false;
  return true;
}

export async function proxyBlob(
  rawUrl: string,
  res: ServerResponse,
  range?: string,
): Promise<void> {
  if (!isPublicHttpUrl(rawUrl)) {
    res.writeHead(400, { "content-type": "text/plain" }).end("invalid or non-public url");
    return;
  }
  const reqHeaders: Record<string, string> = {};
  if (range) reqHeaders.range = range;
  let upstream: Response;
  try {
    upstream = await fetch(rawUrl, { headers: reqHeaders, signal: AbortSignal.timeout(30_000) });
  } catch (err) {
    res.writeHead(502, { "content-type": "text/plain" }).end(err instanceof Error ? err.message : "fetch failed");
    return;
  }
  if (!upstream.ok && upstream.status !== 206) {
    res.writeHead(upstream.status, { "content-type": "text/plain" }).end(`upstream ${upstream.status}`);
    return;
  }
  const outHeaders: Record<string, string> = {
    "content-type": upstream.headers.get("content-type") ?? "application/octet-stream",
    "cache-control": "private, max-age=300",
    "accept-ranges": "bytes",
  };
  const len = upstream.headers.get("content-length");
  if (len) outHeaders["content-length"] = len;
  const contentRange = upstream.headers.get("content-range");
  if (contentRange) outHeaders["content-range"] = contentRange;
  res.writeHead(upstream.status, outHeaders);
  if (!upstream.body) {
    res.end();
    return;
  }
  try {
    await pipeline(Readable.fromWeb(upstream.body as Parameters<typeof Readable.fromWeb>[0]), res);
  } catch {
    res.destroy();
  }
}

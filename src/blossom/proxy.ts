// Media proxy: the browser never connects to a third-party Blossom host — the
// daemon fetches the bytes and streams them back, so no IP / referrer leak.
// Mirrors Satori's /media route. (Pilot: buffers the body and is SSRF-guarded;
// production should stream and honour Range requests for video seeking.)
import type { ServerResponse } from "node:http";

const MAX_BYTES = 100 * 1024 * 1024;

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

export async function proxyBlob(rawUrl: string, res: ServerResponse): Promise<void> {
  if (!isPublicHttpUrl(rawUrl)) {
    res.writeHead(400, { "content-type": "text/plain" }).end("invalid or non-public url");
    return;
  }
  let upstream: Response;
  try {
    upstream = await fetch(rawUrl, { signal: AbortSignal.timeout(15000) });
  } catch (err) {
    res.writeHead(502, { "content-type": "text/plain" }).end(err instanceof Error ? err.message : "fetch failed");
    return;
  }
  if (!upstream.ok) {
    res.writeHead(upstream.status, { "content-type": "text/plain" }).end(`upstream ${upstream.status}`);
    return;
  }
  if (Number(upstream.headers.get("content-length") ?? 0) > MAX_BYTES) {
    res.writeHead(413, { "content-type": "text/plain" }).end("too large to proxy");
    return;
  }
  const body = Buffer.from(await upstream.arrayBuffer());
  res.writeHead(200, {
    "content-type": upstream.headers.get("content-type") ?? "application/octet-stream",
    "content-length": String(body.length),
    "cache-control": "private, max-age=300",
  });
  res.end(body);
}

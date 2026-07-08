// bloom-daemon — pilot slice.
// Flow: sign in (bunker or npub) → discover NIP-65 relays → fetch the kind-10063
// server list → list blobs on each server (BUD-12) → render one page.
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { readFile } from "node:fs/promises";
import { decode, npubEncode } from "nostr-tools/nip19";
import { getReplaceable, BOOTSTRAP_RELAYS } from "./nostr/pool.ts";
import { RELAY_LIST, BLOSSOM_SERVERS } from "./nostr/kinds.ts";
import { connectBunker, restoreBunker, type ActiveSigner, type SignEvent } from "./nostr/signer.ts";
import { listServer, type ServerListing, type BlobDescriptor } from "./blossom/list.ts";
import { proxyBlob } from "./blossom/proxy.ts";
import { uploadToServer, sha256Hex, type UploadResult } from "./blossom/upload.ts";
import { deleteFromServer } from "./blossom/delete.ts";
import { fetchFolders, type Folder } from "./nostr/folders.ts";
import { fetchProfile, type Profile } from "./nostr/profile.ts";
import { parseQuery } from "./blossom/search.ts";
import { signInPage, libraryPage, previewFragment, uploadResultFragment } from "./render/page.ts";
import { saveSession, loadSession, clearSession, type PersistedSession } from "./data/session-store.ts";

// Scripts shipped to the browser: helm.js (fragment swaps) + the upload island.
const HELM_JS = await readFile(new URL("../public/helm.js", import.meta.url));
const UPLOAD_JS = await readFile(new URL("../public/upload.js", import.meta.url));
const MAX_UPLOAD = 200 * 1024 * 1024;

// Single-user daemon → a single in-memory session. No cookies needed.
type Session = { pubkey: string; signer?: ActiveSigner };
let session: Session | null = null;

const PORT = Number(process.env.PORT ?? 8788); // 8787 is Satori's default

async function signIn(id: string): Promise<{ session: Session; persist: PersistedSession }> {
  const value = id.trim();
  if (!value) throw new Error("Paste a bunker:// URI or an npub.");
  if (value.startsWith("npub1")) {
    const decoded = decode(value);
    if (decoded.type !== "npub") throw new Error("That doesn't decode to an npub.");
    return { session: { pubkey: decoded.data }, persist: { kind: "npub", pubkey: decoded.data } };
  }
  if (value.startsWith("bunker://") || value.includes("@")) {
    const { signer, persisted } = await connectBunker(value);
    return { session: { pubkey: signer.pubkey, signer }, persist: persisted };
  }
  throw new Error("Unrecognized input — expected a bunker:// URI or npub1…");
}

/** Restore a persisted session on startup so refreshes/restarts skip sign-in. */
async function restoreSession(): Promise<void> {
  const saved = await loadSession();
  if (!saved) return;
  try {
    if (saved.kind === "npub") {
      session = { pubkey: saved.pubkey };
    } else {
      const signer = await restoreBunker(saved);
      session = { pubkey: signer.pubkey, signer };
    }
    console.log(`restored ${saved.kind} session`);
  } catch (err) {
    console.error(`session restore failed, clearing: ${err instanceof Error ? err.message : err}`);
    await clearSession();
  }
}

/** Discover the user's NIP-65 relays, then their kind-10063 Blossom server list. */
async function resolveServers(pubkey: string): Promise<{ relays: string[]; servers: string[] }> {
  const relayEvent = await getReplaceable(BOOTSTRAP_RELAYS, RELAY_LIST, pubkey).catch(() => null);
  const declared = relayEvent?.tags
    .filter(tag => tag[0] === "r" && typeof tag[1] === "string")
    .map(tag => tag[1] as string) ?? [];
  const relays = declared.length > 0 ? declared : BOOTSTRAP_RELAYS;
  const serverEvent = await getReplaceable(relays, BLOSSOM_SERVERS, pubkey).catch(() => null);
  const servers = serverEvent?.tags
    .filter(tag => tag[0] === "server" && typeof tag[1] === "string")
    .map(tag => tag[1] as string) ?? [];
  return { relays, servers };
}

async function loadLibrary(
  pubkey: string,
  signEvent?: SignEvent,
  query?: string,
): Promise<{
  relays: string[];
  servers: ServerListing[];
  folders: Folder[];
  blobBySha: Map<string, BlobDescriptor>;
  profile: Profile;
}> {
  const { relays, servers } = await resolveServers(pubkey);

  // Folders (kind 30000) and profile (kind 0) need no signing — fetch them
  // concurrently with the per-server listings (which sign sequentially).
  const foldersPromise = fetchFolders(relays, pubkey).catch(() => [] as Folder[]);
  const profilePromise = fetchProfile(relays, pubkey).catch(() => ({}) as Profile);
  const listings: ServerListing[] = [];
  for (const server of servers) {
    listings.push(await listServer(server, pubkey, signEvent));
  }
  const folders = await foldersPromise;
  const profile = await profilePromise;

  // Optional search filter over the blobs we listed.
  const predicate = query ? parseQuery(query) : null;
  if (predicate) {
    for (const listing of listings) {
      if (listing.ok) listing.blobs = listing.blobs.filter(predicate);
    }
  }

  // Resolve folder membership to real blobs (with url/type for preview).
  const blobBySha = new Map<string, BlobDescriptor>();
  for (const listing of listings) {
    if (!listing.ok) continue;
    for (const blob of listing.blobs) {
      if (!blobBySha.has(blob.sha256)) blobBySha.set(blob.sha256, blob);
    }
  }
  return { relays, servers: listings, folders, blobBySha, profile };
}

function send(res: ServerResponse, status: number, body: string, type = "text/html; charset=utf-8"): void {
  res.writeHead(status, { "content-type": type });
  res.end(body);
}

function redirect(res: ServerResponse, location: string): void {
  res.writeHead(302, { location });
  res.end();
}

function readBody(req: IncomingMessage): Promise<string> {
  return new Promise((resolve, reject) => {
    let data = "";
    req.on("data", chunk => {
      data += chunk;
      if (data.length > 1_000_000) reject(new Error("request body too large"));
    });
    req.on("end", () => resolve(data));
    req.on("error", reject);
  });
}

function readRawBody(req: IncomingMessage, maxBytes: number): Promise<Buffer> {
  return new Promise((resolve, reject) => {
    const chunks: Buffer[] = [];
    let size = 0;
    req.on("data", (chunk: Buffer) => {
      size += chunk.length;
      if (size > maxBytes) {
        reject(new Error("file exceeds the upload size limit"));
        req.destroy();
        return;
      }
      chunks.push(chunk);
    });
    req.on("end", () => resolve(Buffer.concat(chunks)));
    req.on("error", reject);
  });
}

const server = createServer(async (req, res) => {
  try {
    const url = new URL(req.url ?? "/", "http://localhost");

    if (req.method === "GET" && url.pathname === "/") {
      return session ? redirect(res, "/library") : send(res, 200, signInPage());
    }

    if (req.method === "POST" && url.pathname === "/signin") {
      const body = await readBody(req);
      const id = new URLSearchParams(body).get("id") ?? "";
      try {
        const result = await signIn(id);
        session = result.session;
        await saveSession(result.persist);
      } catch (err) {
        return send(res, 200, signInPage(err instanceof Error ? err.message : String(err)));
      }
      return redirect(res, "/library");
    }

    if (req.method === "GET" && url.pathname === "/library") {
      if (!session) return redirect(res, "/");
      const query = url.searchParams.get("q") ?? "";
      const { relays, servers, folders, blobBySha, profile } = await loadLibrary(
        session.pubkey,
        session.signer?.signEvent,
        query,
      );
      return send(res, 200, libraryPage({
        npub: npubEncode(session.pubkey),
        relays,
        servers,
        folders,
        blobBySha,
        profile,
        query,
        canUpload: Boolean(session.signer),
      }));
    }

    if (req.method === "GET" && url.pathname === "/helm.js") {
      res.writeHead(200, {
        "content-type": "application/javascript; charset=utf-8",
        "cache-control": "max-age=3600",
      });
      return void res.end(HELM_JS);
    }

    if (req.method === "GET" && url.pathname === "/upload.js") {
      res.writeHead(200, {
        "content-type": "application/javascript; charset=utf-8",
        "cache-control": "max-age=3600",
      });
      return void res.end(UPLOAD_JS);
    }

    if (req.method === "POST" && url.pathname === "/upload") {
      if (!session?.signer) {
        return send(res, 200, uploadResultFragment({ error: "Sign in with a bunker to upload." }));
      }
      const name = url.searchParams.get("name") ?? "upload";
      const type = url.searchParams.get("type") ?? "application/octet-stream";
      let bytes: Buffer;
      try {
        bytes = await readRawBody(req, MAX_UPLOAD);
      } catch (err) {
        return send(res, 200, uploadResultFragment({ error: err instanceof Error ? err.message : "read failed" }));
      }
      if (bytes.length === 0) {
        return send(res, 200, uploadResultFragment({ error: "empty file" }));
      }
      const sha256 = sha256Hex(bytes);
      const { servers } = await resolveServers(session.pubkey);
      if (servers.length === 0) {
        return send(res, 200, uploadResultFragment({ error: "No Blossom servers in your list." }));
      }
      // Sequential: one bunker signature per server (upload-scoped BUD-11 auth).
      const results: UploadResult[] = [];
      for (const server of servers) {
        results.push(await uploadToServer(server, bytes, sha256, type, session.signer.signEvent));
      }
      return send(res, 200, uploadResultFragment({ name, sha256, results }));
    }

    if (req.method === "DELETE" && url.pathname === "/delete") {
      if (!session?.signer) {
        res.writeHead(403, { "content-type": "text/plain" });
        return void res.end("forbidden");
      }
      const sha = (url.searchParams.get("sha") ?? "").toLowerCase();
      if (!/^[0-9a-f]{64}$/.test(sha)) {
        res.writeHead(400, { "content-type": "text/plain" });
        return void res.end("bad sha");
      }
      const { servers } = await resolveServers(session.pubkey);
      for (const server of servers) {
        await deleteFromServer(server, sha, session.signer.signEvent);
      }
      // Tell helm.js to reload so the blob disappears from every view.
      res.writeHead(200, { "H-Refresh": "true", "content-type": "text/plain" });
      return void res.end("deleted");
    }

    if (req.method === "GET" && url.pathname === "/preview") {
      if (!session) return redirect(res, "/");
      return send(res, 200, previewFragment({
        url: url.searchParams.get("u") ?? "",
        type: url.searchParams.get("type") ?? "",
        sha: url.searchParams.get("sha") ?? "",
      }));
    }

    if (req.method === "GET" && url.pathname === "/blob") {
      if (!session) {
        res.writeHead(403, { "content-type": "text/plain" });
        return void res.end("forbidden");
      }
      return void (await proxyBlob(url.searchParams.get("u") ?? "", res, req.headers.range));
    }

    if (url.pathname === "/logout") {
      // NIP-46 courtesy: tell the bunker the session is ending (it may ignore it).
      await session?.signer?.logout().catch(() => {});
      session = null;
      await clearSession();
      return redirect(res, "/");
    }

    send(res, 404, "not found", "text/plain");
  } catch (err) {
    console.error(err);
    send(res, 500, `error: ${err instanceof Error ? err.message : String(err)}`, "text/plain");
  }
});

await restoreSession();

server.listen(PORT, () => {
  console.log(`bloom-daemon pilot → http://127.0.0.1:${PORT}`);
});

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
import { fetchFolders, type Folder } from "./nostr/folders.ts";
import { signInPage, libraryPage, previewFragment } from "./render/page.ts";
import { saveSession, loadSession, clearSession, type PersistedSession } from "./data/session-store.ts";

// The one script shipped to the browser: helm.js (htmx-style fragment swaps).
const HELM_JS = await readFile(new URL("../public/helm.js", import.meta.url));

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

async function loadLibrary(
  pubkey: string,
  signEvent?: SignEvent,
): Promise<{
  relays: string[];
  servers: ServerListing[];
  folders: Folder[];
  blobBySha: Map<string, BlobDescriptor>;
}> {
  // 1. Discover the user's NIP-65 relays from bootstrap relays.
  const relayEvent = await getReplaceable(BOOTSTRAP_RELAYS, RELAY_LIST, pubkey).catch(() => null);
  const declared = relayEvent?.tags
    .filter(tag => tag[0] === "r" && typeof tag[1] === "string")
    .map(tag => tag[1] as string) ?? [];
  const relays = declared.length > 0 ? declared : BOOTSTRAP_RELAYS;

  // 2. Fetch the Blossom server list (kind 10063) from those relays.
  const serverEvent = await getReplaceable(relays, BLOSSOM_SERVERS, pubkey).catch(() => null);
  const servers = serverEvent?.tags
    .filter(tag => tag[0] === "server" && typeof tag[1] === "string")
    .map(tag => tag[1] as string) ?? [];

  // 3. List blobs on each server. Sequential so the bunker signs one auth token
  //    at a time — nostr-tools' BunkerSigner queues poorly under concurrency
  //    (Satori's hardened signer will let us parallelize this later).
  // Folders (kind 30000) need no signing — fetch them concurrently with the
  // per-server blob listings (which do sequential bunker signing).
  const foldersPromise = fetchFolders(relays, pubkey).catch(() => [] as Folder[]);
  const listings: ServerListing[] = [];
  for (const server of servers) {
    listings.push(await listServer(server, pubkey, signEvent));
  }
  const folders = await foldersPromise;

  // Resolve folder membership to real blobs (with url/type for preview).
  const blobBySha = new Map<string, BlobDescriptor>();
  for (const listing of listings) {
    if (!listing.ok) continue;
    for (const blob of listing.blobs) {
      if (!blobBySha.has(blob.sha256)) blobBySha.set(blob.sha256, blob);
    }
  }
  return { relays, servers: listings, folders, blobBySha };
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
      const { relays, servers, folders, blobBySha } = await loadLibrary(
        session.pubkey,
        session.signer?.signEvent,
      );
      return send(res, 200, libraryPage({
        npub: npubEncode(session.pubkey),
        relays,
        servers,
        folders,
        blobBySha,
      }));
    }

    if (req.method === "GET" && url.pathname === "/helm.js") {
      res.writeHead(200, {
        "content-type": "application/javascript; charset=utf-8",
        "cache-control": "max-age=3600",
      });
      return void res.end(HELM_JS);
    }

    if (req.method === "GET" && url.pathname === "/preview") {
      return send(res, 200, previewFragment({
        url: url.searchParams.get("u") ?? "",
        type: url.searchParams.get("type") ?? "",
        sha: url.searchParams.get("sha") ?? "",
      }));
    }

    if (req.method === "GET" && url.pathname === "/blob") {
      return void (await proxyBlob(url.searchParams.get("u") ?? "", res));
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

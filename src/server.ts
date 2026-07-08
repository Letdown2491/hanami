// bloom-daemon — pilot slice.
// Flow: sign in (bunker or npub) → discover NIP-65 relays → fetch the kind-10063
// server list → list blobs on each server (BUD-12) → render one page.
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { readFile } from "node:fs/promises";
import { decode, npubEncode } from "nostr-tools/nip19";
import { getReplaceable, BOOTSTRAP_RELAYS } from "./nostr/pool.ts";
import { RELAY_LIST, BLOSSOM_SERVERS } from "./nostr/kinds.ts";
import { connectBunker, restoreBunker, type ActiveSigner } from "./nostr/signer.ts";
import { listServer, type ServerListing, type BlobDescriptor } from "./blossom/list.ts";
import { proxyBlob } from "./blossom/proxy.ts";
import { serveDecryptedBlob } from "./blossom/privateBlob.ts";
import { uploadToServer, sha256Hex, type UploadResult } from "./blossom/upload.ts";
import { deleteFromServer } from "./blossom/delete.ts";
import {
  fetchFolders,
  buildNameMap,
  childFolders,
  folderAt,
  deleteFolder,
  type Folder,
} from "./nostr/folders.ts";
import { fetchProfile, type Profile } from "./nostr/profile.ts";
import {
  fetchPrivateList,
  unlockPrivateList,
  removePrivateEntry,
  clearPrivateCache,
  type PrivateEntry,
} from "./nostr/privateList.ts";
import { parseQuery } from "./blossom/search.ts";
import {
  signInPage,
  libraryPage,
  previewFragment,
  uploadResultFragment,
  type Crumb,
  type FileItem,
  type FolderCard,
  type PageNav,
} from "./render/page.ts";
import { saveSession, loadSession, clearSession, type PersistedSession } from "./data/session-store.ts";

// Scripts shipped to the browser: helm.js (swaps) + upload + lightbox islands.
const HELM_JS = await readFile(new URL("../public/helm.js", import.meta.url));
const UPLOAD_JS = await readFile(new URL("../public/upload.js", import.meta.url));
const LIGHTBOX_JS = await readFile(new URL("../public/lightbox.js", import.meta.url));
const MAX_UPLOAD = 200 * 1024 * 1024;
const PAGE_SIZE = 60;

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
  signer?: ActiveSigner,
): Promise<{
  relays: string[];
  serverCount: number;
  totalBlobs: number;
  folders: Folder[];
  blobBySha: Map<string, BlobDescriptor>;
  nameBySha: Map<string, string>;
  allBlobs: BlobDescriptor[];
  profile: Profile;
  privateBySha: Map<string, PrivateEntry>;
  privateByFolder: Map<string, PrivateEntry[]>;
  privateLocked: boolean;
}> {
  const { relays, servers } = await resolveServers(pubkey);

  // Folders (kind 30000), profile (kind 0), and the private list all need no blob
  // signing — fetch concurrently with the per-server listings (which sign).
  const foldersPromise = fetchFolders(relays, pubkey).catch(() => [] as Folder[]);
  const profilePromise = fetchProfile(relays, pubkey).catch(() => ({}) as Profile);
  const privatePromise = signer
    ? fetchPrivateList(relays, pubkey, signer.nip44Decrypt).catch(() => ({ locked: false, entries: [] }))
    : Promise.resolve({ locked: false, entries: [] as PrivateEntry[] });
  const listings: ServerListing[] = [];
  for (const server of servers) {
    listings.push(await listServer(server, pubkey, signer?.signEvent));
  }
  const folders = await foldersPromise;
  const profile = await profilePromise;
  const priv = await privatePromise;

  // Dedupe blobs across servers (a blob may be replicated on several).
  const blobBySha = new Map<string, BlobDescriptor>();
  for (const listing of listings) {
    if (!listing.ok) continue;
    for (const blob of listing.blobs) {
      if (!blobBySha.has(blob.sha256)) blobBySha.set(blob.sha256, blob);
    }
  }
  const allBlobs = [...blobBySha.values()].sort((a, b) => (b.uploaded ?? 0) - (a.uploaded ?? 0));

  // Names: folder file-hints, plus private-list entry names.
  const nameBySha = buildNameMap(folders);
  for (const entry of priv.entries) {
    if (entry.name && !nameBySha.has(entry.sha256)) nameBySha.set(entry.sha256, entry.name);
  }
  // Place private files in folders: an explicit folderPath wins; otherwise match
  // the file's (encrypted) sha against a folder's x-tags; else unfiled (root "").
  const shaToFolderPath = new Map<string, string>();
  for (const folder of folders) {
    for (const sha of folder.shas) if (!shaToFolderPath.has(sha)) shaToFolderPath.set(sha, folder.path);
  }
  const privateBySha = new Map<string, PrivateEntry>();
  const privateByFolder = new Map<string, PrivateEntry[]>();
  for (const entry of priv.entries) {
    privateBySha.set(entry.sha256, entry);
    const key = entry.folderPath || shaToFolderPath.get(entry.sha256) || "";
    const list = privateByFolder.get(key) ?? [];
    list.push(entry);
    privateByFolder.set(key, list);
  }

  return {
    relays,
    serverCount: servers.length,
    totalBlobs: allBlobs.length,
    folders,
    blobBySha,
    nameBySha,
    allBlobs,
    profile,
    privateBySha,
    privateByFolder,
    privateLocked: priv.locked,
  };
}

function buildCrumbs(path: string): Crumb[] {
  const crumbs: Crumb[] = [{ label: "Home", href: "/library" }];
  if (!path) return crumbs;
  let acc = "";
  for (const seg of path.split("/").filter(Boolean)) {
    acc = acc ? `${acc}/${seg}` : seg;
    crumbs.push({ label: seg, href: `/library?path=${encodeURIComponent(acc)}` });
  }
  return crumbs;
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

    if (req.method === "POST" && url.pathname === "/unlock") {
      if (!session) return redirect(res, "/");
      const body = await readBody(req);
      const passphrase = new URLSearchParams(body).get("passphrase") ?? "";
      const { relays } = await resolveServers(session.pubkey);
      const ok = await unlockPrivateList(relays, session.pubkey, passphrase);
      return redirect(res, ok ? "/library" : "/library?unlock=fail");
    }

    if (req.method === "GET" && url.pathname === "/library") {
      if (!session) return redirect(res, "/");
      const data = await loadLibrary(session.pubkey, session.signer);
      const query = url.searchParams.get("q") ?? "";
      const path = url.searchParams.get("path") ?? "";
      const wantAll = url.searchParams.get("view") === "all" || query !== "";

      const toItem = (blob: BlobDescriptor): FileItem => ({
        sha: blob.sha256,
        name: data.nameBySha.get(blob.sha256) ?? `${blob.sha256.slice(0, 10)}…`,
        type: blob.type ?? "",
        size: blob.size,
        url: blob.url,
      });
      const privateItem = (entry: PrivateEntry): FileItem => ({
        sha: entry.sha256,
        name: entry.name ?? `${entry.sha256.slice(0, 10)}…`,
        type: entry.type ?? "",
        size: entry.size,
        url: undefined, // encrypted — no preview until we decrypt the blob
        locked: true,
      });

      let crumbs: Crumb[];
      let folderCards: FolderCard[] = [];
      let files: FileItem[];
      let nav: PageNav | undefined;
      let allFilesHref: string | undefined;

      if (wantAll) {
        const predicate = query ? parseQuery(query) : null;
        const matched = predicate ? data.allBlobs.filter(predicate) : data.allBlobs;
        const totalPages = Math.max(1, Math.ceil(matched.length / PAGE_SIZE));
        const page = Math.min(Math.max(1, Number(url.searchParams.get("page")) || 1), totalPages);
        files = matched.slice((page - 1) * PAGE_SIZE, page * PAGE_SIZE).map(toItem);
        crumbs = [
          { label: "Home", href: "/library" },
          { label: query ? `Search “${query}”` : "All files", href: "#" },
        ];
        const qs = (p: number): string =>
          `/library?view=all${query ? `&q=${encodeURIComponent(query)}` : ""}&page=${p}`;
        nav = {
          label: `page ${page} / ${totalPages}`,
          prevHref: page > 1 ? qs(page - 1) : undefined,
          nextHref: page < totalPages ? qs(page + 1) : undefined,
        };
      } else {
        folderCards = childFolders(data.folders, path).map(folder => ({
          name: folder.name,
          href: `/library?path=${encodeURIComponent(folder.path)}`,
          path: folder.path,
          // Count only public shas that are actually on a server (private files'
          // x-tags are original shas, not on servers) + decrypted private files.
          count:
            folder.shas.filter(sha => data.blobBySha.has(sha) && !data.privateBySha.has(sha)).length +
            (data.privateByFolder.get(folder.path)?.length ?? 0),
          isPrivate: folder.visibility === "private",
        }));
        const folder = folderAt(data.folders, path);
        const publicFiles = (folder?.shas ?? [])
          .filter(sha => !data.privateBySha.has(sha))
          .map(sha => data.blobBySha.get(sha))
          .filter((blob): blob is BlobDescriptor => blob !== undefined)
          .map(toItem);
        const privateFiles = (data.privateByFolder.get(path) ?? []).map(privateItem);
        files = [...publicFiles, ...privateFiles];
        crumbs = buildCrumbs(path);
        if (path === "") allFilesHref = "/library?view=all";
      }

      return send(res, 200, libraryPage({
        npub: npubEncode(session.pubkey),
        profile: data.profile,
        query,
        canUpload: Boolean(session.signer),
        crumbs,
        folders: folderCards,
        files,
        allFilesHref,
        allFilesCount: data.totalBlobs,
        totalBlobs: data.totalBlobs,
        serverCount: data.serverCount,
        relays: data.relays,
        nav,
        privateLocked: data.privateLocked,
        unlockError: url.searchParams.get("unlock") === "fail",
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

    if (req.method === "GET" && url.pathname === "/lightbox.js") {
      res.writeHead(200, {
        "content-type": "application/javascript; charset=utf-8",
        "cache-control": "max-age=3600",
      });
      return void res.end(LIGHTBOX_JS);
    }

    // Empty response — used by the lightbox close button to clear #lightbox.
    if (req.method === "GET" && url.pathname === "/blank") {
      return send(res, 200, "");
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

    if (req.method === "DELETE" && url.pathname === "/folder-delete") {
      if (!session?.signer) {
        res.writeHead(403, { "content-type": "text/plain" });
        return void res.end("forbidden");
      }
      const path = url.searchParams.get("path") ?? "";
      if (!path) {
        res.writeHead(400, { "content-type": "text/plain" });
        return void res.end("no folder");
      }
      const { relays } = await resolveServers(session.pubkey);
      const folders = await fetchFolders(relays, session.pubkey);
      const target = folderAt(folders, path);
      if (!target) {
        res.writeHead(404, { "content-type": "text/plain" });
        return void res.end("folder not found");
      }
      // Delete the folder and every nested folder beneath it.
      const subtree = folders.filter(f => f.path === path || f.path.startsWith(`${path}/`));
      try {
        for (const folder of subtree) {
          await deleteFolder(relays, session.pubkey, folder.identifier, session.signer.signEvent);
        }
        res.writeHead(200, { "H-Refresh": "true", "content-type": "text/plain" });
        return void res.end("deleted");
      } catch (err) {
        res.writeHead(500, { "content-type": "text/plain" });
        return void res.end(err instanceof Error ? err.message : "delete failed");
      }
    }

    if (req.method === "DELETE" && url.pathname === "/reference-delete") {
      if (!session?.signer) {
        res.writeHead(403, { "content-type": "text/plain" });
        return void res.end("forbidden");
      }
      const sha = (url.searchParams.get("sha") ?? "").toLowerCase();
      if (!/^[0-9a-f]{64}$/.test(sha)) {
        res.writeHead(400, { "content-type": "text/plain" });
        return void res.end("bad sha");
      }
      const { relays, servers } = await resolveServers(session.pubkey);
      const result = await removePrivateEntry(
        relays,
        session.pubkey,
        sha,
        session.signer.signEvent,
        session.signer.nip44Decrypt,
        session.signer.nip44Encrypt,
      );
      if (!result.ok) {
        res.writeHead(400, { "content-type": "text/plain" });
        return void res.end(result.error ?? "could not remove reference");
      }
      // Also delete the now-orphaned encrypted blob (best-effort; a dead ref 404s).
      for (const server of servers) {
        await deleteFromServer(server, sha, session.signer.signEvent);
      }
      res.writeHead(200, { "H-Refresh": "true", "content-type": "text/plain" });
      return void res.end("removed");
    }

    if (req.method === "GET" && url.pathname === "/preview") {
      if (!session) return redirect(res, "/");
      const sha = url.searchParams.get("sha");
      const src = sha
        ? `/private-blob?sha=${encodeURIComponent(sha)}`
        : `/blob?u=${encodeURIComponent(url.searchParams.get("u") ?? "")}`;
      return send(res, 200, previewFragment({
        src,
        type: url.searchParams.get("type") ?? "",
        name: url.searchParams.get("name") ?? "file",
      }));
    }

    if (req.method === "GET" && url.pathname === "/blob") {
      if (!session) {
        res.writeHead(403, { "content-type": "text/plain" });
        return void res.end("forbidden");
      }
      return void (await proxyBlob(url.searchParams.get("u") ?? "", res, req.headers.range));
    }

    if (req.method === "GET" && url.pathname === "/private-blob") {
      if (!session?.signer) {
        res.writeHead(403, { "content-type": "text/plain" });
        return void res.end("forbidden");
      }
      const sha = (url.searchParams.get("sha") ?? "").toLowerCase();
      if (!/^[0-9a-f]{64}$/.test(sha)) {
        res.writeHead(400, { "content-type": "text/plain" });
        return void res.end("bad sha");
      }
      const { relays, servers } = await resolveServers(session.pubkey);
      const priv = await fetchPrivateList(relays, session.pubkey, session.signer.nip44Decrypt);
      const entry = priv.entries.find(e => e.sha256 === sha);
      if (!entry?.encryption) {
        res.writeHead(404, { "content-type": "text/plain" });
        return void res.end("not a private file");
      }
      // Content-addressed: the same sha can come from ANY server that holds it,
      // so try the entry's recorded servers AND the user's current server list
      // (the recorded one may be dead — e.g. a decommissioned relay/host).
      const sources = [...new Set([...(entry.servers ?? []), ...servers])];
      await serveDecryptedBlob(
        res,
        sources,
        sha,
        entry.encryption,
        entry.type ?? "application/octet-stream",
        req.headers.range,
      );
      return;
    }

    if (url.pathname === "/logout") {
      // NIP-46 courtesy: tell the bunker the session is ending (it may ignore it).
      await session?.signer?.logout().catch(() => {});
      session = null;
      clearPrivateCache();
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
  console.log(`bloom → http://127.0.0.1:${PORT}`);
});

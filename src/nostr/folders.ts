// Folders are NIP-51 lists (kind 30000) with d="bloom-folder:<encoded path>";
// member blob hashes live in `x` tags, per-file names in ["bloom","file",sha,json]
// hints, the folder name in a `name` tag, visibility in ["bloom","visibility",..].
// Ported from Bloom's folderList (Bloom-proprietary semantics on a generic PRE kind).
import type { Event } from "nostr-tools";
import { pool, withTimeout } from "./pool.ts";
import { publishEvent } from "./publish.ts";
import type { SignEvent } from "./signer.ts";

export const FOLDER_KIND = 30000;
const FOLDER_PREFIX = "bloom-folder:";
const ROOT_ID = `${FOLDER_PREFIX}__root__`;

// Folder addresses (30000:pk:d) deleted this session — applied immediately so the
// UI reflects a delete before the NIP-09 event has propagated to every relay.
const locallyDeleted = new Set<string>();

export type FolderFile = { sha: string; name?: string };
export type Folder = {
  path: string; // "" for the root folder
  identifier: string; // the raw d-tag, e.g. "bloom-folder:Music"
  name: string;
  shas: string[];
  files: FolderFile[];
  visibility: "public" | "private";
};

const safeDecode = (s: string): string => {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
};

const deriveName = (path: string): string => {
  if (!path) return "Home";
  const segments = path.split("/").filter(Boolean);
  return segments[segments.length - 1] ?? "Home";
};

export function parseFolder(event: Event): Folder | null {
  const id = event.tags.find(t => t[0] === "d")?.[1];
  if (!id || !id.startsWith(FOLDER_PREFIX)) return null;
  const path = id === ROOT_ID ? "" : safeDecode(id.slice(FOLDER_PREFIX.length));
  const nameTag = event.tags.find(t => t[0] === "name")?.[1];
  const name =
    (typeof nameTag === "string" && nameTag.trim()) || event.content.trim() || deriveName(path);
  const shas = event.tags
    .filter(t => t[0] === "x" && typeof t[1] === "string" && t[1].length > 0)
    .map(t => (t[1] as string).toLowerCase());
  const files: FolderFile[] = [];
  for (const t of event.tags) {
    if (t[0] !== "bloom" || t[1] !== "file" || typeof t[2] !== "string") continue;
    const sha = t[2].toLowerCase();
    let fileName: string | undefined;
    if (typeof t[3] === "string") {
      try {
        const payload = JSON.parse(t[3]) as { name?: unknown };
        if (typeof payload.name === "string" && payload.name.trim()) fileName = payload.name.trim();
      } catch {
        /* ignore malformed hint */
      }
    }
    files.push({ sha, name: fileName });
  }
  const vis = event.tags.find(t => t[0] === "bloom" && t[1] === "visibility")?.[2];
  const visibility = typeof vis === "string" && vis.toLowerCase() === "public" ? "public" : "private";
  return { path, identifier: id, name, shas, files, visibility };
}

/** Delete a folder via a NIP-09 deletion of its addressable (kind:pubkey:d). */
export async function deleteFolder(
  relays: string[],
  pubkey: string,
  identifier: string,
  signEvent: SignEvent,
): Promise<void> {
  const address = `${FOLDER_KIND}:${pubkey}:${identifier}`;
  await publishEvent(relays, signEvent, {
    kind: 5,
    content: "",
    created_at: Math.floor(Date.now() / 1000),
    tags: [
      ["a", address],
      ["k", String(FOLDER_KIND)],
    ],
  });
  locallyDeleted.add(address);
}

/** Fetch bloom-folder lists for a pubkey, newest per path, with NIP-09 deletions
 * applied (relays don't reliably honor deletions of addressable events, so we do). */
export async function fetchFolders(relays: string[], pubkey: string): Promise<Folder[]> {
  const [events, deletions] = await Promise.all([
    withTimeout(pool.querySync(relays, { kinds: [FOLDER_KIND], authors: [pubkey] }), 7000, "folders"),
    withTimeout(pool.querySync(relays, { kinds: [5], authors: [pubkey] }), 7000, "deletions").catch(
      () => [] as Event[],
    ),
  ]);

  // Latest deletion time per folder address.
  const deletedAt = new Map<string, number>();
  const addrPrefix = `${FOLDER_KIND}:${pubkey}:${FOLDER_PREFIX}`;
  for (const del of deletions) {
    for (const tag of del.tags) {
      if (tag[0] === "a" && typeof tag[1] === "string" && tag[1].startsWith(addrPrefix)) {
        deletedAt.set(tag[1], Math.max(deletedAt.get(tag[1]) ?? 0, del.created_at));
      }
    }
  }

  const newest = new Map<string, Event>();
  for (const ev of events) {
    const id = ev.tags.find(t => t[0] === "d")?.[1];
    if (!id || !id.startsWith(FOLDER_PREFIX)) continue;
    const prev = newest.get(id);
    if (!prev || ev.created_at > prev.created_at) newest.set(id, ev);
  }

  const folders: Folder[] = [];
  for (const ev of newest.values()) {
    const folder = parseFolder(ev);
    if (!folder) continue;
    const address = `${FOLDER_KIND}:${pubkey}:${folder.identifier}`;
    if (locallyDeleted.has(address)) continue;
    const delAt = deletedAt.get(address);
    if (delAt !== undefined && delAt >= ev.created_at) continue;
    folders.push(folder);
  }
  return folders.sort((a, b) => a.path.localeCompare(b.path));
}

/** sha256 → filename, unioned across every folder's file-hints. */
export function buildNameMap(folders: Folder[]): Map<string, string> {
  const map = new Map<string, string>();
  for (const folder of folders) {
    for (const file of folder.files) {
      if (file.name && !map.has(file.sha)) map.set(file.sha, file.name);
    }
  }
  return map;
}

/** Folders that are direct children of `path` ("" = root level). */
export function childFolders(folders: Folder[], path: string): Folder[] {
  const prefix = path === "" ? "" : `${path}/`;
  return folders
    .filter(folder => {
      if (folder.path === path || folder.path === "") return false;
      if (!folder.path.startsWith(prefix)) return false;
      const rest = folder.path.slice(prefix.length);
      return rest.length > 0 && !rest.includes("/");
    })
    .sort((a, b) => a.name.localeCompare(b.name));
}

export function folderAt(folders: Folder[], path: string): Folder | undefined {
  return folders.find(folder => folder.path === path);
}

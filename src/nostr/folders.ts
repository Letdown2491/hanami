// Folders are NIP-51 lists (kind 30000) with d="bloom-folder:<encoded path>";
// member blob hashes live in `x` tags, the name in a `name` tag (or content),
// visibility in a ["bloom","visibility",...] tag. Ported from Bloom's folderList.
// (These are Bloom-proprietary semantics on a generic PRE kind — see MIGRATION §9.)
import type { Event } from "nostr-tools";
import { pool, withTimeout } from "./pool.ts";

export const FOLDER_KIND = 30000;
const FOLDER_PREFIX = "bloom-folder:";
const ROOT_ID = `${FOLDER_PREFIX}__root__`;

export type Folder = {
  path: string; // "" for the root folder
  name: string;
  shas: string[];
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
  if (!path) return "Root";
  const segments = path.split("/").filter(Boolean);
  return segments[segments.length - 1] ?? "Root";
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
  const vis = event.tags.find(t => t[0] === "bloom" && t[1] === "visibility")?.[2];
  const visibility = typeof vis === "string" && vis.toLowerCase() === "public" ? "public" : "private";
  return { path, name, shas, visibility };
}

/** Fetch all bloom-folder lists for a pubkey, newest per path, sorted by path. */
export async function fetchFolders(relays: string[], pubkey: string): Promise<Folder[]> {
  const events = await withTimeout(
    pool.querySync(relays, { kinds: [FOLDER_KIND], authors: [pubkey] }),
    7000,
    "folders",
  );
  // kind 30000 is parameterized-replaceable: keep the newest event per d-tag.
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
    if (folder) folders.push(folder);
  }
  return folders.sort((a, b) => a.path.localeCompare(b.path));
}

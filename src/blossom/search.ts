// A small subset of Bloom's search DSL, filtering blobs the daemon already has.
// Supports: plain text (matches sha / type / url), is:image|audio|video|doc,
// type:<substring>, and negation via not:<term> or -<term>. Space-separated
// tokens are AND-ed. (Names/dates/sizes are a later, fuller port.)
import type { BlobDescriptor } from "./list.ts";

type Predicate = (blob: BlobDescriptor) => boolean;

function matchesCategory(blob: BlobDescriptor, category: string): boolean {
  const type = (blob.type ?? "").toLowerCase();
  switch (category) {
    case "image":
      return type.startsWith("image/");
    case "audio":
      return type.startsWith("audio/");
    case "video":
      return type.startsWith("video/");
    case "doc":
    case "document":
      return type.startsWith("application/") || type.startsWith("text/");
    default:
      return type === category || type.startsWith(`${category}/`);
  }
}

/** Parse a query into a predicate, or null for an empty query. */
export function parseQuery(query: string): Predicate | null {
  const tokens = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (tokens.length === 0) return null;
  const predicates: Predicate[] = [];
  for (const raw of tokens) {
    let token = raw;
    let negate = false;
    if (token.startsWith("not:")) {
      negate = true;
      token = token.slice(4);
    } else if (token.startsWith("-") && token.length > 1) {
      negate = true;
      token = token.slice(1);
    }
    let predicate: Predicate;
    if (token.startsWith("is:")) {
      const category = token.slice(3);
      predicate = blob => matchesCategory(blob, category);
    } else if (token.startsWith("type:")) {
      const needle = token.slice(5);
      predicate = blob => (blob.type ?? "").toLowerCase().includes(needle);
    } else {
      predicate = blob =>
        blob.sha256.includes(token) ||
        (blob.type ?? "").toLowerCase().includes(token) ||
        (blob.url ?? "").toLowerCase().includes(token);
    }
    predicates.push(negate ? blob => !predicate(blob) : predicate);
  }
  return blob => predicates.every(p => p(blob));
}

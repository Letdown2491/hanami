// Minimal HTML templating: `html` escapes interpolations, `raw` marks trusted
// strings. Mirrors Satori's render approach so the pilot seeds the real shape.

const ESCAPE: Record<string, string> = {
  "&": "&amp;",
  "<": "&lt;",
  ">": "&gt;",
  '"': "&quot;",
  "'": "&#39;",
};

const escape = (value: string): string => value.replace(/[&<>"']/g, char => ESCAPE[char]!);

/** A pre-rendered, trusted HTML fragment — inserted verbatim, never escaped. */
export class Html {
  readonly value: string;
  constructor(value: string) {
    this.value = value;
  }
  toString(): string {
    return this.value;
  }
}

export const raw = (value: string): Html => new Html(value);

type Chunk = Html | string | number | boolean | null | undefined | Chunk[];

const render = (chunk: Chunk): string => {
  if (chunk == null || chunk === false || chunk === true) return "";
  if (chunk instanceof Html) return chunk.value;
  if (Array.isArray(chunk)) return chunk.map(render).join("");
  if (typeof chunk === "number") return String(chunk);
  return escape(String(chunk));
};

export function html(strings: TemplateStringsArray, ...values: Chunk[]): Html {
  let out = "";
  strings.forEach((segment, index) => {
    out += segment;
    if (index < values.length) out += render(values[index]);
  });
  return new Html(out);
}

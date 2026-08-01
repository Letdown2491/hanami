// Behavioural smoke test for assets/player.js, run by TestPlayerJSBehaviour.
//
// player.js is the one piece of hanami whose failures no Go test can see: it is
// served as an opaque asset, so a ReferenceError in it compiles, vets, passes the
// whole suite, and ships a completely dead player. That is not hypothetical, it
// happened twice while the player was being built (undeclared queue/index state,
// and a stale storage key after the persistence split). This loads the real file
// under a stub DOM and drives it through the behaviours that matter.
//
// Usage: node player_smoke.mjs <path-to-player.js>

import fs from "fs";

let failures = 0;
const check = (name, cond) => {
  if (!cond) failures++;
  console.log(`${cond ? "ok  " : "FAIL"} ${name}`);
};

const QUEUE = [
  { name: "One.mp3", url: "/blob?sha=aaa" },
  { name: "Two.flac", url: "/app/private-blob?sha=bbb" },
];

// --- stub DOM -------------------------------------------------------------
const el = (cls = "") => ({
  hidden: false,
  disabled: false,
  textContent: "",
  dataset: {},
  max: 0,
  value: 0,
  classList: { toggle() {}, contains: () => false },
  setAttribute() {},
  removeAttribute() {},
  closest: (s) => (s.replace(".", "") === cls ? this : null),
  contains: () => true,
});
const bar = el("player");
bar.dataset = { user: "npub1alice" };
const parts = {};
for (const c of ["pl-name", "pl-toggle", "pl-time", "pl-prev", "pl-next", "pl-seek"]) {
  parts["." + c] = el(c);
}
bar.querySelector = (s) => parts[s] || null;
const queueEl = { textContent: JSON.stringify(QUEUE) };

const handlers = {};
globalThis.document = {
  getElementById: (id) => (id === "player" ? bar : id === "player-queue" ? queueEl : null),
  addEventListener: (t, f) => (handlers[t] = handlers[t] || []).push(f),
};
globalThis.sessionStorage = {
  s: {},
  getItem(k) {
    return this.s[k] ?? null;
  },
  setItem(k, v) {
    this.s[k] = v;
  },
  removeItem(k) {
    delete this.s[k];
  },
};
const played = [];
globalThis.Audio = class {
  constructor() {
    globalThis.__audio = this;
    this.paused = true;
    this.currentTime = 0;
    this.duration = 200;
    this._l = {};
  }
  addEventListener(t, f) {
    (this._l[t] = this._l[t] || []).push(f);
  }
  removeAttribute() {}
  play() {
    this.paused = false;
    played.push(this.src);
    return Promise.resolve();
  }
  pause() {
    this.paused = true;
  }
  fire(t) {
    (this._l[t] || []).forEach((f) => f());
  }
};

// --- load the real module -------------------------------------------------
// A ReferenceError from module scope (the original bug) throws right here.
const src = fs.readFileSync(process.argv[2], "utf8");
await import("data:text/javascript;base64," + Buffer.from(src).toString("base64"));
check("module loads without throwing", true);

const clickPlay = (url, name) => {
  const btn = {
    getAttribute: (a) =>
      ({ "data-play": url, "data-play-name": name, "data-play-sha": "" })[a],
    closest: (s) => (s === "[data-play]" ? btn : null),
  };
  handlers.click.forEach((f) => f({ target: btn, preventDefault() {} }));
};

// --- behaviours -----------------------------------------------------------
clickPlay("/blob?sha=aaa", "One.mp3");
check("clicking Play starts that track", played.at(-1) === "/blob?sha=aaa");
check("the view's queue is adopted", !parts[".pl-prev"].hidden && !parts[".pl-next"].hidden);
check("next is enabled mid-queue", parts[".pl-next"].disabled === false);
check("the track name is shown", parts[".pl-name"].textContent === "One.mp3");

globalThis.__audio.fire("ended");
check("playback advances to the next track", played.at(-1) === "/app/private-blob?sha=bbb");
check("next is disabled on the last track", parts[".pl-next"].disabled === true);

globalThis.__audio.fire("ended");
check("the end of a queue stops, it does not wrap", played.at(-1) === "/app/private-blob?sha=bbb");

// Position and queue are separate keys: the queue is written only when it changes,
// so a long queue is not re-serialised on every timeupdate.
const pos = JSON.parse(sessionStorage.getItem("hanami.player"));
const savedQueue = JSON.parse(sessionStorage.getItem("hanami.player.queue"));
check("position is persisted", pos && pos.index === 1);
check("the queue is persisted under its own key", Array.isArray(savedQueue) && savedQueue.length === 2);
check("position does not carry the queue", pos && pos.queue === undefined);

// Private track NAMES must not survive a sign-out into the next account's session:
// stored state is tagged with the account and dropped when it does not match.
check("stored state is tagged with the account", pos && pos.user === "npub1alice");

process.exit(failures === 0 ? 0 : 1);

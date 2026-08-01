// hanami's audio player.
//
// The <audio> element deliberately lives ONLY here, never in the document. helm's
// boosted navigation resolves to target "body" with an inner swap, so every page
// change replaces document.body's innerHTML wholesale; an in-document <audio>
// would be destroyed and playback would stop on each one. Module state is
// untouched by that, because replacing markup neither re-runs this script nor
// disturbs the JS realm. helm itself relies on the same property for its cache
// and its MutationObserver.
//
// So the audio object is the source of truth and the bar is just a view: the
// server renders it into every page, and we repaint it after each swap. Controls
// are delegated to the document once, never rebound, so it does not matter how
// many times the markup is replaced.
//
// Known limit: a genuine page LOAD (F5, an h-boost="false" form, an H-Refresh
// response) does tear down the JS realm and stops playback. We persist enough to
// sessionStorage to come back paused at the same spot rather than losing it.

const audio = new Audio();
audio.preload = "metadata";

// The track currently loaded: {src, name, sha}. Null means the bar stays hidden.
let track = null;

// The queue this track belongs to, and its position in it. Captured once when
// playback starts and never re-read from the page, so it outlives navigating away
// from the folder it came from. Length < 2 hides the prev/next controls.
let queue = [];
let index = -1;

const KEY = "hanami.player";
// Which account the stored state belongs to. Sign-out cannot clear sessionStorage
// (it is a real navigation to a page that does not load this script), so the state
// is tagged and discarded on restore when a different account is signed in. Track
// names are plaintext, including for encrypted files, so leaving them for the next
// person in the tab would undo what Logout deliberately scrubs server-side.
const who = () => document.getElementById("player")?.dataset.user || "";
const bar = () => document.getElementById("player");
const fmt = (s) => {
  if (!isFinite(s) || s < 0) return "0:00";
  const m = Math.floor(s / 60);
  return m + ":" + String(Math.floor(s % 60)).padStart(2, "0");
};

// repaint reflects audio state into whatever bar markup is currently on the page.
// It must tolerate the bar being absent: a swap can land between frames, and some
// pages (sign-in) have no bar at all.
function repaint() {
  const el = bar();
  if (!el) return;
  el.hidden = !track;
  if (!track) return;
  const set = (sel, fn) => {
    const n = el.querySelector(sel);
    if (n) fn(n);
  };
  set(".pl-name", (n) => {
    if (n.textContent !== track.name) n.textContent = track.name;
  });
  set(".pl-toggle", (n) => {
    n.setAttribute("aria-label", audio.paused ? "Play" : "Pause");
    n.classList.toggle("playing", !audio.paused);
  });
  set(".pl-time", (n) => {
    n.textContent = fmt(audio.currentTime) + " / " + fmt(audio.duration);
  });
  set(".pl-prev", (n) => (n.hidden = queue.length < 2));
  set(".pl-next", (n) => {
    n.hidden = queue.length < 2;
    n.disabled = index >= queue.length - 1;
  });
  set(".pl-seek", (n) => {
    // Do not fight the user while they are dragging the scrubber.
    if (n.dataset.dragging) return;
    n.max = isFinite(audio.duration) && audio.duration > 0 ? audio.duration : 0;
    n.value = audio.currentTime;
  });
}

// The position is written on the clock; the queue only when it actually changes.
// Serialising the queue on every tick meant a synchronous stringify of the whole
// list, which is free for an album and not free for a view of a few thousand tracks.
const QKEY = KEY + ".queue";

function save(queueChanged) {
  if (!track) {
    sessionStorage.removeItem(KEY);
    sessionStorage.removeItem(QKEY);
    return;
  }
  try {
    sessionStorage.setItem(KEY, JSON.stringify({ ...track, t: audio.currentTime, index, user: who() }));
    if (queueChanged) {
      sessionStorage.setItem(QKEY, JSON.stringify(queue));
    }
  } catch {
    // Private-mode quota or a disabled store: resuming is a nicety, not a feature.
  }
}

// restore comes back PAUSED on purpose. Autoplay without a user gesture is
// blocked by every browser, and starting sound on its own after a refresh would
// be hostile even where it is allowed.
function restore() {
  let saved;
  try {
    saved = JSON.parse(sessionStorage.getItem(KEY) || "null");
  } catch {
    return;
  }
  if (!saved || !saved.src) return;
  if ((saved.user || "") !== who()) {
    sessionStorage.removeItem(KEY); // a different account holds this tab now
    return;
  }
  track = { src: saved.src, name: saved.name || "", sha: saved.sha || "" };
  try {
    const q = JSON.parse(sessionStorage.getItem(QKEY) || "[]");
    queue = Array.isArray(q) ? q : [];
  } catch {
    queue = [];
  }
  index = Number.isInteger(saved.index) ? saved.index : -1;
  audio.src = saved.src;
  if (saved.t > 0) {
    // currentTime only sticks once metadata gives the element a duration.
    audio.addEventListener("loadedmetadata", () => (audio.currentTime = saved.t), { once: true });
  }
  repaint();
}

// pageQueue reads the queue the server rendered for the CURRENT view: every audio
// file in it, in display order. It is inert application/json rather than script,
// and it is built before pagination, so a folder with more than one page of tracks
// still queues completely. Collecting the rendered grid instead would stop at
// whatever had lazy-loaded.
function pageQueue() {
  const el = document.getElementById("player-queue");
  if (!el) return [];
  try {
    const q = JSON.parse(el.textContent || "[]");
    return Array.isArray(q) ? q : [];
  } catch {
    return [];
  }
}

// start plays one track and adopts the queue it belongs to. The queue is captured
// HERE, once, into module state, which is why playback keeps working after you
// navigate away from the folder it came from: nothing later re-reads the page.
function startTrack(t) {
  const q = pageQueue();
  const at = q.findIndex((x) => x.url && x.url === t.src);
  if (at >= 0) {
    queue = q;
    index = at;
  } else {
    // A track with no entry in this view's queue plays alone. Reachable when the
    // queue payload is absent, which is any page that is not the library grid.
    queue = [{ name: t.name, url: t.src }];
    index = 0;
  }
  play(t, true); // the queue was just adopted or replaced
}

function playAt(i) {
  if (i < 0 || i >= queue.length) return;
  index = i;
  const q = queue[i];
  play({ src: q.url, name: q.name });
}

const next = () => playAt(index + 1);
const prev = () => {
  // Match every music player: part-way into a track, "previous" restarts it, and
  // only goes back a track when you are near the beginning.
  if (audio.currentTime > 3) {
    audio.currentTime = 0;
    return;
  }
  playAt(index - 1);
};

function play(t, queueChanged) {
  const same = track && track.src === t.src;
  track = t;
  if (!same) {
    audio.src = t.src;
    audio.currentTime = 0;
  }
  audio.play().catch(() => repaint()); // rejected play still needs the bar correct
  media();
  repaint();
  save(queueChanged);
}

// media publishes to the OS: lock screen, media keys, notification controls. Free
// with a detached element, and it makes the player feel native on a phone.
function media() {
  if (!("mediaSession" in navigator) || !track) return;
  navigator.mediaSession.metadata = new MediaMetadata({ title: track.name });
  navigator.mediaSession.setActionHandler("play", () => audio.play());
  navigator.mediaSession.setActionHandler("pause", () => audio.pause());
  navigator.mediaSession.setActionHandler("nexttrack", queue.length > 1 ? next : null);
  navigator.mediaSession.setActionHandler("previoustrack", queue.length > 1 ? prev : null);
}

// One delegated listener for everything, bound once. Rebinding per swap would be
// the obvious approach and the wrong one: the bar markup is replaced constantly.
document.addEventListener("click", (e) => {
  const el0 = e.target.closest("[data-play]");
  if (el0) {
    e.preventDefault();
    startTrack({
      src: el0.getAttribute("data-play"),
      name: el0.getAttribute("data-play-name") || "",
      sha: el0.getAttribute("data-play-sha") || "",
    });
    return;
  }
  const el = bar();
  if (!el || !el.contains(e.target)) return;
  if (e.target.closest(".pl-toggle")) {
    audio.paused ? audio.play() : audio.pause();
  } else if (e.target.closest(".pl-prev")) {
    prev();
  } else if (e.target.closest(".pl-next")) {
    next();
  } else if (e.target.closest(".pl-close")) {
    audio.pause();
    audio.removeAttribute("src");
    track = null;
    queue = [];
    index = -1;
    save(true);
    repaint();
  }
});

// Scrubbing. The dragging flag stops repaint from yanking the thumb back on every
// timeupdate while the pointer is down.
document.addEventListener("input", (e) => {
  const seek = e.target.closest(".pl-seek");
  if (!seek) return;
  seek.dataset.dragging = "1";
  if (isFinite(audio.duration)) audio.currentTime = Number(seek.value);
});
document.addEventListener("change", (e) => {
  const seek = e.target.closest(".pl-seek");
  if (seek) delete seek.dataset.dragging;
});

audio.addEventListener("play", repaint);
audio.addEventListener("pause", () => {
  repaint();
  save();
});
// Auto-advance. On the last track we stop rather than wrap: a folder that silently
// restarts from the top is a surprise, not a feature.
audio.addEventListener("ended", () => {
  if (index >= 0 && index < queue.length - 1) {
    next();
    return;
  }
  repaint();
  save();
});
audio.addEventListener("loadedmetadata", repaint);

// Repaint on the clock, persist less often: timeupdate fires ~4x a second and
// sessionStorage writes are synchronous.
let tick = 0;
audio.addEventListener("timeupdate", () => {
  repaint();
  if (++tick % 20 === 0) save();
});

// helm dispatches h:swapped after every swap, and it bubbles to the document, so
// this covers navigation and any fragment swap that happens to replace the bar.
document.addEventListener("h:swapped", repaint);

restore();

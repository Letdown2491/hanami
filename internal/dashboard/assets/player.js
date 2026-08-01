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

const KEY = "hanami.player";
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
  set(".pl-seek", (n) => {
    // Do not fight the user while they are dragging the scrubber.
    if (n.dataset.dragging) return;
    n.max = isFinite(audio.duration) && audio.duration > 0 ? audio.duration : 0;
    n.value = audio.currentTime;
  });
}

function save() {
  if (!track) {
    sessionStorage.removeItem(KEY);
    return;
  }
  try {
    sessionStorage.setItem(KEY, JSON.stringify({ ...track, t: audio.currentTime }));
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
  track = { src: saved.src, name: saved.name || "", sha: saved.sha || "" };
  audio.src = saved.src;
  if (saved.t > 0) {
    // currentTime only sticks once metadata gives the element a duration.
    audio.addEventListener("loadedmetadata", () => (audio.currentTime = saved.t), { once: true });
  }
  repaint();
}

function play(t) {
  const same = track && track.src === t.src;
  track = t;
  if (!same) {
    audio.src = t.src;
    audio.currentTime = 0;
  }
  audio.play().catch(() => repaint()); // rejected play still needs the bar correct
  media();
  repaint();
}

// media publishes to the OS: lock screen, media keys, notification controls. Free
// with a detached element, and it makes the player feel native on a phone.
function media() {
  if (!("mediaSession" in navigator) || !track) return;
  navigator.mediaSession.metadata = new MediaMetadata({ title: track.name });
  navigator.mediaSession.setActionHandler("play", () => audio.play());
  navigator.mediaSession.setActionHandler("pause", () => audio.pause());
}

// One delegated listener for everything, bound once. Rebinding per swap would be
// the obvious approach and the wrong one: the bar markup is replaced constantly.
document.addEventListener("click", (e) => {
  const start = e.target.closest("[data-play]");
  if (start) {
    e.preventDefault();
    play({
      src: start.getAttribute("data-play"),
      name: start.getAttribute("data-play-name") || "",
      sha: start.getAttribute("data-play-sha") || "",
    });
    return;
  }
  const el = bar();
  if (!el || !el.contains(e.target)) return;
  if (e.target.closest(".pl-toggle")) {
    audio.paused ? audio.play() : audio.pause();
  } else if (e.target.closest(".pl-close")) {
    audio.pause();
    audio.removeAttribute("src");
    track = null;
    save();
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
audio.addEventListener("ended", () => {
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

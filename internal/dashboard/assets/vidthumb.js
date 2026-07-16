// Video poster capture. hanami can't decode video server-side (that would need
// ffmpeg/CGo, breaking the pure-Go static binary), but the browser already
// decodes it to play. So for each poster-less video tile (marked data-vidcap by
// the server), grab one frame off a hidden <video>, and POST the JPEG to
// /thumb-put, which caches it like an image thumbnail. From then on the grid
// serves the cached poster with no video download. A nicety: with JS off, tiles
// just keep their glyph. Nothing here is ever sent to a Blossom server.
(function () {
  if (!window.HTMLCanvasElement || !document.querySelectorAll) return;

  var MAX = 256;          // longest edge of the captured frame, px
  var SEEK_FRAC = 0.1;    // grab a frame at 10% in, capped at 1s (skip black intros)
  var CONCURRENCY = 2;    // hidden videos decoding at once (each pulls a byte range)

  function thumbURL(sha, priv) {
    return '/thumb?sha=' + encodeURIComponent(sha) + (priv ? '&p=1' : '');
  }

  // Replace a capture-marked placeholder with its now-cached poster image.
  function swap(el, sha, priv) {
    var isList = el.classList.contains('ic'); // list view uses a small icon
    var img = document.createElement('img');
    img.src = thumbURL(sha, priv);
    img.loading = 'lazy';
    img.alt = '';
    if (isList) img.className = 'ic-thumb';
    var parent = el.parentNode;
    if (!parent) return;
    parent.replaceChild(img, el);
    if (!isList) {
      // Match the server-rendered poster: a play badge so it reads as a video.
      var badge = document.createElement('span');
      badge.className = 'vbadge';
      parent.appendChild(badge);
    }
  }

  function capture(el, done) {
    var src = el.getAttribute('data-vidcap');
    var sha = el.getAttribute('data-sha');
    var priv = el.getAttribute('data-vp') === '1';
    if (!src || !sha) { done(); return; }

    var v = document.createElement('video');
    v.muted = true;
    v.preload = 'metadata';
    v.playsInline = true;
    // Offscreen but attached: some engines only decode a frame for an in-document
    // element. Kept tiny and invisible, removed on cleanup.
    v.style.cssText = 'position:fixed;left:-9999px;top:0;width:1px;height:1px;opacity:0;pointer-events:none';

    var settled = false;
    var guard = setTimeout(finish, 20000); // never let a stuck video pin a slot
    function finish() {
      if (settled) return;
      settled = true;
      clearTimeout(guard);
      try { v.removeAttribute('src'); v.load(); } catch (e) {}
      if (v.parentNode) v.parentNode.removeChild(v);
      done();
    }

    v.addEventListener('error', finish);
    v.addEventListener('loadedmetadata', function () {
      var d = v.duration;
      var t = (isFinite(d) && d > 0) ? Math.min(1, d * SEEK_FRAC) : 0;
      try { v.currentTime = t; } catch (e) { finish(); }
    });
    v.addEventListener('seeked', function () {
      if (settled) return;
      var w = v.videoWidth, h = v.videoHeight;
      if (!w || !h) { finish(); return; }
      var scale = Math.min(1, MAX / Math.max(w, h));
      var cw = Math.max(1, Math.round(w * scale));
      var ch = Math.max(1, Math.round(h * scale));
      var c = document.createElement('canvas');
      c.width = cw;
      c.height = ch;
      try {
        c.getContext('2d').drawImage(v, 0, 0, cw, ch);
      } catch (e) { finish(); return; } // tainted canvas etc. (shouldn't happen: same-origin)
      c.toBlob(function (blob) {
        if (!blob) { finish(); return; }
        fetch('/thumb-put?sha=' + encodeURIComponent(sha) + (priv ? '&p=1' : ''), {
          method: 'POST',
          body: blob,
          headers: { 'content-type': 'image/jpeg' }
        }).then(function (res) {
          if (res && (res.ok || res.status === 204)) swap(el, sha, priv);
        }).catch(function () {}).then(finish);
      }, 'image/jpeg', 0.8);
    });

    document.body.appendChild(v);
    v.src = src;
    v.load();
  }

  var active = 0;
  var queue = [];
  function pump() {
    while (active < CONCURRENCY && queue.length) {
      var el = queue.shift();
      if (!el.isConnected || el.__vidcap) continue;
      el.__vidcap = true; // one attempt per tile, success or fail (no retry loop)
      active++;
      capture(el, function () { active--; pump(); });
    }
  }
  function scan() {
    var els = document.querySelectorAll('[data-vidcap]');
    for (var i = 0; i < els.length; i++) {
      if (!els[i].__vidcap) queue.push(els[i]);
    }
    pump();
  }

  // Initial pass, then re-scan when helm swaps in new tiles (view toggle,
  // infinite scroll, OOB grid refresh). Debounced; already-tried tiles are
  // skipped via the __vidcap flag.
  var timer = null;
  function rescan() {
    if (timer) return;
    timer = setTimeout(function () { timer = null; scan(); }, 250);
  }
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', scan);
  } else {
    scan();
  }
  if (window.MutationObserver) {
    new MutationObserver(rescan).observe(document.body, { childList: true, subtree: true });
  }
})();

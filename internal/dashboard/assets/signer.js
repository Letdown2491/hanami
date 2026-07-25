// NIP-07 browser-signer loop. When the session signs via the browser extension
// (the server marks the page with <meta name="hanami-browser-signer">), this
// long-polls the daemon for signing/NIP-44 jobs, performs them with window.nostr,
// and posts the result back, making the extension a signer the daemon can call,
// so every action works like it does with a bunker. No-op for bunker sessions.
//
// Robustness contract (the daemon's browsersign hub depends on it):
//  - Jobs are handled CONCURRENTLY with polling: the loop hands a job to an async
//    handler and immediately re-polls, so a slow sign (an extension approval
//    prompt) never stops the poll heartbeat the hub uses to know we're alive.
//  - Results post with keepalive (and one retry), so a result computed just
//    before a navigation still lands.
//  - On pagehide, any still-unanswered job is failed fast via sendBeacon, so the
//    daemon retries against the next page's loop instead of waiting out its
//    45s job timeout.
//  - window.nostr may be injected late by the extension; wait briefly for it.
(function () {
  var meta = document.querySelector('meta[name="hanami-browser-signer"]');
  if (!meta) return;

  function sleep(ms) {
    return new Promise(function (r) { setTimeout(r, ms); });
  }

  var pending = {}; // job id -> true, handed to this page and not yet answered

  async function perform(req) {
    try {
      if (req.kind === 'sign') {
        return { id: req.id, event: await window.nostr.signEvent(req.event) };
      }
      if (req.kind === 'nip44_encrypt') {
        return { id: req.id, text: await window.nostr.nip44.encrypt(req.peer, req.text) };
      }
      if (req.kind === 'nip44_decrypt') {
        return { id: req.id, text: await window.nostr.nip44.decrypt(req.peer, req.text) };
      }
      return { id: req.id, error: 'unknown request kind' };
    } catch (e) {
      return { id: req.id, error: String((e && e.message) || e) };
    }
  }

  async function handle(req) {
    var out = await perform(req);
    for (var i = 0; i < 2; i++) { // one retry: a network blip must not strand the result
      try {
        var res = await fetch('/app/sign-result', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(out),
          keepalive: true, // deliver even if the page is unloading
        });
        if (res.ok) break;
      } catch (e) {}
      await sleep(500);
    }
    delete pending[req.id];
  }

  async function loop() {
    // The extension may inject window.nostr after this script runs; wait briefly
    // rather than giving up on the whole page lifetime.
    for (var i = 0; i < 20 && !window.nostr; i++) await sleep(300);
    if (!window.nostr) return;
    for (;;) {
      try {
        var res = await fetch('/app/sign-poll', { headers: { Accept: 'application/json' } });
        if (res.status === 204) continue;          // long-poll timeout → re-poll
        if (res.status === 403) { await sleep(3000); continue; } // signed out
        if (!res.ok) { await sleep(2000); continue; }
        var req = await res.json();
        pending[req.id] = true;
        handle(req); // deliberately not awaited: keep polling while the extension works
      } catch (e) {
        await sleep(2000);
      }
    }
  }

  // A page navigating away with jobs still in flight fails them fast so the
  // daemon's callers retry immediately (against the next page's loop) instead of
  // stalling until the job timeout. A late duplicate from the keepalive post is
  // harmless: the hub takes the first result and drops the rest.
  addEventListener('pagehide', function () {
    if (!navigator.sendBeacon) return;
    for (var id in pending) {
      var body = JSON.stringify({ id: id, error: 'page navigated during signing' });
      navigator.sendBeacon('/app/sign-result', new Blob([body], { type: 'application/json' }));
    }
  });

  loop();
})();

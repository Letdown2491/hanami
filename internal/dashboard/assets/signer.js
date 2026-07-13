// NIP-07 browser-signer loop. When the session signs via the browser extension
// (the server marks the page with <meta name="hanami-browser-signer">), this
// long-polls the daemon for signing/NIP-44 jobs, performs them with window.nostr,
// and posts the result back — making the extension a signer the daemon can call,
// so every action works like it does with a bunker. No-op for bunker sessions.
(function () {
  var meta = document.querySelector('meta[name="hanami-browser-signer"]');
  if (!meta || !window.nostr) return;

  function sleep(ms) {
    return new Promise(function (r) { setTimeout(r, ms); });
  }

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

  async function loop() {
    for (;;) {
      try {
        var res = await fetch('/app/sign-poll', { headers: { Accept: 'application/json' } });
        if (res.status === 204) continue;          // long-poll timeout → re-poll
        if (res.status === 403) { await sleep(3000); continue; } // signed out
        if (!res.ok) { await sleep(2000); continue; }
        var out = await perform(await res.json());
        await fetch('/app/sign-result', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(out),
        });
      } catch (e) {
        await sleep(2000);
      }
    }
  }
  loop();
})();

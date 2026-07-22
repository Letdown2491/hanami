// Progressive enhancement via delegated listeners, so the Content-Security-Policy
// can forbid inline script entirely (no `on*=` attributes anywhere). Everything
// here is a nicety, the app works without it.
(function () {
  // Select-all when focusing a read-only field (a copy affordance for the
  // Direct URL / Blossom link / npub inputs). focus doesn't bubble → capture.
  document.addEventListener(
    'focus',
    function (e) {
      var t = e.target;
      if (t && t.matches && t.matches('input[readonly]')) t.select();
    },
    true
  );

  // Bunker sign-in: the NIP-46 handshake can take several seconds while you
  // approve it in your signer app. Give immediate feedback on submit (the page
  // then navigates on the plain POST). Without JS this just navigates silently.
  document.addEventListener('submit', function (e) {
    var f = e.target;
    if (!f || !f.matches || !f.matches('form.bunker')) return;
    var btn = f.querySelector('button');
    if (btn) {
      btn.disabled = true;
      btn.textContent = 'Connecting…';
    }
    var status = document.querySelector('.bunker-status');
    if (status) status.hidden = false;
  });

  // Copy-to-clipboard buttons: <button data-copy="#target"> copies the target
  // input's value (or text), with brief "Copied" feedback. Falls back to
  // select+execCommand where the async clipboard API isn't available (plain HTTP).
  document.addEventListener('click', function (e) {
    var btn = e.target.closest && e.target.closest('[data-copy]');
    if (!btn) return;
    e.preventDefault();
    var el = document.querySelector(btn.getAttribute('data-copy'));
    if (!el) return;
    var text = el.value != null ? el.value : el.textContent;
    var flash = function () {
      var prev = btn.textContent;
      btn.textContent = 'Copied';
      setTimeout(function () { btn.textContent = prev; }, 1400);
    };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(flash, function () {});
    } else if (el.select) {
      el.select();
      try { document.execCommand('copy'); flash(); } catch (err) {}
    }
  });

  // Mobile nav drawer: tapping a link inside the drawer closes it (the checkbox
  // that drives the slide-in). Delegated so it survives sidebar re-renders.
  document.addEventListener('click', function (e) {
    if (e.target.closest && e.target.closest('.sidebar a')) {
      var t = document.getElementById('nav-open');
      if (t) t.checked = false;
    }
  });

  // Sidebar section fold/unfold. Delegated on document so it survives the
  // sidebar being re-rendered on navigation. The class toggle is instant; we
  // mirror the collapsed set into the (non-HttpOnly) hanami_sb cookie so the
  // server reapplies the same fold on the next render.
  document.addEventListener('click', function (e) {
    var t = e.target.closest && e.target.closest('.sb-toggle');
    if (!t) return;
    e.preventDefault();
    var g = t.closest('.sb-grp');
    if (!g) return;
    g.classList.toggle('collapsed');
    var keys = [];
    document.querySelectorAll('.sb-grp.collapsed').forEach(function (x) {
      var k = x.getAttribute('data-sec');
      if (k) keys.push(k);
    });
    document.cookie =
      'hanami_sb=' + keys.join(',') + ';path=/;max-age=31536000;samesite=lax';
  });

  // Error toast: helm swaps any >=400 response body into the [h-error] region.
  // Reveal it, then auto-dismiss after a few seconds; click to dismiss now. Without
  // JS the message still lands in the region (styled visible via :not(:empty)).
  (function () {
    var host = document.querySelector('[h-error]');
    if (!host || !window.MutationObserver) return;
    var timer;
    var clear = function () { host.textContent = ''; };
    var arm = function () {
      if (!host.textContent.trim()) return; // visibility is CSS-driven by :not(:empty)
      clearTimeout(timer);
      timer = setTimeout(clear, 6000);
    };
    new MutationObserver(arm).observe(host, { childList: true, characterData: true, subtree: true });
    host.addEventListener('click', clear);
    arm(); // a server-rendered success flash is present on load, not via a mutation
  })();

  // Modal accessibility (DB3): when a dialog is swapped into #modal, move focus into
  // it, trap Tab within it, close on Escape, and restore focus to the opener on close.
  // Progressive: without JS the modal still works by mouse, just without focus mgmt.
  (function () {
    var modal = document.getElementById('modal');
    if (!modal || !window.MutationObserver) return;
    var opener = null, nameSeq = 0;
    var SEL = 'a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])';
    var dialog = function () { return modal.querySelector('[role="dialog"]'); };
    var visible = function (d) {
      return [].slice.call(d.querySelectorAll(SEL)).filter(function (el) { return el.offsetParent !== null; });
    };
    // Give a dialog an accessible name from its title if it lacks one, so a screen
    // reader announces the modal's title instead of a bare "dialog".
    var nameDialog = function (d) {
      if (d.getAttribute('aria-label') || d.getAttribute('aria-labelledby')) return;
      var t = d.querySelector('.modal-title, h1, h2, h3');
      if (!t) return;
      if (!t.id) t.id = 'mtitle-' + ++nameSeq;
      d.setAttribute('aria-labelledby', t.id);
    };
    var active = false;
    var focusInto = function (d) {
      var target = d.querySelector('[autofocus]');
      if (!target) { d.setAttribute('tabindex', '-1'); target = d; }
      try { target.focus({ preventScroll: true }); } catch (err) {}
    };
    new MutationObserver(function () {
      var d = dialog();
      if (d) {
        nameDialog(d);
        if (!active) {
          // a modal just opened: remember the opener, move focus in (once).
          active = true;
          opener = document.activeElement;
          focusInto(d);
        } else if (document.activeElement === document.body) {
          // an in-place re-render (e.g. a running modal's 2s progress poll) dropped
          // focus to <body>; put it back on the dialog so the trap still works, but
          // don't yank a control the user is on or scroll the sheet (preventScroll).
          focusInto(d);
        }
      } else if (active) {
        active = false;
        if (opener) { try { opener.focus(); } catch (err) {} opener = null; }
      }
    }).observe(modal, { childList: true });
    document.addEventListener('keydown', function (e) {
      var d = dialog();
      if (!d) return;
      if (e.key === 'Escape') {
        var x = d.querySelector('.modal-x') || modal.querySelector('.modal-backdrop');
        if (x) { e.preventDefault(); x.click(); }
      } else if (e.key === 'Tab') {
        var f = visible(d);
        if (!f.length) return;
        var first = f[0], last = f[f.length - 1];
        if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
        else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
      }
    });
  })();

  document.addEventListener('change', function (e) {
    var t = e.target;
    if (!t || !t.matches) return;
    // Upload dialog: mirror the chosen file's name into the Name field + label.
    if (t.matches('input[type=file][name=file]')) {
      var n = t.files[0] && t.files[0].name;
      if (n) {
        var f = document.getElementById('up-name');
        if (f && !f.value) f.value = n;
        var fn = t.form && t.form.querySelector('.up-fname');
        if (fn) fn.textContent = n;
      }
    } else if (t.matches('select[data-autosubmit]') && t.form) {
      // A select that applies immediately (e.g. the redundancy target).
      t.form.submit();
    }
  });
})();

// Progressive enhancement via delegated listeners, so the Content-Security-Policy
// can forbid inline script entirely (no `on*=` attributes anywhere). Everything
// here is a nicety — the app works without it.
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

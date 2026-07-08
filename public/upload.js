// Upload island: POSTs the selected file's raw bytes to the daemon with a live
// progress bar (XHR upload events), shows the per-server result, and refreshes
// the library so the new blob appears.
(function () {
  var form = document.getElementById("upload-form");
  if (!form) return;
  var input = form.querySelector('input[type="file"]');
  var result = document.getElementById("upload-result");
  var setResult = function (html) {
    if (result) result.innerHTML = html;
  };
  form.addEventListener("submit", function (e) {
    e.preventDefault();
    var file = input && input.files && input.files[0];
    if (!file) return;
    var xhr = new XMLHttpRequest();
    var qs =
      "?name=" + encodeURIComponent(file.name) + "&type=" + encodeURIComponent(file.type || "");
    xhr.open("POST", "/upload" + qs);
    xhr.setRequestHeader("content-type", file.type || "application/octet-stream");
    xhr.upload.onprogress = function (ev) {
      if (!ev.lengthComputable) return;
      var pct = Math.round((ev.loaded / ev.total) * 100);
      setResult(
        '<div class="up-bar"><div class="up-bar-fill" style="width:' + pct + '%"></div></div>' +
          '<p class="up-status">Uploading ' + file.name + " — " + pct + "%</p>",
      );
    };
    xhr.onload = function () {
      setResult(xhr.responseText);
      form.reset();
      // If at least one server stored it, refresh the library to show it.
      if (xhr.responseText.indexOf('class="ok"') !== -1) {
        setTimeout(function () {
          location.reload();
        }, 1200);
      }
    };
    xhr.onerror = function () {
      setResult('<p class="up-error">Upload failed (network error).</p>');
    };
    xhr.send(file);
  });
})();

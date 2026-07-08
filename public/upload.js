// Upload island: POSTs the selected file's raw bytes to the daemon and swaps the
// per-server result into #upload-result. The one bit of app JS the daemon ships
// (uploading with feedback is the thing plain hypermedia can't express).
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
    setResult('<p class="up-status">Uploading ' + file.name + " …</p>");
    var qs =
      "?name=" + encodeURIComponent(file.name) + "&type=" + encodeURIComponent(file.type || "");
    fetch("/upload" + qs, {
      method: "POST",
      headers: { "content-type": file.type || "application/octet-stream" },
      body: file,
    })
      .then(function (res) {
        return res.text();
      })
      .then(function (html) {
        setResult(html);
        form.reset();
      })
      .catch(function (err) {
        setResult('<p class="up-error">Upload failed: ' + (err && err.message ? err.message : err) + "</p>");
      });
  });
})();

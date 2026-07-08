// Close the lightbox overlay on Escape or a click on the backdrop.
(function () {
  var box = function () {
    return document.getElementById("lightbox");
  };
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape") {
      var el = box();
      if (el) el.innerHTML = "";
    }
  });
  document.addEventListener("click", function (e) {
    var el = box();
    if (el && e.target === el) el.innerHTML = "";
  });
})();

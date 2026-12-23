// share.js sends a page or a score to a friend: through the phone's own share
// sheet, or by copying it elsewhere.

(function () {
  "use strict";

  // cinatlasShare shares data, in the form navigator.share takes, or copies
  // copy and says so on the button.
  window.cinatlasShare = function (button, data, copy) {
    var touch = window.matchMedia && window.matchMedia("(pointer: coarse)").matches;
    if (touch && navigator.share) {
      navigator.share(data).catch(function () {});
      return;
    }
    var said = function (line) {
      button.textContent = line;
      setTimeout(function () { button.textContent = "Share"; }, 2000);
    };
    if (!navigator.clipboard) {
      said("Copying is off here");
      return;
    }
    navigator.clipboard.writeText(copy).then(
      function () { said("Copied"); }, function () { said("Copying is off here"); });
  };

  // The buttons need this script, so they stay hidden until it runs.
  document.querySelectorAll("[data-share]").forEach(function (button) {
    var url = button.getAttribute("data-share") || location.href;
    button.hidden = false;
    button.setAttribute("aria-live", "polite");
    button.addEventListener("click", function () {
      window.cinatlasShare(button, { title: button.getAttribute("data-title"), url: url }, url);
    });
  });
})();

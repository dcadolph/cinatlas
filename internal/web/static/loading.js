// loading.js draws a thin gold bar across the top of the page while a
// navigation is under way. A place or a person the cache has not seen can take
// several seconds to build, and without a sign of life the page looks frozen.
// The bar waits a moment before showing so fast pages never flash it, and it
// clears when the browser restores a page from its back-forward cache.
(function () {
  "use strict";

  var DELAY_MS = 150;
  var timer = null;
  var bar = null;

  function addStyle() {
    var style = document.createElement("style");
    style.textContent =
      ".nav-loading{position:fixed;top:0;left:0;width:100%;height:3px;z-index:10000;" +
      "pointer-events:none;background:linear-gradient(90deg,transparent,#e8b13c,#f3c95c,transparent);" +
      "background-size:40% 100%;background-repeat:no-repeat;animation:nav-loading 1.1s ease-in-out infinite}" +
      "@keyframes nav-loading{from{background-position:-40% 0}to{background-position:140% 0}}" +
      "@media (prefers-reduced-motion:reduce){.nav-loading{animation:none;background:#e8b13c;opacity:.7}}";
    document.head.appendChild(style);
  }

  function start() {
    if (timer || bar) {
      return;
    }
    timer = setTimeout(function () {
      timer = null;
      bar = document.createElement("div");
      bar.className = "nav-loading";
      bar.setAttribute("role", "progressbar");
      bar.setAttribute("aria-label", "Loading");
      document.body.appendChild(bar);
    }, DELAY_MS);
  }

  function stop() {
    if (timer) {
      clearTimeout(timer);
      timer = null;
    }
    if (bar) {
      bar.remove();
      bar = null;
    }
  }

  // leavesPage reports whether following the link loads a different page on
  // this site in the same tab.
  function leavesPage(a, event) {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
      return false;
    }
    if ((a.target && a.target !== "_self") || a.hasAttribute("download")) {
      return false;
    }
    var url = new URL(a.href, location.href);
    if (url.origin !== location.origin) {
      return false;
    }
    return url.pathname !== location.pathname || url.search !== location.search;
  }

  addStyle();
  // Listening on the document runs after any page script, so a link or form
  // that a script handles itself has already called preventDefault.
  document.addEventListener("click", function (event) {
    if (event.defaultPrevented || !event.target.closest) {
      return;
    }
    var a = event.target.closest("a[href]");
    if (a && leavesPage(a, event)) {
      start();
    }
  });
  document.addEventListener("submit", function (event) {
    if (!event.defaultPrevented && !event.target.target) {
      start();
    }
  });
  window.addEventListener("pageshow", stop);
})();

// nav.js marks the site menu item for the page being viewed, so a viewer can
// see where they are. Search results count as Search, since the one box
// answers them.
(function () {
  "use strict";

  var path = location.pathname === "/search" ? "/" : location.pathname;
  document.querySelectorAll(".site-nav a, .nav-explore a").forEach(function (a) {
    if (a.getAttribute("href").split("#")[0] === path) {
      a.setAttribute("aria-current", "page");
    }
  });
})();

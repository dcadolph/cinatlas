// Clear button for the search box: wipes the whole query in one click and keeps
// focus in the field. The button hides while the field is empty. The site
// menu's Search link puts the cursor in the box.
(function () {
  "use strict";
  var input = document.getElementById("search-input");
  var clear = document.getElementById("search-clear");
  if (!input || !clear) {
    return;
  }
  function sync() {
    clear.hidden = input.value.length === 0;
  }
  input.addEventListener("input", sync);
  clear.addEventListener("click", function () {
    input.value = "";
    sync();
    input.focus();
  });
  sync();

  function atBox() {
    return location.pathname === "/" && location.hash === "#search-input";
  }
  if (atBox()) {
    input.focus();
  }
  document.querySelectorAll('a[href="/#search-input"]').forEach(function (link) {
    link.addEventListener("click", function (e) {
      if (location.pathname !== "/" || e.metaKey || e.ctrlKey || e.shiftKey) {
        return;
      }
      e.preventDefault();
      var menu = link.closest("details");
      if (menu) {
        menu.open = false;
      }
      input.focus();
      input.select();
    });
  });
})();

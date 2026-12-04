// watch.js runs the where-to-watch section of a movie page. It tags the
// streaming services the viewer already pays for and switches the country the
// availability is shown for, fetching just the panel so nothing else reloads.
// Services match provider names by the shared rule in prefs.js.

(function () {
  "use strict";

  var prefs = window.cinatlasPrefs;
  var root = document.querySelector("[data-watch]");
  if (!root || !prefs) {
    return;
  }
  var input = root.querySelector("#my-services");
  var panel = root.querySelector("[data-watch-panel]");
  var select = root.querySelector("#watch-region");
  var movie = root.getAttribute("data-movie");
  var media = root.getAttribute("data-media") || "";
  var shown = root.getAttribute("data-region") || "";
  var pending = 0;

  // parse splits the raw input into lowercased, non-empty service tokens.
  function parse(raw) {
    return (raw || "")
      .split(",")
      .map(function (s) { return s.trim().toLowerCase(); })
      .filter(function (s) { return s.length > 0; });
  }

  // tag marks each provider owned when any named service matches it.
  function tag() {
    var tokens = parse(input.value);
    panel.querySelectorAll(".provider").forEach(function (el) {
      var name = el.getAttribute("data-provider") || "";
      var owned = tokens.some(function (t) { return prefs.matches(name, t); });
      el.classList.toggle("owned", owned);
    });
  }

  // offered reports whether the country picker lists the code.
  function offered(code) {
    return !!select && Array.prototype.some.call(select.options, function (o) {
      return o.value === code;
    });
  }

  // show fetches the panel for the country and swaps it in. A slower answer
  // to an earlier pick never overwrites a later one.
  function show(code) {
    if (!movie || !code) {
      return;
    }
    var ticket = ++pending;
    if (code === shown) {
      root.classList.remove("watch-loading");
      return;
    }
    root.classList.add("watch-loading");
    var url = "/watch/panel?id=" + encodeURIComponent(movie) + "&region=" + encodeURIComponent(code) +
      (media ? "&media=" + encodeURIComponent(media) : "");
    fetch(url)
      .then(function (resp) {
        if (!resp.ok) {
          throw new Error("status " + resp.status);
        }
        return resp.text();
      })
      .then(function (html) {
        if (ticket !== pending) {
          return;
        }
        panel.innerHTML = html;
        shown = code;
        root.setAttribute("data-region", code);
        tag();
      })
      .catch(function () {
        if (ticket !== pending) {
          return;
        }
        if (select) {
          select.value = shown;
        }
        root.classList.add("watch-failed");
        window.setTimeout(function () { root.classList.remove("watch-failed"); }, 4000);
      })
      .then(function () {
        if (ticket === pending) {
          root.classList.remove("watch-loading");
        }
      });
  }

  input.value = prefs.rawServices();
  tag();
  input.addEventListener("input", function () {
    prefs.setServices(input.value);
    tag();
  });

  if (select) {
    select.addEventListener("change", function () {
      prefs.setRegion(select.value);
      show(select.value);
    });
    var wanted = prefs.region();
    if (wanted && offered(wanted) && wanted !== shown) {
      select.value = wanted;
      show(wanted);
    }
  }
})();

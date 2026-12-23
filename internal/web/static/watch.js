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

  // maxShown is how many services the row shows. The server hides the rest.
  var maxShown = 6;

  // tag marks each provider owned when any named service matches it, and
  // brings the owned ones to the front of the row.
  function tag() {
    var tokens = parse(input.value);
    panel.querySelectorAll(".provider").forEach(function (el) {
      var name = el.getAttribute("data-provider") || "";
      var owned = tokens.some(function (t) { return prefs.matches(name, t); });
      el.classList.toggle("owned", owned);
    });
    var items = Array.prototype.slice.call(panel.querySelectorAll(".providers > li"));
    items.forEach(function (li, i) {
      if (!li.hasAttribute("data-at")) {
        li.setAttribute("data-at", i);
      }
    });
    items.sort(function (a, b) {
      var mine = !!b.querySelector(".owned") - !!a.querySelector(".owned");
      return mine || a.getAttribute("data-at") - b.getAttribute("data-at");
    }).forEach(function (li, i) {
      li.hidden = i >= maxShown;
      li.parentNode.appendChild(li);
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

  // searchSites maps services to the address of their own search page, which
  // takes the title as a query. Each address was checked to be a real search
  // route rather than a page that answers any address. A service sold through
  // another's channel, such as an Amazon channel, is left out, because the
  // viewer reaches it through that other store.
  var searchSites = [
    ["netflix", function (q) { return "https://www.netflix.com/search?q=" + q; }],
    ["apple tv", function (q) { return "https://tv.apple.com/search?term=" + q; }],
    ["youtube", function (q) { return "https://www.youtube.com/results?search_query=" + q; }],
    ["google play", function (q) { return "https://play.google.com/store/search?c=movies&q=" + q; }],
    ["amazon", function (q) { return "https://www.primevideo.com/search?phrase=" + q; }],
    ["prime video", function (q) { return "https://www.primevideo.com/search?phrase=" + q; }],
    ["paramount plus", function (q) { return "https://www.paramountplus.com/search/?q=" + q; }],
    ["mgm plus", function (q) { return "https://www.mgmplus.com/search?q=" + q; }],
    ["tubi", function (q) { return "https://tubitv.com/search/" + q; }],
    ["hoopla", function (q) { return "https://www.hoopladigital.com/search?type=direct&q=" + q; }],
    ["fandango", function (q) { return "https://athome.fandango.com/content/browse/search?searchString=" + q; }]
  ];

  // searchURL returns the service's own search page for the title, or "" when
  // the service has none cinatlas trusts.
  function searchURL(provider, title) {
    if (!title || /channel/i.test(provider)) {
      return "";
    }
    for (var i = 0; i < searchSites.length; i++) {
      if (prefs.matches(provider, searchSites[i][0])) {
        return searchSites[i][1](encodeURIComponent(title));
      }
    }
    return "";
  }

  // A service tile goes straight to that service's own search page for the
  // title. A service with no trusted search page goes to the page listing
  // every way to watch it.
  panel.addEventListener("click", function (e) {
    var tile = e.target.closest(".provider");
    if (!tile) {
      return;
    }
    var to = searchURL(tile.getAttribute("data-provider") || "", root.getAttribute("data-title") || "");
    if (!to) {
      var every = panel.querySelector(".watch-more a");
      to = every ? every.href : "";
    }
    if (to) {
      window.open(to, "_blank", "noopener");
    }
  });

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

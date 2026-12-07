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
        closeMenu(false);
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
    ["hoopla", function (q) { return "https://www.hoopladigital.com/search?type=direct&q=" + q; }]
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

  // owns reports whether the viewer's services include the provider.
  function owns(provider) {
    return parse(input.value).some(function (t) { return prefs.matches(provider, t); });
  }

  // setOwned adds the provider to the viewer's services or takes out every
  // entry that names it, then saves and retags.
  function setOwned(provider, on) {
    var kept = (input.value || "").split(",").map(function (s) { return s.trim(); })
      .filter(function (s) { return s.length > 0 && !prefs.matches(provider, s); });
    if (on) {
      kept.push(provider);
    }
    input.value = kept.join(", ");
    prefs.setServices(input.value);
    tag();
  }

  // The menu a service tile opens: find the title on that service, see every
  // way to watch it, and, for a subscription, mark the service as one the
  // viewer pays for. One menu serves every tile.
  var menu = document.createElement("div");
  menu.className = "provider-menu";
  menu.setAttribute("role", "dialog");
  menu.hidden = true;
  root.appendChild(menu);
  var openTile = null;

  function closeMenu(refocus) {
    if (!openTile) {
      return;
    }
    openTile.setAttribute("aria-expanded", "false");
    openTile.classList.remove("open");
    var tile = openTile;
    openTile = null;
    menu.hidden = true;
    if (refocus) {
      tile.focus();
    }
  }

  function action(label, href, primary) {
    var a = document.createElement("a");
    a.className = "provider-action" + (primary ? " primary" : "");
    a.href = href;
    a.target = "_blank";
    a.rel = "noopener";
    a.textContent = label;
    var arrow = document.createElement("span");
    arrow.setAttribute("aria-hidden", "true");
    arrow.textContent = "↗";
    a.appendChild(arrow);
    return a;
  }

  function openMenu(tile) {
    var name = tile.getAttribute("data-provider") || "";
    var title = root.getAttribute("data-title") || "";
    menu.textContent = "";
    menu.setAttribute("aria-label", name);
    var head = document.createElement("div");
    head.className = "provider-menu-head";
    var logo = tile.querySelector("img, .provider-logo");
    if (logo) {
      head.appendChild(logo.cloneNode(true));
    }
    var text = document.createElement("div");
    var b = document.createElement("strong");
    b.textContent = name;
    var kind = document.createElement("span");
    kind.textContent = tile.getAttribute("data-kind") || "";
    text.appendChild(b);
    text.appendChild(kind);
    head.appendChild(text);
    menu.appendChild(head);
    var find = searchURL(name, title);
    if (find) {
      menu.appendChild(action("Find " + title + " on " + name, find, true));
    }
    var every = panel.querySelector(".watch-more a");
    if (every) {
      menu.appendChild(action("Every way to watch it", every.href, !find));
    }
    if (tile.hasAttribute("data-included")) {
      var label = document.createElement("label");
      label.className = "provider-mine";
      var box = document.createElement("input");
      box.type = "checkbox";
      box.checked = owns(name);
      box.addEventListener("change", function () { setOwned(name, box.checked); });
      label.appendChild(box);
      label.appendChild(document.createTextNode(" I pay for " + name));
      menu.appendChild(label);
    }
    openTile = tile;
    tile.setAttribute("aria-expanded", "true");
    tile.classList.add("open");
    menu.hidden = false;
    // Sit under the tile, kept inside the section on a narrow screen.
    var box0 = root.getBoundingClientRect();
    var t = tile.getBoundingClientRect();
    var width = menu.offsetWidth;
    var left = Math.min(t.left - box0.left, box0.width - width);
    menu.style.left = Math.max(0, left) + "px";
    menu.style.top = (t.bottom - box0.top + 8) + "px";
    var first = menu.querySelector("a, input");
    if (first) {
      first.focus({ preventScroll: true });
    }
  }

  panel.addEventListener("click", function (e) {
    var tile = e.target.closest(".provider");
    if (!tile) {
      return;
    }
    e.stopPropagation();
    if (tile === openTile) {
      closeMenu(false);
      return;
    }
    closeMenu(false);
    openMenu(tile);
  });
  document.addEventListener("click", function (e) {
    if (openTile && !menu.contains(e.target)) {
      closeMenu(false);
    }
  });
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape") {
      closeMenu(true);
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

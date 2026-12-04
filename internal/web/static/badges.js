// badges.js marks poster cards whose film is included on a streaming service
// the viewer pays for. It does nothing until the viewer has named services.
// Only title ids and a country go to the server; the services list stays in
// the browser, which does the matching. Cards are asked about as they near the
// screen, in batches, and every answer is kept for the page's lifetime.

(function () {
  "use strict";

  var prefs = window.cinatlasPrefs;
  if (!prefs || !document.querySelector) {
    return;
  }
  // BATCH caps the ids in one request; the server refuses more.
  var BATCH = 24;
  // FLUSH_DELAY gathers cards that come into view together, in milliseconds.
  var FLUSH_DELAY = 60;

  // known maps "region:key" to the included services, or null for none. A
  // key is a film id, or "tv" and a series id.
  var known = {};
  var queue = [];
  var timer = 0;
  var observer = null;

  // titleKey returns the key for the title a card links to: the id for a
  // film, "tv" and the id for a series, or "" for any other card.
  function titleKey(card) {
    var m = /^\/(movie|tv)\?id=(\d+)$/.exec(card.getAttribute("href") || "");
    if (!m) {
      return "";
    }
    return m[1] === "tv" ? "tv" + m[2] : m[2];
  }

  // cards returns every film and series poster card on the page.
  function cards() {
    return Array.prototype.filter.call(
      document.querySelectorAll("a.shelf-card"), function (c) { return titleKey(c) !== ""; });
  }

  // region returns the country to ask about, or "" for the server default.
  function region() {
    return prefs.region();
  }

  // mine returns, for each service the viewer named that covers the title,
  // the viewer's own word for it and the providers it matched, so Netflix and
  // its ad tier count once and the badge reads "Prime", not a long provider
  // name cut short.
  function mine(services) {
    var found = [];
    prefs.rawServices().split(",").forEach(function (raw) {
      var word = raw.trim();
      if (!word) {
        return;
      }
      var hits = services.filter(function (name) { return prefs.matches(name, word); });
      if (hits.length) {
        found.push({ label: word.charAt(0).toUpperCase() + word.slice(1), providers: hits });
      }
    });
    return found;
  }

  // paint sets or clears the badge on one card from what is known.
  function paint(card) {
    var art = card.querySelector(".shelf-art");
    if (!art) {
      return;
    }
    var old = art.querySelector(".watch-badge");
    var found = mine(known[region() + ":" + titleKey(card)] || []);
    if (!found.length) {
      if (old) {
        old.remove();
      }
      return;
    }
    var badge = old || document.createElement("span");
    badge.className = "watch-badge";
    badge.textContent = found[0].label + (found.length > 1 ? " +" + (found.length - 1) : "");
    badge.title = "Included with " + found.map(function (f) { return f.providers[0]; }).join(", ");
    if (!old) {
      art.appendChild(badge);
    }
  }

  // paintAll repaints every card that has an answer.
  function paintAll() {
    cards().forEach(paint);
  }

  // flush sends the queued titles in batches, sorted so equal batches share
  // an edge cache entry.
  function flush() {
    timer = 0;
    var r = region();
    var keys = queue.filter(function (key, i) {
      return queue.indexOf(key) === i && !((r + ":" + key) in known);
    });
    queue = [];
    keys.sort();
    for (var i = 0; i < keys.length; i += BATCH) {
      request(r, keys.slice(i, i + BATCH));
    }
  }

  // request asks the server about one batch and paints the answers. A failed
  // batch is forgotten, so a later scroll can try again.
  function request(r, keys) {
    keys.forEach(function (key) { known[r + ":" + key] = null; });
    var films = keys.filter(function (k) { return k.indexOf("tv") !== 0; });
    var shows = keys.filter(function (k) { return k.indexOf("tv") === 0; })
      .map(function (k) { return k.slice(2); });
    var params = [];
    if (films.length) {
      params.push("ids=" + films.join(","));
    }
    if (shows.length) {
      params.push("tv=" + shows.join(","));
    }
    if (r) {
      params.push("region=" + encodeURIComponent(r));
    }
    fetch("/watch/badges?" + params.join("&"))
      .then(function (resp) {
        if (!resp.ok) {
          throw new Error("status " + resp.status);
        }
        return resp.json();
      })
      .then(function (answer) {
        var movies = (answer && answer.movies) || {};
        var series = (answer && answer.shows) || {};
        keys.forEach(function (key) {
          var found = key.indexOf("tv") === 0 ? series[key.slice(2)] : movies[key];
          known[r + ":" + key] = found || null;
        });
        paintAll();
      })
      .catch(function () {
        keys.forEach(function (key) { delete known[r + ":" + key]; });
      });
  }

  // want queues a card's title for the next flush.
  function want(card) {
    queue.push(titleKey(card));
    if (!timer) {
      timer = window.setTimeout(flush, FLUSH_DELAY);
    }
  }

  // watchCards starts asking about cards as they near the screen, or all at
  // once where the browser cannot tell.
  function watchCards() {
    if (observer) {
      observer.disconnect();
    }
    if (!("IntersectionObserver" in window)) {
      cards().forEach(want);
      return;
    }
    observer = new IntersectionObserver(function (entries) {
      entries.forEach(function (e) {
        if (e.isIntersecting) {
          want(e.target);
          observer.unobserve(e.target);
        }
      });
    }, { rootMargin: "300px 0px" });
    cards().forEach(function (c) { observer.observe(c); });
  }

  // start runs once the viewer has services, and reruns when preferences
  // change, reusing every answer already known.
  function start() {
    if (!prefs.services().length) {
      paintAll();
      return;
    }
    paintAll();
    watchCards();
  }

  document.addEventListener("cinatlas:prefs", start);
  start();
})();

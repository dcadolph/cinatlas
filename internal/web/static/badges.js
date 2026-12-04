// badges.js marks poster cards whose film is included on a streaming service
// the viewer pays for. It does nothing until the viewer has named services.
// Only movie ids and a country go to the server; the services list stays in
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

  // known maps "region:id" to the included services, or null for none.
  var known = {};
  var queue = [];
  var timer = 0;
  var observer = null;

  // movieID returns the id a card links to, or "" for non-movie cards.
  function movieID(card) {
    var m = /^\/movie\?id=(\d+)$/.exec(card.getAttribute("href") || "");
    return m ? m[1] : "";
  }

  // cards returns every movie poster card on the page.
  function cards() {
    return Array.prototype.filter.call(
      document.querySelectorAll("a.shelf-card"), function (c) { return movieID(c) !== ""; });
  }

  // region returns the country to ask about, or "" for the server default.
  function region() {
    return prefs.region();
  }

  // matches returns one name per viewer service that covers the film, so
  // Netflix and its ad tier count once. Each takes the shortest matching
  // provider name, which is the plainest one.
  function matches(services, tokens) {
    var names = [];
    tokens.forEach(function (t) {
      var best = "";
      services.forEach(function (name) {
        if (name.toLowerCase().indexOf(t) !== -1 && (!best || name.length < best.length)) {
          best = name;
        }
      });
      if (best && names.indexOf(best) === -1) {
        names.push(best);
      }
    });
    return names;
  }

  // paint sets or clears the badge on one card from what is known.
  function paint(card) {
    var art = card.querySelector(".shelf-art");
    if (!art) {
      return;
    }
    var old = art.querySelector(".watch-badge");
    var mine = matches(known[region() + ":" + movieID(card)] || [], prefs.services());
    if (!mine.length) {
      if (old) {
        old.remove();
      }
      return;
    }
    var badge = old || document.createElement("span");
    badge.className = "watch-badge";
    badge.textContent = mine.length > 1 ? mine[0] + " +" + (mine.length - 1) : mine[0];
    badge.title = "Included with " + mine.join(", ");
    if (!old) {
      art.appendChild(badge);
    }
  }

  // paintAll repaints every card that has an answer.
  function paintAll() {
    cards().forEach(paint);
  }

  // flush sends the queued ids in batches, sorted so equal batches share an
  // edge cache entry.
  function flush() {
    timer = 0;
    var r = region();
    var ids = queue.filter(function (id, i) {
      return queue.indexOf(id) === i && !((r + ":" + id) in known);
    });
    queue = [];
    ids.sort(function (a, b) { return a - b; });
    for (var i = 0; i < ids.length; i += BATCH) {
      request(r, ids.slice(i, i + BATCH));
    }
  }

  // request asks the server about one batch and paints the answers. A failed
  // batch is forgotten, so a later scroll can try again.
  function request(r, ids) {
    ids.forEach(function (id) { known[r + ":" + id] = null; });
    var url = "/watch/badges?ids=" + ids.join(",") + (r ? "&region=" + encodeURIComponent(r) : "");
    fetch(url)
      .then(function (resp) {
        if (!resp.ok) {
          throw new Error("status " + resp.status);
        }
        return resp.json();
      })
      .then(function (answer) {
        var movies = (answer && answer.movies) || {};
        ids.forEach(function (id) { known[r + ":" + id] = movies[id] || null; });
        paintAll();
      })
      .catch(function () {
        ids.forEach(function (id) { delete known[r + ":" + id]; });
      });
  }

  // want queues a card's id for the next flush.
  function want(card) {
    queue.push(movieID(card));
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

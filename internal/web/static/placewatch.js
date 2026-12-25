// placewatch.js narrows a place page to what the viewer can stream. With the
// switch on, it walks the place's titles a page at a time, most famous first,
// asks where each page streams in the viewer's country, and keeps the titles
// on the viewer's own services. Only title ids and a country go to the
// server; the services list stays in the browser, which does the matching.

(function () {
  "use strict";

  var prefs = window.cinatlasPrefs;
  var root = document.querySelector("[data-place-stream]");
  if (!prefs || !root || !window.fetch || !window.history) {
    return;
  }
  // WANT is how many matches one walk gathers before it pauses.
  var WANT = 24;
  // TYPE_DELAY waits for the viewer to stop typing services, in milliseconds.
  var TYPE_DELAY = 600;
  // THE matches country names said with "the" before them.
  var THE = /^(United |Netherlands|Philippines|Bahamas|Czech Republic|Dominican Republic|Gambia|Maldives|Seychelles|Central African|Comoros|Cayman|Falkland|Marshall|Solomon|Turks|Vatican)/;

  var list = document.querySelector("[data-place-list]");
  var toggle = root.querySelector("#stream-only");
  var switchField = root.querySelector("[data-stream-field]");
  var mineField = root.querySelector("[data-mine-field]");
  var prefsRow = root.querySelector(".stream-prefs");
  var servicesInput = root.querySelector("#stream-services");
  var regionSelect = root.querySelector("#stream-region");
  var note = root.querySelector(".stream-note");
  var status = root.querySelector(".stream-status");
  var showAll = root.querySelector(".stream-all");
  var shelf = root.querySelector(".stream-shelf");
  var more = root.querySelector(".stream-more");

  // walk holds the progress of the current pass through the place's titles.
  // gen rises with every restart, so an answer from an older pass is dropped.
  var walk = { gen: 0, offset: 0, total: Number(root.dataset.total) || 0, checked: 0, found: 0, noted: false };
  var typing = 0;

  // region returns the country to ask about: the picker's value when there
  // is a picker, else the viewer's stored or guessed country.
  function region() {
    return regionSelect ? regionSelect.value : prefs.region();
  }

  // regionName returns the picked country's name for status lines, with
  // "the" before names that take it, such as the United States.
  function regionName() {
    if (!regionSelect || regionSelect.selectedIndex < 0) {
      return "your country";
    }
    var name = regionSelect.options[regionSelect.selectedIndex].text;
    return THE.test(name) ? "the " + name : name;
  }

  // pickRegion selects the viewer's country in the picker, or the United
  // States when the browser names none the picker offers.
  function pickRegion() {
    if (!regionSelect) {
      return;
    }
    var want = prefs.region();
    var has = function (code) {
      return Array.prototype.some.call(regionSelect.options, function (o) { return o.value === code; });
    };
    regionSelect.value = has(want) ? want : (has("US") ? "US" : regionSelect.value);
  }

  // query builds the films request for the walk's next page.
  function query() {
    var p = ["q=" + encodeURIComponent(root.dataset.q), "offset=" + walk.offset];
    if (root.dataset.sort) {
      p.push("sort=" + encodeURIComponent(root.dataset.sort));
    }
    if (root.dataset.decade) {
      p.push("decade=" + encodeURIComponent(root.dataset.decade));
    }
    return "/place/films?" + p.join("&");
  }

  // getJSON fetches a URL and parses its JSON, failing on any non-OK status.
  function getJSON(url) {
    return fetch(url).then(function (resp) {
      if (!resp.ok) {
        throw new Error("status " + resp.status);
      }
      return resp.json();
    });
  }

  // streams asks where a page of titles streams and answers a map from title
  // key to included providers. A page with no known titles asks nothing.
  function streams(films) {
    var ids = [];
    var shows = [];
    films.forEach(function (f) {
      if (!f.key) {
        return;
      }
      if (f.key.indexOf("tv") === 0) {
        shows.push(f.key.slice(2));
      } else {
        ids.push(f.key);
      }
    });
    if (!ids.length && !shows.length) {
      return Promise.resolve({});
    }
    var p = [];
    if (ids.length) {
      p.push("ids=" + ids.join(","));
    }
    if (shows.length) {
      p.push("tv=" + shows.join(","));
    }
    p.push("region=" + encodeURIComponent(region()));
    return getJSON("/watch/badges?" + p.join("&")).then(function (answer) {
      var byKey = {};
      var movies = (answer && answer.movies) || {};
      var series = (answer && answer.shows) || {};
      Object.keys(movies).forEach(function (id) { byKey[id] = movies[id]; });
      Object.keys(series).forEach(function (id) { byKey["tv" + id] = series[id]; });
      return byKey;
    });
  }

  // card builds a poster card for a title, badged with the viewer's services.
  function card(film, found) {
    var a = document.createElement("a");
    a.className = "shelf-card";
    a.href = film.link;
    a.title = film.title + (film.year ? " (" + film.year + (film.directedBy ? ", directed by " + film.directedBy : "") + ")" : "");
    var art = document.createElement("div");
    art.className = "shelf-art";
    if (film.poster) {
      var img = document.createElement("img");
      img.src = film.poster;
      img.alt = film.title;
      img.loading = "lazy";
      art.appendChild(img);
    } else {
      var empty = document.createElement("div");
      empty.className = "art-empty art-title";
      empty.textContent = film.title;
      art.appendChild(empty);
    }
    if (film.year) {
      var year = document.createElement("span");
      year.className = "year-badge";
      year.textContent = (film.coming ? "Coming " : "") + film.year + (film.directedBy ? " · " + film.directedBy : "");
      art.appendChild(year);
    }
    var badge = document.createElement("span");
    badge.className = "watch-badge";
    badge.textContent = found[0].label + (found.length > 1 ? " +" + (found.length - 1) : "");
    badge.title = "Included with " + found.map(function (f) { return f.providers[0]; }).join(", ");
    art.appendChild(badge);
    a.appendChild(art);
    var name = document.createElement("span");
    name.className = "shelf-title";
    name.textContent = film.title;
    a.appendChild(name);
    if (!film.category) {
      return a;
    }
    var cell = document.createElement("div");
    cell.className = "shelf-cell";
    var mark = document.createElement("a");
    mark.className = "loc-src";
    mark.href = film.category;
    mark.target = "_blank";
    mark.rel = "noopener";
    mark.title = "The title's article does not say it was shot here";
    mark.textContent = "Wikipedia category only ↗";
    cell.appendChild(a);
    cell.appendChild(mark);
    return cell;
  }

  // contradictedNote builds the heading over the last titles, whose articles
  // name other places.
  function contradictedNote() {
    var head = document.createElement("h2");
    head.className = "shelf-note";
    head.textContent = root.dataset.contradictedNote;
    return head;
  }

  // films returns "1 film" or "N films".
  function films(n) {
    return n.toLocaleString("en-US") + (n === 1 ? " film" : " films");
  }

  // report writes the note for the walk so far. Every line opens by saying
  // the streaming filter is on, so a short list never reads as all there is.
  function report(working) {
    var lead = "Only what you can stream is on. ";
    var where = " in " + regionName();
    var listed = "the " + films(walk.total) + " shot here";
    if (working) {
      status.textContent = lead + "Checking " + listed + ", best known first: " + walk.checked +
        " checked, " + walk.found + " on your services so far.";
      return;
    }
    if (walk.offset >= walk.total) {
      status.textContent = walk.found
        ? lead + "It shows " + walk.found + " of " + listed + ", the ones on your services" +
          where + "."
        : lead + "None of " + listed + " are on your services" + where + ".";
      return;
    }
    status.textContent = lead + "It shows " + walk.found + " on your services" + where +
      ", from the " + walk.checked + " best-known films shot here.";
  }

  // step checks the next page of titles, then goes on until the walk has
  // gathered WANT more matches or reached the end of the list.
  function step(gen, target) {
    if (gen !== walk.gen) {
      return;
    }
    if (walk.found >= target || walk.offset >= walk.total) {
      more.hidden = walk.offset >= walk.total;
      more.textContent = "Find more";
      report(false);
      return;
    }
    report(true);
    var page;
    getJSON(query())
      .then(function (answer) {
        page = (answer && answer.films) || [];
        if (answer && typeof answer.total === "number") {
          walk.total = Math.min(answer.total, walk.total || answer.total);
        }
        return streams(page);
      })
      .then(function (byKey) {
        if (gen !== walk.gen) {
          return;
        }
        page.forEach(function (film) {
          var found = prefs.mine(byKey[film.key] || []);
          if (found.length) {
            if (film.contradicted && !walk.noted) {
              shelf.appendChild(contradictedNote());
              walk.noted = true;
            }
            shelf.appendChild(card(film, found));
            walk.found++;
          }
        });
        walk.checked += page.length;
        walk.offset += Math.max(page.length, 1);
        if (!page.length) {
          walk.offset = walk.total;
        }
        step(gen, target);
      })
      .catch(function () {
        if (gen !== walk.gen) {
          return;
        }
        status.textContent = "Streaming could not be checked just now.";
        more.textContent = "Try again";
        more.hidden = false;
      });
  }

  // restart clears the matches and walks the list again from the top.
  function restart() {
    walk.gen++;
    walk.offset = 0;
    walk.checked = 0;
    walk.found = 0;
    walk.noted = false;
    walk.total = Number(root.dataset.total) || 0;
    shelf.innerHTML = "";
    more.hidden = true;
    if (!prefs.services().length) {
      status.textContent = "Name the services you pay for, and this shows what was filmed here " +
        "that you can stream on them.";
      if (servicesInput) {
        servicesInput.focus();
      }
      return;
    }
    step(walk.gen, WANT);
  }

  // remember keeps the switch in the address, so a shared or reloaded link
  // opens the same way.
  function remember(on) {
    var url = new URL(window.location.href);
    if (on) {
      url.searchParams.set("mine", "1");
      url.searchParams.delete("page");
    } else {
      url.searchParams.delete("mine");
    }
    window.history.replaceState(null, "", url.toString());
  }

  // isOn reports whether the switch is on.
  function isOn() {
    return toggle.getAttribute("aria-checked") === "true";
  }

  // setOn shows the streaming shelf in place of the full list, or the reverse.
  // While on, a sort or decade change reloads the page with the switch still
  // on.
  function setOn(on) {
    toggle.setAttribute("aria-checked", on ? "true" : "false");
    prefsRow.hidden = !on;
    shelf.hidden = !on;
    note.hidden = !on;
    if (mineField) {
      mineField.disabled = !on;
    }
    if (list) {
      list.hidden = on;
    }
    remember(on);
    if (on) {
      restart();
      return;
    }
    walk.gen++;
    status.textContent = "";
    more.hidden = true;
  }

  toggle.addEventListener("click", function () { setOn(!isOn()); });
  showAll.addEventListener("click", function () { setOn(false); });
  more.addEventListener("click", function () {
    more.hidden = true;
    step(walk.gen, walk.found + WANT);
  });
  if (servicesInput) {
    servicesInput.value = prefs.rawServices();
    servicesInput.addEventListener("input", function () {
      window.clearTimeout(typing);
      typing = window.setTimeout(function () {
        prefs.setServices(servicesInput.value);
        if (isOn()) {
          restart();
        }
      }, TYPE_DELAY);
    });
  }
  if (regionSelect) {
    pickRegion();
    regionSelect.addEventListener("change", function () {
      prefs.setRegion(regionSelect.value);
      if (isOn()) {
        restart();
      }
    });
  }

  if (switchField) {
    switchField.hidden = false;
  }
  if (new URLSearchParams(window.location.search).get("mine") === "1") {
    setOn(true);
  }
})();

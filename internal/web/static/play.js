// play.js runs the daily game, "Where was the camera?". The day is the
// player's own date. Scores and the days in a row live in this browser only.
// The server scores each guess and gives the answer only in return for one.

(function () {
  "use strict";

  var root = document.getElementById("play");
  if (!root) {
    return;
  }
  var KEY = "cinatlas.play";
  // farKM is the distance past which both ends of an answer no longer fit
  // one side of the globe closely, so the whole globe shows instead.
  var farKM = 5000;
  // lineMs is how long the line takes from the guess to the camera.
  var lineMs = 1100;
  var reduceMotion = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

  var globe = window.cinatlasPlayMap || { map: null };
  var map = globe.map;
  var mapEl = document.getElementById("map");

  var games = load();
  var today = dayNumber(new Date());
  // day is the game on screen, rounds its films, and pick the guess not yet
  // sent: a point or an offered place.
  var day = 0;
  var rounds = [];
  var pick = null;
  var sending = false;
  var markers = [];
  var lineFrame = 0;

  // $ returns one of the page's own elements by its name after "play-".
  function $(name) {
    return document.getElementById("play-" + name);
  }

  // dayNumber returns the number of the game on a date, counted in the
  // player's own calendar days since launch.
  function dayNumber(date) {
    var first = root.getAttribute("data-launch").split("-").map(Number);
    var from = Date.UTC(first[0], first[1] - 1, first[2]);
    return Math.round((Date.UTC(date.getFullYear(), date.getMonth(), date.getDate()) - from) / 864e5) + 1;
  }

  // load returns the stored games by day number.
  function load() {
    try {
      return JSON.parse(window.localStorage.getItem(KEY)) || {};
    } catch (e) {
      return {};
    }
  }

  // save stores the games. With storage off, the game still runs until the
  // page closes.
  function save() {
    try {
      window.localStorage.setItem(KEY, JSON.stringify(games));
    } catch (e) {
      // Nothing to do: the score simply does not persist.
    }
  }

  // answers returns the rounds of a day already played.
  function answers(n) {
    return (games[n] && games[n].rounds) || [];
  }

  // finished reports whether a day's game is over.
  function finished(n) {
    return answers(n).length === 5;
  }

  // total returns a day's score.
  function total(n) {
    return answers(n).reduce(function (sum, a) { return sum + a.points; }, 0);
  }

  // streak counts the days in a row finished on their own date, up to today,
  // or up to yesterday while today's game is still open.
  function streak() {
    var kept = function (n) { return finished(n) && games[n].live; };
    var n = kept(today) ? today : today - 1;
    var count = 0;
    while (kept(n)) {
      count++;
      n--;
    }
    return count;
  }

  // ask fetches a game address and returns its JSON, or fails with the
  // server's own line.
  function ask(url, options) {
    return fetch(url, options).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (body) {
        if (!r.ok) {
          throw new Error(body.error || "The game did not answer. Try again in a moment.");
        }
        return body;
      });
    }, function () {
      throw new Error("The game did not answer. Check your connection and try again.");
    });
  }

  // say shows one line above the round, or clears it.
  function say(line) {
    $("line").textContent = line;
  }

  // isFlat reports whether there is no globe to pin.
  function isFlat() {
    return !map || globe.isFlat();
  }

  // open shows a day's game: its next round, or its result once finished.
  function open(n) {
    day = n;
    rounds = [];
    $("round").hidden = $("end").hidden = true;
    root.classList.remove("play-ended", "play-answered");
    clearMap();
    pastDays();
    if (today < 1) {
      $("count").textContent = "";
      say("The first game opens soon. Come back tomorrow.");
      return;
    }
    if (finished(n)) {
      showEnd();
      return;
    }
    $("count").textContent = "Day " + n;
    say(n === today ? "Loading today's five films." : "Loading day " + n + ".");
    ask("/play/day/" + n).then(function (list) {
      if (day !== n) {
        return;
      }
      rounds = list;
      say("");
      showRound();
    }).catch(function (err) {
      say(n === today && /no game/.test(err.message) ?
        "There is no new game today. Earlier days are below." : err.message);
      $("past").open = true;
    });
  }

  // showRound asks about the day's next film.
  function showRound() {
    var at = answers(day).length;
    var film = rounds[at];
    pick = null;
    clearMap();
    $("count").textContent = "Day " + day + " · film " + (at + 1) + " of 5";
    $("still").src = film.still;
    $("still").alt = "A scene from " + film.title;
    $("title").textContent = film.title + " ";
    var year = document.createElement("span");
    year.textContent = "(" + film.year + ")";
    $("title").appendChild(year);
    $("story").textContent = film.story;
    $("places").textContent = "";
    film.places.forEach(function (name) {
      var button = document.createElement("button");
      button.type = "button";
      button.textContent = name;
      button.setAttribute("aria-pressed", "false");
      button.addEventListener("click", function () { choose(name); });
      $("places").appendChild(button);
    });
    $("go").disabled = true;
    $("ask").hidden = false;
    $("answer").hidden = true;
    root.classList.remove("play-answered");
    $("round").hidden = false;
    showList(isFlat());
    if (map) {
      map.easeTo({ center: map.getCenter(), zoom: globe.worldZoom(), duration: reduceMotion ? 0 : 900 });
    }
    if (rounds[at + 1]) {
      new Image().src = rounds[at + 1].still;
    }
  }

  // showList switches between the globe and the six places.
  function showList(on) {
    $("places").hidden = !on;
    $("list-btn").hidden = on;
    root.classList.toggle("play-flat", isFlat());
    $("prompt").textContent = on ? "Where was the camera really? Pick one." :
      "Where was the camera really? Tap the globe.";
  }

  // choose picks an offered place.
  function choose(name) {
    if (sending) {
      return;
    }
    clearMap();
    pick = { place: name };
    Array.prototype.forEach.call($("places").children, function (button) {
      button.setAttribute("aria-pressed", String(button.textContent === name));
    });
    $("go").disabled = false;
  }

  // drop puts the guess's pin on the globe, or moves it.
  function drop(at) {
    var spot = at.wrap();
    pick = { lat: spot.lat, lon: spot.lng };
    Array.prototype.forEach.call($("places").children, function (button) {
      button.setAttribute("aria-pressed", "false");
    });
    if (markers.length) {
      markers[0].setLngLat(at);
    } else {
      var marker = addPin(at, "", false, true);
      marker.on("dragend", function () {
        if (!sending && guessing()) {
          drop(marker.getLngLat());
        }
      });
    }
    $("go").disabled = false;
  }

  // guessing reports whether a round waits for its guess.
  function guessing() {
    return !$("round").hidden && !$("ask").hidden;
  }

  // addPin puts a pin on the globe: gold for the camera, white for a guess.
  function addPin(at, name, real, movable, up) {
    var el = document.createElement("div");
    var dot = document.createElement("div");
    dot.className = "play-pin" + (real ? " play-pin-real" : "") + (up ? " play-pin-up" : "");
    if (name) {
      var label = document.createElement("span");
      label.textContent = name;
      dot.appendChild(label);
    }
    el.appendChild(dot);
    var marker = new maplibregl.Marker({ element: el, draggable: Boolean(movable) }).setLngLat(at).addTo(map);
    markers.push(marker);
    return marker;
  }

  // clearMap takes every pin and the line off the map.
  function clearMap() {
    cancelAnimationFrame(lineFrame);
    markers.forEach(function (marker) { marker.remove(); });
    markers = [];
    drawLine([]);
    if (isFlat()) {
      window.cinatlasFlat.show([]);
    }
  }

  // drawLine sets the line from the guess to the camera.
  function drawLine(points) {
    if (!map || !map.getStyle()) {
      return;
    }
    var data = { type: "Feature", properties: {}, geometry: { type: "LineString", coordinates: points } };
    var source = map.getSource("play-line");
    if (source) {
      source.setData(data);
      return;
    }
    if (points.length === 0) {
      return;
    }
    try {
      map.addSource("play-line", { type: "geojson", data: data });
      map.addLayer({
        id: "play-line", type: "line", source: "play-line",
        layout: { "line-cap": "round", "line-join": "round" },
        paint: { "line-color": "#f3c95c", "line-width": 3 }
      });
    } catch (e) {
      // The map's style is still loading. The two pins tell the story alone.
    }
  }

  // send scores the guess and shows the answer. A guess the server took is
  // stored at once, so a reload never gives a second try.
  function send() {
    if (!pick || sending) {
      return;
    }
    var at = answers(day).length;
    var film = rounds[at];
    var played = day;
    var body = { day: day, round: at + 1 };
    Object.keys(pick).forEach(function (key) { body[key] = pick[key]; });
    sending = true;
    $("go").disabled = true;
    say("");
    ask("/play/guess", {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body)
    }).then(function (answer) {
      sending = false;
      answer.title = film.title;
      answer.year = film.year;
      if (!games[played]) {
        games[played] = { live: played === dayNumber(new Date()), rounds: [] };
      }
      games[played].rounds[at] = answer;
      save();
      if (day === played) {
        showAnswer(answer);
      }
    }).catch(function (err) {
      sending = false;
      $("go").disabled = false;
      say(err.message);
    });
  }

  // exact reports whether a guess was the place itself, as a pick from the
  // list can be.
  function exact(answer) {
    return answer.guess.lat === answer.real.lat && answer.guess.lon === answer.real.lon;
  }

  // showAnswer draws the line to the real place and gives the points.
  function showAnswer(answer) {
    $("ask").hidden = true;
    $("answer").hidden = false;
    root.classList.add("play-answered");
    $("real").textContent = "The camera was here: " + answer.real.name + ".";
    $("points").textContent = answer.points.toLocaleString("en-US");
    $("far").textContent = "points, " + (exact(answer) ? "the exact place" : answer.distance + " away");
    $("text").textContent = answer.text;
    $("source").href = answer.article;
    $("next").textContent = finished(day) ? "See your score" : "Next film";
    $("real").focus({ preventScroll: true });
    if (isFlat()) {
      window.cinatlasFlat.show([
        { name: answer.real.name, lat: answer.real.lat, lon: answer.real.lon }
      ].concat(answer.guess.name && answer.guess.name !== answer.real.name ?
        [{ name: answer.guess.name, lat: answer.guess.lat, lon: answer.guess.lon }] : []));
      return;
    }
    reveal([answer.guess.lon, answer.guess.lat], [answer.real.lon, answer.real.lat], answer.real.name);
  }

  // reveal runs the line from the guess to the camera, then pins the camera.
  function reveal(guess, real, name) {
    clearMap();
    // The names sit on the far side of each pin, so close pins do not cover
    // each other's.
    addPin(guess, "Your guess", false, false, guess[1] >= real[1]);
    var path = globe.greatCircle(guess, real);
    var km = new maplibregl.LngLat(guess[0], guess[1]).distanceTo(new maplibregl.LngLat(real[0], real[1])) / 1000;
    var still = reduceMotion ? 0 : lineMs;
    if (km > farKM) {
      map.easeTo({ center: path[Math.floor(path.length / 2)], zoom: globe.worldZoom(), duration: still });
    } else {
      var bounds = new maplibregl.LngLatBounds();
      path.forEach(function (point) { bounds.extend(point); });
      map.fitBounds(bounds, { padding: 70, maxZoom: 7, duration: still });
    }
    var arrive = function () {
      drawLine(path);
      addPin(real, name, true, false, guess[1] < real[1]);
    };
    if (reduceMotion) {
      arrive();
      return;
    }
    var start = performance.now();
    var step = function (now) {
      var f = Math.min(1, Math.max(0, (now - start) / lineMs));
      if (f === 1) {
        arrive();
        return;
      }
      drawLine(path.slice(0, Math.max(2, Math.ceil(f * path.length))));
      lineFrame = requestAnimationFrame(step);
    };
    lineFrame = requestAnimationFrame(step);
  }

  // showEnd shows a finished day: the total, each film, and the text to share.
  function showEnd() {
    var list = answers(day);
    clearMap();
    $("round").hidden = true;
    $("end").hidden = false;
    root.classList.remove("play-answered");
    root.classList.add("play-ended");
    $("count").textContent = "Day " + day;
    say("");
    $("total").textContent = total(day).toLocaleString("en-US") + " ";
    var most = document.createElement("span");
    most.textContent = "of 5,000";
    $("total").appendChild(most);
    var row = streak();
    $("streak").textContent = day !== today ? "" :
      row === 1 ? "Come back tomorrow to make it two days in a row." :
        row > 1 ? row + " days in a row." : "";
    $("again").textContent = day === today ? "Five new films at midnight." : "";
    $("films").textContent = "";
    list.forEach(function (a, i) {
      var li = document.createElement("li");
      var number = document.createElement("i");
      number.textContent = i + 1;
      var words = document.createElement("span");
      var link = document.createElement("a");
      link.href = a.page;
      link.textContent = a.title;
      var where = document.createElement("small");
      where.textContent = a.real.name + (exact(a) ? ", as you said" : ", " + a.distance + " from your guess");
      words.appendChild(link);
      words.appendChild(document.createTextNode(" (" + a.year + ")"));
      words.appendChild(where);
      var points = document.createElement("b");
      points.textContent = a.points.toLocaleString("en-US");
      li.appendChild(number);
      li.appendChild(words);
      li.appendChild(points);
      $("films").appendChild(li);
    });
    pastDays();
    showAllPins(list);
    readyShare(day, list);
  }

  // showAllPins puts the day's five real places on the map.
  function showAllPins(list) {
    if (isFlat()) {
      window.cinatlasFlat.show(list.map(function (a) {
        return { name: a.real.name, lat: a.real.lat, lon: a.real.lon, film: a.title, year: a.year, movieUrl: a.page };
      }));
      return;
    }
    list.forEach(function (a, i) {
      var dot = addPin([a.real.lon, a.real.lat], "", true, false).getElement().firstChild;
      dot.classList.add("play-pin-number");
      dot.textContent = i + 1;
      dot.title = a.title + ", " + a.real.name;
    });
    map.easeTo({
      center: middle(list.map(function (a) { return a.real; })),
      zoom: globe.worldZoom(), duration: reduceMotion ? 0 : 900
    });
  }

  // middle returns the point on the globe that faces all the spots best, kept
  // away from the poles so the globe stays upright.
  function middle(spots) {
    var x = 0;
    var y = 0;
    var z = 0;
    spots.forEach(function (spot) {
      var lat = spot.lat * Math.PI / 180;
      var lon = spot.lon * Math.PI / 180;
      x += Math.cos(lat) * Math.cos(lon);
      y += Math.cos(lat) * Math.sin(lon);
      z += Math.sin(lat);
    });
    var lat = Math.atan2(z, Math.hypot(x, y)) * 180 / Math.PI;
    return [Math.atan2(y, x) * 180 / Math.PI, Math.max(-50, Math.min(50, lat))];
  }

  // readyShare fetches the text to share ahead of the tap, since a browser
  // opens its share sheet only straight from one.
  function readyShare(n, list) {
    var button = $("share");
    button.hidden = true;
    $("squares").textContent = "";
    var points = list.map(function (a) { return a.points; }).join(",");
    ask("/play/share/" + n + "?points=" + points).then(function (body) {
      if (day !== n) {
        return;
      }
      $("squares").textContent = body.text.split("\n")[1];
      button.hidden = false;
      button.textContent = "Share";
      button.onclick = function () { share(button, body.text); };
    }).catch(function () {
      // The score still shows. Only the button to share it is missing.
    });
  }

  // share opens the phone's share sheet, or copies the text elsewhere.
  function share(button, text) {
    var touch = window.matchMedia && window.matchMedia("(pointer: coarse)").matches;
    if (touch && navigator.share) {
      navigator.share({ text: text }).catch(function () {});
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
    navigator.clipboard.writeText(text).then(function () { said("Copied"); }, function () { said("Copying is off here"); });
  }

  // pastDays lists the games before today, newest first, with their scores.
  function pastDays() {
    $("past").hidden = today < 2;
    $("days").textContent = "";
    for (var n = today; n >= 1; n--) {
      var link = document.createElement("a");
      link.href = "#" + n;
      link.textContent = (n === today ? "Today" : "Day " + n) +
        (finished(n) ? " · " + total(n).toLocaleString("en-US") : "");
      if (n === day) {
        link.setAttribute("aria-current", "true");
      }
      $("days").appendChild(link);
    }
  }

  // asked returns the day the address names after its #, or today.
  function asked() {
    var n = Number(location.hash.slice(1));
    return n >= 1 && n <= today && n === Math.floor(n) ? n : today;
  }

  $("go").addEventListener("click", send);
  $("next").addEventListener("click", function () {
    if (finished(day)) {
      showEnd();
      $("total").focus({ preventScroll: true });
    } else {
      showRound();
      // The button just pressed is gone, so the new film takes the focus.
      $("title").focus({ preventScroll: true });
    }
  });
  $("list-btn").addEventListener("click", function () {
    showList(true);
    $("places").firstChild.focus();
  });
  if (map) {
    map.on("click", function (e) {
      // A tap on the sky lands on the edge of the globe, away from the finger.
      if (!guessing() || sending || map.project(e.lngLat).dist(e.point) > 3) {
        return;
      }
      drop(e.lngLat);
    });
  }
  // The globe gives up after a few seconds where it cannot draw. The six
  // places take over, and a pin already dropped is lost with it.
  mapEl.addEventListener("cinatlas:flat", function () {
    if (guessing()) {
      showList(true);
    }
  });
  window.addEventListener("hashchange", function () { open(asked()); });
  // A page left open past midnight moves on to the new day, unless a game is
  // under way.
  document.addEventListener("visibilitychange", function () {
    var now = dayNumber(new Date());
    if (!document.hidden && now !== today && (finished(day) || !answers(day).length)) {
      today = now;
      open(asked());
    }
  });
  open(asked());
})();

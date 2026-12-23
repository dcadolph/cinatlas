// flatmap.js draws a flat map of the globe's pins, each a real link, before
// the globe loads. It stays up for good when the globe cannot draw, so no
// page ever shows an empty black box. globe.js takes it down once the globe
// has drawn, and feeds it an actor's pins, which arrive after the page.
//
// Positions are in degrees: x runs east from the date line and y runs south
// from the north pole, the same units land.svg is drawn in.

(function () {
  "use strict";

  var script = document.currentScript;
  var mount = document.querySelector("[data-globe]");
  var mapEl = document.getElementById("map");
  if (!mount || !mapEl) {
    return;
  }
  var mode = mount.getAttribute("data-mode");
  var svgNS = "http://www.w3.org/2000/svg";

  // foldPx is how close two pins may sit, in pixels, before they fold into
  // one counted pin.
  var foldPx = 22;
  // minSpan is the least height of the map shown, in degrees, since the land
  // outline is too coarse to look at any closer.
  var minSpan = 18;
  // wideSpan is the height past which the whole world shows.
  var wideSpan = 75;
  // worldTall is how much taller than wide a degree may draw on the world
  // view, which keeps the middle latitudes in shape and fills a tall box.
  var worldTall = 1.35;
  // worldTop and worldBottom crop the empty poles off the whole-world view.
  var worldTop = 8;
  var worldBottom = 148;

  var pins = [];
  var gone = false;

  var box = document.createElement("div");
  box.className = "flatmap";
  box.setAttribute("role", "group");
  box.setAttribute("aria-label", "Map of filming places");
  var svg = document.createElementNS(svgNS, "svg");
  svg.setAttribute("preserveAspectRatio", "none");
  svg.setAttribute("aria-hidden", "true");
  // The land repeats on both sides, so a view across the Pacific has no seam.
  [-360, 0, 360].forEach(function (x) {
    var land = document.createElementNS(svgNS, "image");
    land.setAttribute("href", script.getAttribute("data-land"));
    land.setAttribute("x", x);
    land.setAttribute("y", 0);
    land.setAttribute("width", 360);
    land.setAttribute("height", 180);
    svg.appendChild(land);
  });
  var marks = document.createElement("div");
  box.appendChild(svg);
  box.appendChild(marks);
  mapEl.parentNode.insertBefore(box, mapEl.nextSibling);
  document.documentElement.classList.add("flat-on");

  // readPins parses an inline pin block written by the page template.
  function readPins(id) {
    var el = document.getElementById(id);
    if (!el) {
      return [];
    }
    try {
      return JSON.parse(el.textContent) || [];
    } catch (e) {
      return [];
    }
  }

  // todaysSpots returns the home pins picked for the viewer's local date. The
  // page carries several days of picks, so the set turns over at the viewer's
  // own midnight however long the edge has held the page. The server's date
  // stands in when the viewer's is not carried. Each pin comes back with the
  // anniversaries its films mark on that date.
  function todaysSpots(data) {
    if (!data || !data.spots || !data.days) {
      return [];
    }
    var now = new Date();
    var pad = function (n) { return (n < 10 ? "0" : "") + n; };
    var day = now.getFullYear() + "-" + pad(now.getMonth() + 1) + "-" + pad(now.getDate());
    if (!data.days[day]) {
      day = data.today;
    }
    return (data.days[day] || []).map(function (i) {
      var spot = data.spots[i];
      return spot && Object.assign({}, spot, { anniversaries: anniversaries(spot, day) });
    }).filter(Boolean);
  }

  // anniversaries returns a line for each of the spot's films that first came
  // out on day's month and day in an earlier year, e.g. "The Godfather came
  // out 54 years ago today." Day and the release dates are YYYY-MM-DD.
  function anniversaries(spot, day) {
    var lines = [];
    (spot.films || []).forEach(function (film, i) {
      var released = (spot.released || [])[i] || "";
      if (released.length !== 10 || released.slice(5) !== day.slice(5)) {
        return;
      }
      var years = Number(day.slice(0, 4)) - Number(released.slice(0, 4));
      if (years >= 1) {
        lines.push(film + " came out " + years + (years === 1 ? " year" : " years") + " ago today.");
      }
    });
    return lines;
  }

  // padding returns the pixels around the map that the page's own panels
  // cover, so no pin sits under one.
  function padding() {
    if (mode === "home" || mode === "play" || mode === "title") {
      return { top: 30, bottom: 44, left: 30, right: 30 };
    }
    if (mode === "person" && window.innerWidth > 720) {
      return { top: 90, bottom: 60, left: 330, right: 60 };
    }
    var top = mode === "person" ? Math.round(mount.getBoundingClientRect().bottom) + 24 : 100;
    return { top: top, bottom: 60, left: 40, right: 40 };
  }

  // westmost returns the western edge, in degrees east of the date line, of
  // the narrowest band of longitude that holds every pin.
  function westmost(xs) {
    var sorted = xs.slice().sort(function (a, b) { return a - b; });
    var edge = sorted[0];
    var widest = sorted[0] + 360 - sorted[sorted.length - 1];
    for (var i = 1; i < sorted.length; i++) {
      if (sorted[i] - sorted[i - 1] > widest) {
        widest = sorted[i] - sorted[i - 1];
        edge = sorted[i];
      }
    }
    return edge;
  }

  // view returns the part of the map to show for w by h pixels: its western
  // and northern edges in degrees and the pixels each degree takes. Pins
  // close together show their own region, and pins far apart the whole world.
  function view(w, h) {
    var pad = padding();
    var inW = Math.max(80, w - pad.left - pad.right);
    var inH = Math.max(80, h - pad.top - pad.bottom);
    if (mode !== "home" && pins.length) {
      var west = westmost(pins.map(function (p) { return p.lon + 180; }));
      var xs = pins.map(function (p) { return p.lon + 180 < west ? p.lon + 540 : p.lon + 180; });
      var ys = pins.map(function (p) { return 90 - p.lat; });
      var x0 = Math.min.apply(null, xs), x1 = Math.max.apply(null, xs);
      var y0 = Math.min.apply(null, ys), y1 = Math.max.apply(null, ys);
      // A degree of longitude narrows away from the equator, so a region is
      // drawn narrower by the same factor to keep its shape.
      var squeeze = Math.cos(Math.min(70, Math.abs(90 - (y0 + y1) / 2)) * Math.PI / 180);
      var py = Math.min(inH / Math.max(minSpan, y1 - y0), inW / Math.max(1, (x1 - x0) * squeeze));
      var px = py * squeeze;
      // A closer look than the world view is the only reason to crop.
      if (h / py < wideSpan && w / px < 360) {
        var left = (x0 + x1) / 2 - (pad.left + inW / 2) / px;
        var top = (y0 + y1) / 2 - (pad.top + inH / 2) / py;
        while (left < 0) { left += 360; }
        while (left >= 360) { left -= 360; }
        return { x: left, y: top, px: px, py: py };
      }
    }
    var across = Math.min(inW / 360, inH / (worldBottom - worldTop));
    var down = Math.min(across * worldTall, inH / (worldBottom - worldTop));
    return {
      x: 180 - (pad.left + inW / 2) / across,
      y: (worldTop + worldBottom) / 2 - (pad.top + inH / 2) / down,
      px: across, py: down
    };
  }

  // link returns the page a pin opens: the place's films on the home page,
  // the title on a person's map, and the spot itself on a title's.
  function link(pin) {
    return pin.place || pin.movieUrl || pin.maps || "";
  }

  // caption names a pin, with its film first on a person's map.
  function caption(pin) {
    if (!pin.film) {
      return pin.name;
    }
    return pin.film + (pin.year ? " (" + pin.year + ")" : "") + " · " + pin.name;
  }

  // anchor returns a link to a pin's page holding child, or a plain span for
  // a pin with no page.
  function anchor(pin, child) {
    var href = link(pin);
    var el = document.createElement(href ? "a" : "span");
    if (href) {
      el.href = href;
      if (href === pin.maps) {
        el.target = "_blank";
        el.rel = "noopener";
      }
    }
    el.appendChild(child);
    return el;
  }

  // label returns a pin's or a pile's name in a tag.
  function label(text) {
    var span = document.createElement("span");
    span.className = "flat-label";
    span.textContent = text;
    return span;
  }

  // fold groups the points that would overlap on screen, each group sitting
  // at the middle of its pins.
  function fold(points) {
    var nodes = points.slice();
    for (var merged = true; merged;) {
      merged = false;
      for (var i = 0; i < nodes.length; i++) {
        for (var j = i + 1; j < nodes.length; j++) {
          var a = nodes[i], b = nodes[j];
          var dx = b.x - a.x, dy = b.y - a.y;
          if (dx * dx + dy * dy > foldPx * foldPx) {
            continue;
          }
          var n = a.pins.length + b.pins.length;
          nodes[i] = {
            x: (a.x * a.pins.length + b.x * b.pins.length) / n,
            y: (a.y * a.pins.length + b.y * b.pins.length) / n,
            pins: a.pins.concat(b.pins)
          };
          nodes.splice(j, 1);
          j--;
          merged = true;
        }
      }
    }
    return nodes;
  }

  // mark returns the element for one node: a link for a lone pin, or a
  // counted pin that opens a list of links for a pile.
  function mark(node, w, h) {
    var el;
    if (node.pins.length === 1) {
      el = anchor(node.pins[0], label(caption(node.pins[0])));
    } else {
      el = document.createElement("details");
      var head = document.createElement("summary");
      head.textContent = node.pins.length > 99 ? "99+" : String(node.pins.length);
      head.setAttribute("aria-label", node.pins.length + " places close together");
      if (!node.pins[0].film) {
        head.appendChild(label(node.pins[0].name + " and " + (node.pins.length - 1) + " more"));
      }
      el.appendChild(head);
      var list = document.createElement("ul");
      node.pins.forEach(function (pin) {
        var li = document.createElement("li");
        li.appendChild(anchor(pin, document.createTextNode(caption(pin))));
        list.appendChild(li);
      });
      el.appendChild(list);
      el.classList.add("flat-pile");
    }
    el.classList.add("flat-pin");
    if (node.pins.every(function (pin) { return pin.wide || pin.source === "country"; })) {
      el.classList.add("flat-wide");
    }
    // Names and lists open toward the middle of the map, so none runs off it.
    el.classList.toggle("flat-left", node.x > w / 2);
    el.classList.toggle("flat-up", node.y > h / 2);
    el.style.left = node.x + "px";
    el.style.top = node.y + "px";
    return el;
  }

  // nameClear shows the names that fit without covering a pin or another
  // name. The rest show under the pointer or the keyboard focus.
  function nameClear() {
    var frame = box.getBoundingClientRect();
    var taken = Array.prototype.map.call(marks.children, function (el) { return { el: el, r: dotRect(el) }; });
    // fits returns a name's box when it covers nothing, else null.
    function fits(tag) {
      var r = tag.getBoundingClientRect();
      var clear = r.left >= frame.left && r.right <= frame.right && !taken.some(function (t) {
        return t.el !== tag.closest(".flat-pin") && r.left < t.r.right && t.r.left < r.right &&
          r.top < t.r.bottom && t.r.top < r.bottom;
      });
      return clear ? r : null;
    }
    Array.prototype.forEach.call(marks.querySelectorAll(".flat-label"), function (tag) {
      var r = fits(tag);
      if (!r) {
        // The side away from the middle may be free.
        tag.classList.add("flat-flip");
        r = fits(tag);
      }
      if (r) {
        tag.classList.add("flat-named");
        taken.push({ el: null, r: r });
      } else {
        tag.classList.remove("flat-flip");
      }
    });
  }

  // dotRect returns the screen box of a mark's dot. The mark itself has no
  // size, so its dot centers on it.
  function dotRect(el) {
    var r = el.getBoundingClientRect();
    return { left: r.left - 2, right: r.right + 2, top: r.top - 2, bottom: r.bottom + 2 };
  }

  // draw lays out the land and the pins for the map's current size.
  function draw() {
    var w = box.clientWidth, h = box.clientHeight;
    if (gone || !w || !h) {
      return;
    }
    var v = view(w, h);
    svg.setAttribute("viewBox", [v.x, v.y, w / v.px, h / v.py].join(" "));
    var points = pins.map(function (pin) {
      var x = pin.lon + 180;
      while (x < v.x) { x += 360; }
      return { x: (x - v.x) * v.px, y: (90 - pin.lat - v.y) * v.py, pins: [pin] };
    });
    marks.textContent = "";
    fold(points).forEach(function (node) { marks.appendChild(mark(node, w, h)); });
    nameClear();
  }

  // show replaces the pins on the map.
  function show(next) {
    pins = next.filter(function (pin) { return typeof pin.lat === "number" && typeof pin.lon === "number"; });
    draw();
  }

  // hide takes the map down for good, once the globe has drawn.
  function hide() {
    if (gone) {
      return;
    }
    gone = true;
    box.classList.add("flat-gone");
    document.documentElement.classList.remove("flat-on");
  }

  // One pile's list is open at a time.
  marks.addEventListener("toggle", function (e) {
    if (e.target.open) {
      Array.prototype.forEach.call(marks.querySelectorAll("details[open]"), function (el) {
        el.open = el === e.target;
      });
    }
  }, true);
  if (mode === "home") {
    show(todaysSpots(readPins("home-pins")));
  } else if (mode === "movie" || mode === "title") {
    show(readPins("movie-pins"));
  } else {
    draw();
  }
  var width = box.clientWidth, height = box.clientHeight;
  new ResizeObserver(function () {
    // The observer reports once on its own. Only a real change redraws, so an
    // open list stays open.
    if (box.clientWidth !== width || box.clientHeight !== height) {
      width = box.clientWidth;
      height = box.clientHeight;
      draw();
    }
  }).observe(box);

  window.cinatlasFlat = { show: show, hide: hide, readPins: readPins, todaysSpots: todaysSpots };
})();

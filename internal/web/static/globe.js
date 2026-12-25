// globe.js drives the cinatlas globe in four modes. Movie mode reads its pins
// from an inline JSON block, and draws an arc from every shoot far from
// the story's setting to that setting. Person mode fetches every filming pin across a
// person's scoped filmography from /globe/pins and supports live filtering and
// a focused/all scope toggle. Landing mode shows a slowly turning globe behind
// the "whose atlas?" prompt. Home mode turns a globe of famous filming places
// on the home page, where a pin opens the films shot there. Play mode shows a
// still globe and hands it to play.js, which takes the guesses.
//
// Every view opens on the whole Earth. Once the pins are known the globe turns
// to face them and then flies down to frame them, and the world button pulls
// back out to the whole Earth and returns to the pins.
//
// flatmap.js shows the same pins on a flat map until the globe has drawn, and
// for good when the browser has no 3D graphics or the globe is too slow.

(function () {
  "use strict";

  var mount = document.querySelector("[data-globe]");
  var flat = window.cinatlasFlat;
  if (!mount || !flat) {
    return;
  }
  var readPins = flat.readPins;
  var mode = mount.getAttribute("data-mode");
  var reduceMotion = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  var mapEl = document.getElementById("map");
  var home = mode === "home";

  // Spin speed for the idle globe, in degrees of longitude per second.
  var spinRate = 6;
  // Seconds of quiet after a drag before the landing globe turns again.
  var spinResume = 4;
  // Camera timings for the opening move, in milliseconds.
  var turnMs = 1600;
  var diveMs = 1800;
  // filterTurnMs is how long the globe takes to turn to the pins a filter
  // leaves, and filterWaitMs how long typing must rest before it sets off.
  var filterTurnMs = 900;
  var filterWaitMs = 300;
  // Milliseconds a pin's card stays open after the pointer leaves the pin.
  var cardGraceMs = 250;
  // Zoom below which the street map's labels stay hidden.
  var labelZoom = 4;
  // pinsRetryMs is how long an actor globe waits before asking again for
  // titles the server was still looking up.
  var pinsRetryMs = 4000;
  // pinsRetries is how many times an actor globe asks again for pins still
  // being looked up, about two minutes at pinsRetryMs.
  var pinsRetries = 30;
  // nearZoom is where pins grow to full size and story rings widen around
  // them. It must stay a whole number, because circle layers step on the
  // zoom of their tile.
  var nearZoom = 6;
  // Zoom below which the street map loads no tiles at all. Its tiles at zoom 3
  // run to a third of a megabyte each, all for fills hidden under the night
  // imagery, so they wait for the labels.
  var streetZoom = labelZoom;
  // Zoom at which the night imagery has faded out completely.
  var earthZoom = 6;

  // Arc colors run from the camera's gold at the shoot to the story's blue at
  // the place it played, so the color itself says which way the arc goes.
  var arcFrom = [255, 196, 84];
  var arcTo = [140, 200, 255];
  // Milliseconds the arcs take to draw themselves, and for one pulse to run
  // the length of an arc and fade out past its end.
  var arcDrawMs = 1800;
  var arcPulseMs = 3200;
  // drawMs is how long the globe has to draw before the flat map stays.
  var drawMs = 4000;
  // flatOnly is set once the flat map is staying up.
  var flatOnly = false;

  var map = newMap();
  if (!map) {
    flatOnly = true;
    if (mode === "person") {
      setupPerson();
    } else if (mode === "play") {
      window.cinatlasPlayMap = { map: null };
    } else if (mode === "movie" && readPins("movie-pins").length === 0) {
      noPinsNote();
    }
    return;
  }
  awaitDrawing();
  // The street map's fills sit under the opaque night layer and its labels stay
  // hidden until labelZoom, so at the whole-Earth view its tiles would load
  // for nothing. Holding them back until streetZoom keeps the
  // opening view down to the night imagery alone.
  map.setStyle("https://tiles.openfreemap.org/styles/dark", {
    transformStyle: function (prev, next) {
      if (next.sources && next.sources.openmaptiles) {
        next.sources.openmaptiles.minzoom = streetZoom;
      }
      try {
        return nightStreets(JSON.parse(JSON.stringify(next)));
      } catch (err) {
        // A reshaped style upstream leaves the stock dark map, which still
        // works, rather than a blank one.
        return next;
      }
    }
  });
  if (!home) {
    map.addControl(new maplibregl.NavigationControl({ visualizePitch: true }));
  }
  // Pins draw small until the streets take over from the lights, so pins a
  // few miles apart do not overlap on the way down.
  var far = null;
  var sizePins = function () {
    var now = map.getZoom() < nearZoom;
    if (now !== far) {
      far = now;
      mapEl.classList.toggle("far", far);
    }
  };
  map.on("zoom", sizePins);
  sizePins();
  // MapLibre opens the credits the moment it first folds them, which can come
  // after load, once the night imagery's credit arrives. On a phone the open
  // box covers the map key and the bottom of the globe, so the credits stay
  // folded to their info button until the viewer taps it.
  var attrib = map.getContainer().querySelector(".maplibregl-ctrl-attrib");
  if (attrib) {
    var attribTapped = false;
    attrib.addEventListener("click", function () { attribTapped = true; }, true);
    var foldAttrib = function () {
      if (!attribTapped && attrib.classList.contains("maplibregl-compact-show")) {
        attrib.classList.remove("maplibregl-compact-show");
        attrib.setAttribute("open", "");
      }
    };
    new MutationObserver(foldAttrib).observe(attrib, { attributes: true, attributeFilter: ["class"] });
    foldAttrib();
  }
  var world = newWorldControl();
  map.addControl(world, "top-right");
  var spin = newSpinner();

  // The street map's style names a few icons its sprite does not carry. An
  // empty image stands in, so they draw nothing and log nothing.
  map.on("styleimagemissing", function (e) {
    if (!map.hasImage(e.id)) {
      map.addImage(e.id, { width: 1, height: 1, data: new Uint8Array(4) });
    }
  });

  map.on("style.load", function () {
    addEarth();
    try {
      map.setProjection({ type: "globe" });
    } catch (e) {
      // Older engines fall back to the flat map.
    }
    try {
      // A thin gold-tinted atmosphere lifts the globe off the star field.
      map.setSky({
        "sky-color": "#0a1020",
        "sky-horizon-blend": 0.6,
        "horizon-color": "#c88a2a",
        "horizon-fog-blend": 0.5,
        "fog-color": "#05060a",
        "fog-ground-blend": 0.7,
        "atmosphere-blend": 0.9
      });
    } catch (e) {
      // Older engines skip the atmosphere gracefully.
    }
  });

  if (mode === "play") {
    window.cinatlasPlayMap = {
      map: map,
      greatCircle: greatCircle,
      worldZoom: worldZoom,
      isFlat: function () { return flatOnly; }
    };
    return;
  }
  if (mode === "landing") {
    map.on("load", function () { spin.start(true); });
    return;
  }
  if (home) {
    map.on("load", function () {
      addSpotLayers(flat.todaysSpots(readPins("home-pins")));
      spin.start(true);
    });
    return;
  }
  if (mode === "movie") {
    // The dive starts once the style is in, not after every whole-Earth tile
    // has loaded: the tiles it needs are the ones at the bottom of the dive.
    map.once("style.load", function () {
      var arcs = addStandIns(readPins("movie-standins"));
      addPins(readPins("movie-pins"), false, arcs.played, arcs.play);
    });
    return;
  }
  if (mode === "person") {
    map.on("load", function () { spin.start(false); });
    setupPerson();
  }

  // newMap builds the globe, or returns null in a browser that has no 3D
  // graphics or could not load the map library.
  function newMap() {
    if (typeof maplibregl === "undefined") {
      return null;
    }
    try {
      return new maplibregl.Map({
        container: "map",
        center: startCenter(),
        zoom: worldZoom(),
        minZoom: 0,
        renderWorldCopies: false,
        pitch: 0,
        attributionControl: { compact: true },
        // The home globe sits inside a scrolling page, so a wheel or one finger
        // scrolls the page and only a modifier or two fingers move the globe.
        cooperativeGestures: home
      });
    } catch (e) {
      // What a failed start left in the box would sit unseen under the flat map.
      mapEl.textContent = "";
      return null;
    }
  }

  // awaitDrawing takes the flat map down once the globe has drawn, or keeps
  // it for good when drawMs pass first. A hidden tab draws nothing, so its
  // clock starts when the reader comes to it.
  function awaitDrawing() {
    var timer = 0;
    var settle = function () {
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", arm);
      map.off("sourcedata", earthIn);
      map.off("load", drawn);
    };
    var drawn = function () {
      settle();
      flat.hide();
    };
    // The first tile of the lit Earth is the first moment there is a globe to
    // see. The load event covers a visit when the imagery is down.
    var earthIn = function (e) {
      if (e.sourceId === "earth" && e.tile) {
        settle();
        map.once("render", drawn);
        map.triggerRepaint();
      }
    };
    var arm = function () {
      clearTimeout(timer);
      if (document.hidden) {
        return;
      }
      timer = setTimeout(function () {
        settle();
        flatOnly = true;
        spin.stop();
        mapEl.style.visibility = "hidden";
        mapEl.dispatchEvent(new CustomEvent("cinatlas:flat"));
      }, drawMs);
    };
    map.on("sourcedata", earthIn);
    map.on("load", drawn);
    document.addEventListener("visibilitychange", arm);
    arm();
  }

  // addEarth lays NASA's night imagery over the street map's fills, under its
  // labels, so the whole Earth reads as a lit planet and the streets take
  // over as the camera comes down.
  function addEarth() {
    map.addSource("earth", {
      type: "raster",
      tiles: [
        "https://gibs.earthdata.nasa.gov/wmts/epsg3857/best/VIIRS_Black_Marble/default/2016-01-01/" +
          "GoogleMapsCompatible_Level8/{z}/{y}/{x}.png"
      ],
      // NASA serves 256 px tiles. On dense screens, asking for them as 128 px
      // pulls one zoom level sharper, which keeps the lights crisp. Elsewhere
      // that would fetch four times the tiles for no visible gain.
      tileSize: window.devicePixelRatio >= 1.5 ? 128 : 256,
      maxzoom: 8,
      attribution: "Imagery NASA Earth Observatory"
    });
    var firstLabel;
    map.getStyle().layers.forEach(function (layer) {
      if (layer.type !== "symbol") {
        return;
      }
      firstLabel = firstLabel || layer.id;
      // Labels wait until the lights give way to streets, so the whole Earth stays clean.
      map.setLayerZoomRange(layer.id, Math.max(layer.minzoom || 0, labelZoom), layer.maxzoom || 24);
    });
    var fade = ["interpolate", ["linear"], ["zoom"], streetZoom, 1, earthZoom, 0];
    map.addLayer({
      id: "earth",
      type: "raster",
      source: "earth",
      // Past the end of its fade the layer is fully clear, so it stops
      // fetching tiles there instead of loading them unseen.
      maxzoom: earthZoom,
      paint: {
        "raster-opacity": fade,
        "raster-fade-duration": 200,
        // The lights dim as the camera closes in, so the gold pins are the
        // brightest thing in a city instead of one more light in it.
        "raster-brightness-max": ["interpolate", ["linear"], ["zoom"], 3.2, 1, 4.6, 0.35]
      }
    }, firstLabel);
    // NASA's tiles end in a column darker than their ocean at the date line,
    // which the globe shows as a seam down the Pacific. A hairline of the
    // ocean's own color covers it, skipping the land the line crosses at
    // Chukotka and Antarctica.
    map.addSource("dateline", { type: "geojson", data: dateline([[-77, 64.5], [71.8, 85]]) });
    map.addLayer({
      id: "dateline",
      type: "line",
      source: "dateline",
      paint: { "line-color": "#04050f", "line-width": 3, "line-opacity": fade }
    }, firstLabel);
  }

  // dateline returns the 180th meridian over the given latitude spans, with a
  // point every degree so the line follows the curve of the globe.
  function dateline(spans) {
    return {
      type: "Feature",
      properties: {},
      geometry: {
        type: "MultiLineString",
        coordinates: spans.map(function (span) {
          var line = [];
          for (var lat = span[0]; lat < span[1]; lat++) {
            line.push([180, lat]);
          }
          line.push([180, span[1]]);
          return line;
        })
      }
    };
  }

  // worldZoom returns the zoom at which the whole globe fills most of the
  // shorter side of the viewport. MapLibre's world is 512 px around at zoom 0,
  // so the globe's diameter is 512 * 2^z / pi.
  function worldZoom() {
    var side = Math.min(mapEl.clientWidth || window.innerWidth, mapEl.clientHeight || window.innerHeight);
    return Math.max(0, Math.log2((0.8 * side * Math.PI) / 512));
  }

  // nightStreets restyles the stock dark street map in the globe's own night
  // palette: navy ground, warm main roads, faint minor ones, and no road
  // numbers, rail lines, or buildings. Colors are opaque, because see-through
  // lines bead gold wherever two of them cross.
  function nightStreets(style) {
    var drop = /casing|^railway|^building$|^road_oneway|^highway_name|^place_other$|^place_suburb$/;
    var major = ["match", ["get", "class"], ["trunk", "primary"], "#574a2c", "#262c3c"];
    var lines = {
      highway_motorway_inner: "#8a6d33",
      highway_motorway_subtle: "#8a6d33",
      highway_major_inner: major,
      highway_major_subtle: major
    };
    var labels = "#9aa3bd";
    style.layers = style.layers.filter(function (layer) { return !drop.test(layer.id); });
    style.layers.forEach(function (layer) {
      var paint = layer.paint = layer.paint || {};
      if (layer.id === "background") {
        paint["background-color"] = "#0d1424";
      } else if (layer.id === "water") {
        paint["fill-color"] = "#060a14";
      } else if (layer.id === "waterway") {
        paint["line-color"] = "#060a14";
      } else if (/^(landuse_residential|landcover_wood|landuse_park)$/.test(layer.id)) {
        paint["fill-opacity"] = 0.12;
      } else if (layer.type === "line" && (layer["source-layer"] === "transportation" || /^aeroway-(runway|taxiway)$/.test(layer.id))) {
        paint["line-color"] = lines[layer.id] || "#171e2f";
        paint["line-opacity"] = 1;
        // Roads wait until the lights have faded, so the two never draw over
        // each other.
        layer.minzoom = Math.max(layer.minzoom || 0, earthZoom);
      } else if (layer.id === "place_village") {
        layer.minzoom = Math.max(layer.minzoom || 0, 9);
        paint["text-color"] = "#6f7893";
        paint["text-halo-color"] = "#0d1424";
      } else if (layer.id === "water_name") {
        paint["text-color"] = "#4a5878";
        paint["text-halo-color"] = "#060a14";
      } else if (layer.id === "place_state") {
        layer.minzoom = Math.max(layer.minzoom || 0, earthZoom);
        paint["text-color"] = "#5f6985";
        paint["text-halo-color"] = "#0d1424";
      } else if (/^place_country/.test(layer.id)) {
        paint["text-color"] = "#7c86a3";
        paint["text-halo-color"] = "#0d1424";
      } else if (layer.type === "symbol" && /^place_/.test(layer.id)) {
        paint["text-color"] = labels;
        paint["text-halo-color"] = "#0d1424";
      }
    });
    return style;
  }

  // globeZoom returns the zoom at which the whole globe, facing latitude lat,
  // fills most of the space left inside box, the padding around the open part
  // of the map. MapLibre draws the globe larger by 1 / cos(lat) away from the
  // equator, so the zoom drops by the same factor to keep its size.
  function globeZoom(box, lat) {
    var w = (mapEl.clientWidth || window.innerWidth) - box.left - box.right;
    var h = (mapEl.clientHeight || window.innerHeight) - box.top - box.bottom;
    var side = Math.max(160, Math.min(w, h));
    var shrink = Math.cos(Math.max(-75, Math.min(75, lat)) * Math.PI / 180);
    return Math.max(map.getMinZoom(), Math.log2((0.9 * side * Math.PI * shrink) / 512));
  }

  // openBox returns the padding around the part of the map no panel covers.
  function openBox() {
    if (mode !== "person") {
      return { top: 90, bottom: 90, left: 90, right: 90 };
    }
    return window.innerWidth > 720 ? { top: 90, bottom: 90, left: 380, right: 90 }
      : { top: Math.round(mount.getBoundingClientRect().bottom) + 24, bottom: 50, left: 40, right: 40 };
  }

  // framing returns the view that shows every pin, clear of any panel.
  function framing(pins, bounds) {
    var none = { top: 0, bottom: 0, left: 0, right: 0 };
    if (pins.length === 1) {
      // Close enough to show the streets around the spot.
      return { center: [pins[0].lon, pins[0].lat], zoom: 9, padding: none };
    }
    var box = openBox();
    var close = map.cameraForBounds(bounds, { padding: box, maxZoom: 10 });
    var middle = centroid(pins);
    var whole = globeZoom(box, middle[1]);
    if (!close || close.zoom < whole) {
      // Pins spread over much of the world cannot be framed closer than the
      // whole Earth, and fitting them anyway shrinks the globe to a dot. Face
      // their middle with the globe filling the open space. Padding keeps the
      // camera's true center on the pins: an offset would move it toward a
      // pole, where the globe draws far larger.
      return { center: middle, zoom: whole, pitch: 0, padding: box };
    }
    return { center: close.center, zoom: close.zoom, bearing: close.bearing,
      pitch: mode === "person" ? 12 : 0, padding: none };
  }

  // turnTo centers the globe on pins, one pin itself or the middle of several.
  // It keeps the zoom, and pulls back only when the pins would not fit. The
  // reader's event goes with the move, so an opening flight gives way to it.
  function turnTo(pins, event) {
    if (!map || flatOnly || !pins.length) {
      return;
    }
    spin.stop();
    if (world.aim) {
      world.aim();
    }
    var box = openBox();
    var center = pins.length === 1 ? [pins[0].lon, pins[0].lat] : centroid(pins);
    var zoom = Math.min(map.getZoom(), Math.max(globeZoom(box, center[1]), fitZoom(pins, center, box)));
    map.easeTo({ center: center, zoom: zoom, padding: box, duration: reduceMotion ? 0 : filterTurnMs,
      essential: true }, { originalEvent: event });
  }

  // fitZoom returns the closest zoom at which every pin falls inside box with
  // center in its middle.
  function fitZoom(pins, center, box) {
    var middle = maplibregl.MercatorCoordinate.fromLngLat(center);
    var w = (mapEl.clientWidth || window.innerWidth) - box.left - box.right;
    var h = (mapEl.clientHeight || window.innerHeight) - box.top - box.bottom;
    var zoom = map.getMaxZoom();
    pins.forEach(function (pin) {
      var at = maplibregl.MercatorCoordinate.fromLngLat([pin.lon, pin.lat]);
      var dx = Math.abs(at.x - middle.x);
      dx = Math.min(dx, 1 - dx);
      var dy = Math.abs(at.y - middle.y);
      [[dx, w], [dy, h]].forEach(function (side) {
        if (side[0] > 0) {
          zoom = Math.min(zoom, Math.log2(Math.max(80, side[1] / 2) / (512 * side[0])));
        }
      });
    });
    return zoom;
  }

  // startCenter faces a title's pins from the first frame, so its globe dives
  // straight down to them as soon as it loads, with no turn first.
  function startCenter() {
    var pins = mode === "movie" ? readPins("movie-pins") : [];
    return pins.length ? centroid(pins) : [-40, 18];
  }

  // centroid returns the point the globe should face for a set of pins: the
  // circular mean of longitude, so pins either side of the antimeridian
  // average correctly, and the plain mean of latitude.
  function centroid(pins) {
    var x = 0, y = 0, lat = 0;
    pins.forEach(function (pin) {
      var r = pin.lon * Math.PI / 180;
      x += Math.cos(r);
      y += Math.sin(r);
      lat += pin.lat;
    });
    var lon = (x === 0 && y === 0) ? 0 : Math.atan2(y, x) * 180 / Math.PI;
    return [lon, Math.max(-60, Math.min(60, lat / pins.length))];
  }

  // newSpinner turns the globe slowly about its axis until the reader touches
  // it. With resume set, it starts again after a few quiet seconds.
  function newSpinner() {
    var running = false, resume = false, pinned = false, last = 0, timer = 0, frameId = 0;
    function step(now) {
      if (!running) {
        return;
      }
      if (last && !map.isMoving()) {
        var c = map.getCenter();
        map.setCenter([c.lng + spinRate * (now - last) / 1000, c.lat]);
      }
      last = now;
      frameId = requestAnimationFrame(step);
    }
    function halt() {
      running = false;
      last = 0;
      cancelAnimationFrame(frameId);
    }
    function touched() {
      if (!running && !resume) {
        return;
      }
      halt();
      clearTimeout(timer);
      if (resume) {
        timer = setTimeout(function () { start(true); }, spinResume * 1000);
      }
    }
    function start(again) {
      resume = again;
      if (reduceMotion || running || pinned || flatOnly) {
        return;
      }
      running = true;
      frameId = requestAnimationFrame(step);
    }
    ["mousedown", "touchstart", "wheel", "dragstart"].forEach(function (ev) {
      map.on(ev, touched);
    });
    return {
      start: start,
      // hold pauses the turn while the reader looks at a pin, so it stays
      // under the pointer, and lets it resume a few seconds after.
      hold: touched,
      // pin keeps the globe still for as long as a card is open, however long
      // the reader takes over it, and lets it resume a few seconds after.
      pin: function (on) {
        pinned = on;
        if (on) {
          touched();
        } else if (resume) {
          clearTimeout(timer);
          timer = setTimeout(function () { start(true); }, spinResume * 1000);
        }
      },
      stop: function () { resume = false; clearTimeout(timer); halt(); }
    };
  }

  // newWorldControl builds a map button that pulls back to the whole Earth
  // and, pressed again from there, returns to the pins. It stays hidden until
  // the pins have a home view to return to.
  function newWorldControl() {
    var ctl = { home: null, aim: null, box: null, btn: null };
    ctl.onAdd = function () {
      ctl.box = document.createElement("div");
      ctl.box.className = "maplibregl-ctrl maplibregl-ctrl-group";
      ctl.btn = document.createElement("button");
      ctl.btn.type = "button";
      ctl.btn.className = "world-btn";
      ctl.btn.innerHTML = '<svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true" fill="none" ' +
        'stroke="currentColor" stroke-width="1.6"><circle cx="12" cy="12" r="9"/>' +
        '<ellipse cx="12" cy="12" rx="4" ry="9"/><path d="M3 12h18M5 7.5h14M5 16.5h14"/></svg>';
      ctl.btn.addEventListener("click", ctl.toggle);
      ctl.box.appendChild(ctl.btn);
      map.on("moveend", ctl.label);
      ctl.label();
      return ctl.box;
    };
    ctl.onRemove = function () {
      map.off("moveend", ctl.label);
      ctl.box.remove();
    };
    // atWorld reports whether the camera is pulled back to the whole Earth.
    ctl.atWorld = function () {
      return map.getZoom() <= worldZoom() + 0.5;
    };
    // label names the button for what a press does next.
    ctl.label = function () {
      if (!ctl.btn) {
        return;
      }
      var text = ctl.atWorld() ? "Back to the pins" : "Whole world";
      ctl.btn.title = text;
      ctl.btn.setAttribute("aria-label", text);
      ctl.box.style.display = ctl.home ? "" : "none";
    };
    // toggle flies out to the whole Earth, or back to the pins from there.
    ctl.toggle = function () {
      spin.stop();
      if (ctl.home && ctl.atWorld()) {
        ctl.home(true);
        return;
      }
      var c = map.getCenter();
      map.flyTo({ center: [c.lng, Math.max(-30, Math.min(30, c.lat))], zoom: worldZoom(), pitch: 0, bearing: 0,
        duration: reduceMotion ? 0 : diveMs, essential: true });
    };
    return ctl;
  }

  // setupPerson fetches the person's pins and wires the filter box.
  function setupPerson() {
    var person = mount.getAttribute("data-person");
    var scope = mount.getAttribute("data-scope") || "focused";
    var countEl = mount.querySelector(".globe-count");
    var filterEl = mount.querySelector(".globe-filter");
    var entries = [];
    setupPanelToggle();

    var url = "/globe/pins?person=" + encodeURIComponent(person) + "&scope=" + encodeURIComponent(scope);
    var load = function () {
      return fetch(url).then(function (r) {
        if (!r.ok) {
          throw new Error("pins " + r.status);
        }
        return r.json();
      });
    };
    load()
      .then(function (data) {
        entries = addPins(data.pins || [], true);
        var refresh = function () {
          applyFilter(entries, filterEl ? filterEl.value : "", countEl, data);
        };
        if (filterEl) {
          var typed = 0;
          filterEl.addEventListener("input", function (e) {
            refresh();
            clearTimeout(typed);
            typed = setTimeout(function () {
              turnTo(entries.filter(function (entry) { return entry.match; })
                .map(function (entry) { return entry.pin; }), e);
            }, filterWaitMs);
          });
        }
        refresh();
        // The server answers after a few seconds with what it has, and keeps
        // looking up the rest. Asking again picks those up and adds their pins
        // where they fall, leaving the camera alone. A cold globe can take
        // a couple of minutes, so the page keeps asking that long.
        var again = function (tries) {
          if (!data.pending || tries === 0) {
            return;
          }
          setTimeout(function () {
            load().then(function (next) {
              var shown = {};
              (data.pins || []).forEach(function (pin) { shown[pinKey(pin)] = true; });
              var fresh = (next.pins || []).filter(function (pin) { return !shown[pinKey(pin)]; });
              entries = entries.concat(placeMarkers(fresh, buildPopup, function (pin) { return pin.movieUrl; }));
              data = next;
              refresh();
              again(tries - 1);
            }).catch(function () { again(tries - 1); });
          }, pinsRetryMs);
        };
        again(pinsRetries);
      })
      .catch(function () {
        if (countEl) {
          countEl.textContent = "Could not load filming locations.";
        }
      });
  }

  // pinKey names a pin by its title, place, and spot, so a second answer's
  // pins can be told apart from the ones already on the globe.
  function pinKey(pin) {
    return (pin.movieUrl || "") + "|" + pin.name + "|" + pin.lat + "|" + pin.lon;
  }

  // addPins drops a marker for every pin, frames them, and returns filter
  // entries pairing each marker with its lowercased search text. When
  // clickable is true a marker click opens its title page. Extra points join
  // the framing, and arrive runs once the camera has come down to them.
  function addPins(pins, clickable, extra, arrive) {
    if (!map) {
      return pins.map(pinEntry);
    }
    var all = pins.concat(extra || []);
    var bounds = new maplibregl.LngLatBounds();
    var west = westEdge(all);
    all.forEach(function (pin) {
      bounds.extend([pin.lon < west ? pin.lon + 360 : pin.lon, pin.lat]);
    });
    var entries = placeMarkers(pins, buildPopup, function (pin) { return clickable ? pin.movieUrl : ""; });
    frame(all, bounds, arrive);
    return entries;
  }

  // addSpotLayers draws the home globe's famous places on the map itself, so
  // they turn in step with the globe instead of trailing it the way page
  // elements do. Hovering a place opens its card and clicking opens its page.
  function addSpotLayers(pins) {
    addGlowPoints("spot", pins, { glow: "#e8b13c", core: "#ffe2a0", ring: "rgba(255, 231, 179, 0.4)" });
    pointCards("spot", pins, buildSpotPopup, function (pin) { return pin.place; });
  }

  // addStandIns draws an arc from every shoot far from the story's setting
  // to that setting, marks the settings in a cool blue ring, and
  // labels both ends. The arcs stay hidden until play runs, which draws them
  // out from the shoot and then sends a pulse along each one, shoot to story,
  // over and over. It returns the played places, so the camera can frame them
  // with the pins, and play.
  function addStandIns(standIns) {
    if (!standIns.length) {
      return { played: [], play: null };
    }
    var played = [];
    var shots = [];
    var byName = {};
    var shotByName = {};
    standIns.forEach(function (st) {
      var p = byName[st.played.name];
      if (!p) {
        p = { name: st.played.name, lat: st.played.latitude, lon: st.played.longitude, shots: [], dir: [0, 0] };
        byName[p.name] = p;
        played.push(p);
      }
      p.shots.push({ name: st.shot.name, km: st.km });
      var shot = shotByName[st.shot.name];
      if (!shot) {
        shot = { name: st.shot.name, lat: st.shot.latitude, lon: st.shot.longitude, dir: [0, 0] };
        shotByName[st.shot.name] = shot;
        shots.push(shot);
      }
      st.path = greatCircle([st.shot.longitude, st.shot.latitude], [st.played.longitude, st.played.latitude]);
      addHeading(shot, st.path, false);
      addHeading(p, st.path, true);
    });
    map.addSource("arcs", {
      type: "geojson",
      lineMetrics: true,
      data: {
        type: "FeatureCollection",
        features: standIns.map(function (st) {
          return { type: "Feature", properties: {}, geometry: { type: "LineString", coordinates: st.path } };
        })
      }
    });
    var hidden = arcGradient(0, null);
    map.addLayer({
      id: "arcs-glow",
      type: "line",
      source: "arcs",
      layout: { "line-cap": "round", "line-join": "round" },
      paint: { "line-width": 9, "line-blur": 6, "line-opacity": 0.45, "line-gradient": hidden }
    });
    map.addLayer({
      id: "arcs-line",
      type: "line",
      source: "arcs",
      layout: { "line-cap": "round", "line-join": "round" },
      paint: { "line-width": 2.6, "line-gradient": hidden }
    });
    // Ripples leave each shoot as a pulse sets out and reach each played
    // place as it lands.
    addRipples("shot-ripple", shots, "rgb(" + arcFrom.join(",") + ")");
    addRipples("played-ripple", played, "rgb(" + arcTo.join(",") + ")");
    // A story's place is often where some filming happened too, so it is
    // drawn as a ring around the spot, which stays in sight and in reach
    // around the gold pins inside it.
    addGlowPoints("played", played, { glow: "#78b4ff", ring: "#9fd0ff", hollow: true });
    pointCards("played", played, buildPlayedPopup, function () { return ""; });
    addArcLabels(shots, played);
    return { played: played, play: function () { playArcs(); } };
  }

  // addHeading adds to end.dir the screen direction an arc leaves end in, as
  // a unit vector with north up, read a few steps along the path so a short
  // arc still gives a steady heading. atEnd says end is the path's last point.
  function addHeading(end, path, atEnd) {
    var n = path.length - 1;
    var step = Math.min(3, n);
    var from = atEnd ? path[n] : path[0];
    var to = atEnd ? path[n - step] : path[step];
    var dx = (to[0] - from[0]) * Math.cos(from[1] * Math.PI / 180);
    var dy = to[1] - from[1];
    var len = Math.sqrt(dx * dx + dy * dy);
    if (len > 0) {
      end.dir[0] += dx / len;
      end.dir[1] += dy / len;
    }
  }

  // labelAnchors returns the anchor and offset list for a label whose arcs
  // leave its point heading dir. A label sits above or below its point where
  // it can, since the camera often frames a pin near the screen's side edge.
  // A side is clear when the arcs run far enough from it that they pass the
  // label rather than through it: a wide label above or below needs a nearly
  // level arc, a label to the left or right only needs the arc to lean away.
  // Clear sides come first in the plain order, then the rest, the side the
  // arcs run straight through last. With no heading it keeps the plain order.
  function labelAnchors(dir) {
    // Each side is a MapLibre anchor, the em offset that holds the label clear
    // of the pin, the screen direction, north up, that the label lies in, and
    // the most the arcs may lean toward that direction for the side to be clear.
    var sides = [
      { anchor: "bottom", offset: [0, -1.5], toward: [0, 1], clear: 0.25 },
      { anchor: "top", offset: [0, 1.5], toward: [0, -1], clear: 0.25 },
      { anchor: "left", offset: [1.5, 0], toward: [1, 0], clear: 0.6 },
      { anchor: "right", offset: [-1.5, 0], toward: [-1, 0], clear: 0.6 }
    ];
    var len = Math.sqrt(dir[0] * dir[0] + dir[1] * dir[1]);
    var ranked = sides.map(function (side, i) {
      var dot = len > 0 ? (side.toward[0] * dir[0] + side.toward[1] * dir[1]) / len : 0;
      return { side: side, dot: dot, clear: dot <= side.clear, i: i };
    });
    ranked.sort(function (a, b) {
      if (a.clear !== b.clear) {
        return a.clear ? -1 : 1;
      }
      if (!a.clear && Math.abs(a.dot - b.dot) > 1e-6) {
        return a.dot - b.dot;
      }
      return a.i - b.i;
    });
    var out = [];
    ranked.forEach(function (r) { out.push(r.side.anchor, r.side.offset); });
    return out;
  }

  // addRipples adds a ring layer at each point that playArcs swells and fades.
  function addRipples(id, points, color) {
    map.addSource(id, {
      type: "geojson",
      data: {
        type: "FeatureCollection",
        features: points.map(function (p) {
          return { type: "Feature", properties: {}, geometry: { type: "Point", coordinates: [p.lon, p.lat] } };
        })
      }
    });
    map.addLayer({
      id: id,
      type: "circle",
      source: id,
      paint: {
        "circle-radius": 10,
        "circle-opacity": 0,
        "circle-stroke-width": 2,
        "circle-stroke-color": color,
        "circle-stroke-opacity": 0
      }
    });
  }

  // addArcLabels names both ends of the arcs on the globe: where the camera
  // was, in gold, and where the story is set, in blue. The labels keep
  // clear of each other and of the pins, and drop out when there is no room.
  function addArcLabels(shots, played) {
    var feats = [];
    shots.forEach(function (p) {
      feats.push({ type: "Feature",
        properties: { name: p.name, role: "FILMED HERE", kind: "shot", anchors: labelAnchors(p.dir) },
        geometry: { type: "Point", coordinates: [p.lon, p.lat] } });
    });
    played.forEach(function (p) {
      feats.push({ type: "Feature",
        properties: { name: p.name, role: "IN THE STORY", kind: "played", anchors: labelAnchors(p.dir) },
        geometry: { type: "Point", coordinates: [p.lon, p.lat] } });
    });
    map.addSource("arc-labels", { type: "geojson", data: { type: "FeatureCollection", features: feats } });
    map.addLayer({
      id: "arc-labels",
      type: "symbol",
      source: "arc-labels",
      minzoom: labelZoom,
      layout: {
        "text-field": ["format",
          ["get", "name"], { "text-font": ["literal", ["Noto Sans Bold"]], "font-scale": 1 },
          "\n", {},
          ["get", "role"], { "text-font": ["literal", ["Noto Sans Regular"]], "font-scale": 0.72 }],
        "text-font": ["Noto Sans Regular"],
        "text-size": 14,
        "text-letter-spacing": 0.04,
        "text-variable-anchor-offset": ["get", "anchors"],
        "text-justify": "auto",
        "symbol-sort-key": ["match", ["get", "kind"], "played", 0, 1]
      },
      paint: {
        "text-color": ["match", ["get", "kind"], "played", "#b9dcff", "#ffd889"],
        "text-halo-color": "rgba(5, 7, 14, 0.92)",
        "text-halo-width": 1.6,
        "text-opacity": 0,
        "text-opacity-transition": { duration: 900 }
      }
    });
    // Every arc end names its own place, so the street map's town names and
    // the other ends' labels keep off the pins and rings there. An unseen
    // square at each end takes part in label placement, and as the top layer
    // it is placed first, so labels that would land on it move or drop out.
    // It fits inside the labels' 1.5 em offset, so it never pushes a label
    // off its own point.
    if (!map.hasImage("arc-end-guard")) {
      map.addImage("arc-end-guard", { width: 28, height: 28, data: new Uint8Array(28 * 28 * 4) });
    }
    map.addLayer({
      id: "arc-end-guard",
      type: "symbol",
      source: "arc-labels",
      minzoom: labelZoom,
      layout: {
        "icon-image": "arc-end-guard",
        "icon-allow-overlap": true,
        "icon-ignore-placement": false
      }
    });
  }

  // arcColor returns the arc's color at a fraction of the way along it, with
  // the given opacity.
  function arcColor(f, alpha) {
    var c = arcFrom.map(function (v, i) { return Math.round(v + (arcTo[i] - v) * f); });
    return "rgba(" + c.join(",") + "," + alpha + ")";
  }

  // arcGradient returns the line gradient for the arcs drawn out to fraction
  // drawn of their length, with a pulse whose head sits at fraction pulse, or
  // no pulse when pulse is null. Behind the head the arc brightens over a
  // short tail, and the head flashes white, so the pulse reads as moving from
  // the shoot to the story.
  function arcGradient(drawn, pulse) {
    var clear = "rgba(255,255,255,0)";
    if (drawn <= 0) {
      return ["interpolate", ["linear"], ["line-progress"], 0, clear, 1, clear];
    }
    var base = 0.7;
    var tail = 0.22;
    var lit = function (f) {
      if (pulse === null || f < pulse - tail || f > pulse) {
        return arcColor(f, base);
      }
      return arcColor(f, base + (1 - base) * (f - (pulse - tail)) / tail);
    };
    var pts = [];
    var add = function (at, color) {
      if (at >= 0 && at <= drawn) {
        pts.push([at, color]);
      }
    };
    add(0, lit(0));
    if (pulse !== null) {
      [pulse - tail, pulse - tail / 2, pulse].forEach(function (m) { add(m, lit(m)); });
      if (pulse < drawn) {
        add(pulse + 0.004, "rgba(255,255,255,1)");
        add(pulse + 0.02, lit(pulse + 0.02));
      }
    }
    add(drawn, lit(drawn));
    if (drawn < 1) {
      pts.push([Math.min(1, drawn + 0.002), clear], [1, clear]);
    }
    pts.sort(function (x, y) { return x[0] - y[0]; });
    var expr = ["interpolate", ["linear"], ["line-progress"]];
    var last = -1;
    pts.forEach(function (pt) {
      if (pt[0] > last) {
        expr.push(pt[0], pt[1]);
        last = pt[0];
      }
    });
    if (expr.length < 7) {
      expr.push(1, expr[expr.length - 1]);
    }
    return expr;
  }

  // playArcs draws the arcs out from each shoot, then loops a pulse along
  // them with a ripple where it leaves and where it lands. With reduced
  // motion the arcs appear whole and still. The loop pauses while the tab is
  // hidden and picks up where it left off.
  function playArcs() {
    var setArcs = function (g) {
      map.setPaintProperty("arcs-line", "line-gradient", g);
      map.setPaintProperty("arcs-glow", "line-gradient", g);
    };
    map.setPaintProperty("arc-labels", "text-opacity", 1);
    if (reduceMotion) {
      setArcs(arcGradient(1, null));
      return;
    }
    var t = 0, last = 0, running = false;
    var ripple = function (id, r) {
      var on = r >= 0 && r < 1;
      map.setPaintProperty(id, "circle-radius", 10 + 26 * (on ? r : 0));
      map.setPaintProperty(id, "circle-stroke-opacity", on ? 0.85 * (1 - r) : 0);
    };
    var step = function (now) {
      if (document.hidden) {
        running = false;
        last = 0;
        return;
      }
      t += last ? Math.min(100, now - last) : 0;
      last = now;
      if (t < arcDrawMs) {
        var e = 1 - Math.pow(1 - t / arcDrawMs, 3);
        setArcs(arcGradient(e, e));
        ripple("shot-ripple", t / 900);
        ripple("played-ripple", -1);
      } else {
        // The head runs from a little before the shoot to a little past the
        // story place, so each pulse enters and leaves the arc whole. The
        // first landing is the drawing itself reaching the story place.
        var since = t - arcDrawMs;
        var head = -0.25 + 1.5 * ((since % arcPulseMs) / arcPulseMs);
        setArcs(arcGradient(1, head));
        ripple("shot-ripple", head < 0 ? (head + 0.25) / 0.25 : -1);
        ripple("played-ripple", head >= 1 ? (head - 1) / 0.25 : (since < 900 ? since / 900 : -1));
      }
      requestAnimationFrame(step);
    };
    var run = function () {
      if (!running && !document.hidden) {
        running = true;
        requestAnimationFrame(step);
      }
    };
    document.addEventListener("visibilitychange", run);
    run();
  }

  // greatCircle returns the points along the shortest path over the Earth
  // between two [lon, lat] points, so an arc follows the globe's curve.
  // Longitudes are unwrapped so a path over the date line does not jump.
  function greatCircle(a, b) {
    var r = Math.PI / 180;
    var lat1 = a[1] * r, lon1 = a[0] * r, lat2 = b[1] * r, lon2 = b[0] * r;
    var h = Math.pow(Math.sin((lat2 - lat1) / 2), 2) +
      Math.cos(lat1) * Math.cos(lat2) * Math.pow(Math.sin((lon2 - lon1) / 2), 2);
    var d = 2 * Math.asin(Math.min(1, Math.sqrt(h)));
    if (d === 0) {
      return [a, b];
    }
    var steps = 64;
    var pts = [];
    for (var i = 0; i <= steps; i++) {
      var f = i / steps;
      var wa = Math.sin((1 - f) * d) / Math.sin(d);
      var wb = Math.sin(f * d) / Math.sin(d);
      var x = wa * Math.cos(lat1) * Math.cos(lon1) + wb * Math.cos(lat2) * Math.cos(lon2);
      var y = wa * Math.cos(lat1) * Math.sin(lon1) + wb * Math.cos(lat2) * Math.sin(lon2);
      var z = wa * Math.sin(lat1) + wb * Math.sin(lat2);
      var lon = Math.atan2(y, x) / r;
      if (pts.length) {
        var prev = pts[pts.length - 1][0];
        while (lon - prev > 180) { lon -= 360; }
        while (lon - prev < -180) { lon += 360; }
      }
      pts.push([lon, Math.atan2(z, Math.sqrt(x * x + y * y)) / r]);
    }
    return pts;
  }

  // addGlowPoints draws points as map layers named after prefix: a soft glow
  // under a bright core, or under an open ring when colors.hollow is set, and
  // an unseen ring around each that takes the pointer and the finger, so a
  // point is as easy to touch as a button though it is drawn small. A point
  // lights up while its feature state is hot.
  function addGlowPoints(prefix, points, colors) {
    map.addSource(prefix, {
      type: "geojson",
      data: {
        type: "FeatureCollection",
        features: points.map(function (p, i) {
          return { type: "Feature", id: i, properties: {}, geometry: { type: "Point", coordinates: [p.lon, p.lat] } };
        })
      }
    });
    var hot = ["boolean", ["feature-state", "hot"], false];
    var hollow = !!colors.hollow;
    map.addLayer({
      id: prefix + "-glow",
      type: "circle",
      source: prefix,
      paint: {
        "circle-radius": hollow ? ["step", ["zoom"], ["case", hot, 26, 22], nearZoom, ["case", hot, 34, 28]] : ["case", hot, 18, 12],
        "circle-color": colors.glow,
        "circle-opacity": hollow ? ["case", hot, 0.45, 0.25] : ["case", hot, 0.8, 0.5],
        "circle-blur": 1
      }
    });
    map.addLayer({
      id: prefix + "-core",
      type: "circle",
      source: prefix,
      paint: hollow ? {
        // The ring sits outside a full-size pin, so a place that was both
        // filmed and in the story shows both marks.
        "circle-radius": ["step", ["zoom"], ["case", hot, 14, 12], nearZoom, ["case", hot, 19, 17]],
        "circle-opacity": 0,
        "circle-stroke-width": ["case", hot, 3, 2],
        "circle-stroke-color": colors.ring
      } : {
        "circle-radius": ["case", hot, 6.5, 4.5],
        "circle-color": colors.core,
        "circle-stroke-width": 1.5,
        "circle-stroke-color": colors.ring
      }
    });
    map.addLayer({
      id: prefix + "-hit",
      type: "circle",
      source: prefix,
      paint: { "circle-radius": hollow ? ["step", ["zoom"], 22, nearZoom, 28] : 20, "circle-opacity": 0 }
    });
  }

  // pointCards opens a card made by build for the point under the pointer, and
  // keeps it open while the pointer crosses onto it, so its links can be
  // clicked. A click opens the page link returns for the point, if any. A
  // touch screen has no hover, so there the first tap opens the card, a second
  // tap on the same point follows its link, and a tap on open ground closes
  // the card. The globe holds still while a card is open.
  function pointCards(prefix, points, build, link) {
    var hitLayer = prefix + "-hit";
    var touch = window.matchMedia && window.matchMedia("(hover: none)").matches;
    var popup = new maplibregl.Popup({ offset: 14, closeButton: false, focusAfterOpen: false });
    var current = -1;
    var timer = 0;
    var keep = function () { clearTimeout(timer); };
    var shut = function () {
      clearTimeout(timer);
      if (current >= 0) {
        map.setFeatureState({ source: prefix, id: current }, { hot: false });
      }
      current = -1;
      popup.remove();
      spin.pin(false);
    };
    var close = function () {
      clearTimeout(timer);
      timer = setTimeout(shut, cardGraceMs);
    };
    var open = function (i) {
      keep();
      if (i === current) {
        return;
      }
      if (current >= 0) {
        map.setFeatureState({ source: prefix, id: current }, { hot: false });
      }
      current = i;
      map.setFeatureState({ source: prefix, id: i }, { hot: true });
      spin.pin(true);
      popup.setLngLat([points[i].lon, points[i].lat]).setDOMContent(build(points[i])).addTo(map);
      var card = popup.getElement();
      if (card && !card.hasAttribute("data-hover")) {
        card.setAttribute("data-hover", "");
        card.addEventListener("mouseenter", keep);
        card.addEventListener("mouseleave", close);
      }
    };
    // A pin drawn over a ring answers for itself, so the ring under it stays quiet.
    var onPin = function (e) {
      var t = e.originalEvent && e.originalEvent.target;
      return !!(t && t.closest && t.closest(".gpin"));
    };
    map.on("mousemove", hitLayer, function (e) {
      if (onPin(e)) {
        return;
      }
      map.getCanvas().style.cursor = "pointer";
      if (!touch) {
        open(e.features[0].id);
      }
    });
    map.on("mouseleave", hitLayer, function () {
      map.getCanvas().style.cursor = "";
      if (!touch) {
        close();
      }
    });
    map.on("click", function (e) {
      if (onPin(e)) {
        return;
      }
      var hit = map.queryRenderedFeatures(e.point, { layers: [hitLayer] });
      if (!hit.length) {
        if (touch && current >= 0) {
          shut();
        }
        return;
      }
      var i = hit[0].id;
      if (touch && i !== current) {
        open(i);
        return;
      }
      var href = link(points[i]);
      if (href) {
        window.location = href;
      }
    });
  }

  // pinEntry returns a pin's filter entry: the pin and its lowercased search
  // text.
  function pinEntry(pin) {
    var hay = ((pin.film || "") + " " + (pin.name || "") + " " + (pin.role || "")).toLowerCase();
    return { pin: pin, hay: hay, match: true };
  }

  // placeMarkers drops a marker for every pin with a hover card made by build,
  // and returns filter entries pairing each marker with its lowercased search
  // text. A marker click opens the page link returns for its pin, if any.
  function placeMarkers(pins, build, link) {
    if (!map) {
      return pins.map(pinEntry);
    }
    var entries = [];
    pins.forEach(function (pin) {
      var popup = new maplibregl.Popup({ offset: 16, closeButton: false })
        .setLngLat([pin.lon, pin.lat])
        .setDOMContent(build(pin));
      var el = document.createElement("div");
      el.className = "gpin";
      var dot = document.createElement("div");
      dot.className = "gpin-dot";
      el.appendChild(dot);
      el.setAttribute("aria-label", [pin.film, pin.name].filter(Boolean).join(", "));
      var marker = new maplibregl.Marker({ element: el, anchor: "center" })
        .setLngLat([pin.lon, pin.lat])
        .setPopup(popup)
        .addTo(map);
      hoverCard(el, popup);
      var href = link(pin);
      if (href) {
        el.addEventListener("click", function () { window.location = href; });
      }
      entries.push(Object.assign(pinEntry(pin), { marker: marker, link: href }));
    });
    stacks = stacks || newStacks();
    stacks.add(entries);
    return entries;
  }

  // stacks folds the page's overlapping pins into counted piles. It is made
  // with the first pins, since a globe with none needs no stacks.
  var stacks;

  // markSize returns how wide, in screen pixels, a mark holding count pins is
  // drawn, a lone pin or a pile, at the current zoom. It matches globe.css.
  function markSize(count) {
    if (count > 1) {
      return far ? 16 : 22;
    }
    return far ? 8 : 14;
  }

  // stackSplitDeg is the spread in degrees, about ten meters, below which pins
  // sit on one spot that no zoom can pull apart, so their pile opens a list
  // instead of zooming in.
  var stackSplitDeg = 1e-4;

  // newStacks folds pins that overlap on screen into one pin with a count, so
  // a busy city reads as a number instead of a heap. Hovering a pile lists its
  // pins, and clicking it zooms in until they come apart, or opens the list
  // when they share one spot. It folds again as the globe moves and when the
  // filter changes. Pins on the far side of the globe fold only with each
  // other, since they never touch the near ones on screen.
  function newStacks() {
    var entries = [];
    var piles = {};
    var foldedAt = null;
    var foldedMs = 0;
    var queued = false;
    var fold = function () {
      foldedAt = map.getZoom();
      foldedMs = performance.now();
      var c = map.getCenter();
      var nodes = entries.filter(function (entry) { return entry.match; }).map(function (entry) {
        var pt = map.project([entry.pin.lon, entry.pin.lat]);
        return { x: pt.x, y: pt.y, near: facing(c, entry.pin), group: [entry] };
      });
      // Merge any two marks that touch on screen, a pile counting by its own
      // larger size, until none do. Each merge sits at its pins' middle.
      for (var merged = true; merged;) {
        merged = false;
        for (var i = 0; i < nodes.length; i++) {
          for (var j = i + 1; j < nodes.length; j++) {
            var a = nodes[i], b = nodes[j];
            if (a.near !== b.near) {
              continue;
            }
            var reach = (markSize(a.group.length) + markSize(b.group.length)) / 2 + 2;
            var dx = b.x - a.x, dy = b.y - a.y;
            if (dx * dx + dy * dy > reach * reach) {
              continue;
            }
            var n = a.group.length + b.group.length;
            a.x = (a.x * a.group.length + b.x * b.group.length) / n;
            a.y = (a.y * a.group.length + b.y * b.group.length) / n;
            a.group = a.group.concat(b.group);
            nodes.splice(j, 1);
            j--;
            merged = true;
          }
        }
      }
      // A pile whose pins have not changed keeps its marker, so a turning
      // globe does not rebuild it, and an open card stays open.
      var next = {};
      var hidden = {};
      nodes.forEach(function (node) {
        if (node.group.length < 2) {
          return;
        }
        var ids = node.group.map(function (entry) { return entry.id; }).sort(function (x, y) { return x - y; });
        var key = ids.join(",");
        next[key] = piles[key] || newPile(node.group);
        ids.forEach(function (id) { hidden[id] = true; });
      });
      Object.keys(piles).forEach(function (key) {
        if (!next[key]) {
          piles[key].getPopup().remove();
          piles[key].remove();
        }
      });
      piles = next;
      entries.forEach(function (entry) {
        var show = entry.match && !hidden[entry.id];
        if (!show) {
          entry.marker.getPopup().remove();
          entry.marker.getElement().classList.remove("hot");
        }
        entry.marker.getElement().style.display = show ? "" : "none";
      });
    };
    // Folding again on every frame of a move would redo the work sixty times
    // a second, so a move folds again at most five times a second, and a zoom
    // sooner once it has gone far enough to change what overlaps.
    map.on("move", function () {
      if (queued) {
        return;
      }
      var zoomed = Math.abs(map.getZoom() - foldedAt) >= 0.3;
      if (!zoomed && performance.now() - foldedMs < 200) {
        return;
      }
      queued = true;
      requestAnimationFrame(function () {
        queued = false;
        fold();
      });
    });
    map.on("moveend", fold);
    var nextId = 0;
    return {
      add: function (more) {
        more.forEach(function (entry) { entry.id = nextId++; });
        entries = entries.concat(more);
        fold();
      },
      fold: fold
    };
  }

  // facing reports whether a pin is on the half of the globe facing the
  // camera, centered on c.
  function facing(c, pin) {
    var r = Math.PI / 180;
    return Math.sin(c.lat * r) * Math.sin(pin.lat * r) +
      Math.cos(c.lat * r) * Math.cos(pin.lat * r) * Math.cos((pin.lon - c.lng) * r) >= 0;
  }

  // newPile places one counted pin for a group of overlapping pins, at their
  // middle, with a card that lists them.
  function newPile(group) {
    var lon0 = group[0].pin.lon;
    var lon = 0;
    var lat = 0;
    var bounds = new maplibregl.LngLatBounds();
    group.forEach(function (entry) {
      // Unwrapped around the first pin, so a pile on the date line stays there.
      var l = entry.pin.lon;
      while (l - lon0 > 180) { l -= 360; }
      while (l - lon0 < -180) { l += 360; }
      lon += l;
      lat += entry.pin.lat;
      bounds.extend([l, entry.pin.lat]);
    });
    lon /= group.length;
    lat /= group.length;
    var spread = Math.max(bounds.getEast() - bounds.getWest(), bounds.getNorth() - bounds.getSouth());
    var apart = spread > stackSplitDeg;
    var el = document.createElement("div");
    el.className = "gpin gpin-stack";
    var dot = document.createElement("div");
    dot.className = "gpin-dot";
    el.appendChild(dot);
    var count = document.createElement("span");
    count.className = "gpin-count";
    count.textContent = group.length > 99 ? "99+" : String(group.length);
    el.appendChild(count);
    el.setAttribute("aria-label", group.length + " pins");
    // The card opens on hover, so it leaves focus where it was rather than
    // ringing its first link.
    var popup = new maplibregl.Popup({ offset: 18, closeButton: false, maxWidth: "none", focusAfterOpen: false })
      .setLngLat([lon, lat])
      .setDOMContent(buildPilePopup(group, apart));
    var marker = new maplibregl.Marker({ element: el, anchor: "center" })
      .setLngLat([lon, lat])
      .setPopup(popup)
      .addTo(map);
    hoverCard(el, popup);
    el.addEventListener("click", function (e) {
      // The marker's own click opens the card. Zooming in replaces that.
      if (!apart) {
        return;
      }
      e.stopPropagation();
      popup.remove();
      spin.stop();
      map.fitBounds(bounds, { padding: 80, maxZoom: 17, duration: 900 });
    }, true);
    return marker;
  }

  // pileListMax is the most lines a pile's card lists before it sums up the rest.
  var pileListMax = 10;

  // buildPilePopup renders the card for a pile. On a person's globe it lists
  // each title once, with its place or how many places it has in the pile,
  // most places first. On a title's globe it lists the places. When a click
  // can pull the pins apart, a last line says so.
  function buildPilePopup(group, apart) {
    var box = document.createElement("div");
    box.className = "pin-popup pile-popup";
    var head = document.createElement("b");
    var place = group[0].pin.name;
    var onePlace = group.every(function (entry) { return entry.pin.name === place; });
    if (onePlace) {
      head.textContent = place;
    } else {
      head.textContent = group.length + (apart ? " places close together" : " places pinned at one point");
    }
    box.appendChild(head);
    var lines = [];
    var byKey = {};
    group.forEach(function (entry) {
      var pin = entry.pin;
      var title = pin.film ? pin.film + (pin.year ? " (" + pin.year + ")" : "") : "";
      var key = title ? "t|" + title + "|" + entry.link : "p|" + pin.name;
      var line = byKey[key];
      if (!line) {
        line = { title: title, link: entry.link, places: [] };
        byKey[key] = line;
        lines.push(line);
      }
      if (line.places.indexOf(pin.name) === -1) {
        line.places.push(pin.name);
      }
    });
    lines.sort(function (x, y) { return y.places.length - x.places.length; });
    var list = document.createElement("ul");
    list.className = "pile-list";
    lines.slice(0, pileListMax).forEach(function (line) {
      var li = document.createElement("li");
      if (line.title) {
        var name = document.createElement(line.link ? "a" : "span");
        if (line.link) {
          name.href = line.link;
        }
        name.className = "pile-title";
        name.textContent = line.title;
        name.title = line.title;
        li.appendChild(name);
      }
      if (!line.title || !onePlace) {
        var where = document.createElement("span");
        where.className = "pile-place";
        var spot = line.places.length > 1 ? line.places.length + " places" : line.places[0];
        where.textContent = spot;
        where.title = line.places.join(", ");
        li.appendChild(where);
      }
      list.appendChild(li);
    });
    box.appendChild(list);
    if (lines.length > pileListMax) {
      var rest = document.createElement("div");
      rest.className = "pile-more";
      var more = lines.length - pileListMax;
      rest.textContent = "And " + more + " more " + (lines[0].title ? "title" : "place") + (more === 1 ? "." : "s.");
      box.appendChild(rest);
    }
    if (apart) {
      var hint = document.createElement("div");
      hint.className = "pile-hint";
      hint.textContent = "Click to zoom in and pull them apart.";
      box.appendChild(hint);
    }
    return box;
  }

  // hoverCard opens a pin's card while the pointer is on the pin, and keeps it
  // open while the pointer crosses onto the card, so its links can be clicked.
  function hoverCard(el, popup) {
    var timer = 0;
    var keep = function () {
      clearTimeout(timer);
      spin.hold();
    };
    var close = function () {
      clearTimeout(timer);
      timer = setTimeout(function () {
        el.classList.remove("hot");
        popup.remove();
      }, cardGraceMs);
    };
    el.addEventListener("mouseenter", function () {
      keep();
      el.classList.add("hot");
      popup.addTo(map);
      clearOfOverlays(popup);
      var card = popup.getElement();
      if (card && !card.hasAttribute("data-hover")) {
        card.setAttribute("data-hover", "");
        card.addEventListener("mouseenter", keep);
        card.addEventListener("mouseleave", close);
      }
    });
    el.addEventListener("mouseleave", close);
  }

  // overlaySelectors names what floats above the map and would hide a card.
  var overlaySelectors = [".globe-panel", ".globe-bar .site-nav", ".globe-legend"];

  // cardAnchors lists the sides a card tries in turn, starting with the one
  // MapLibre picks on its own.
  var cardAnchors = [undefined, "left", "top-left", "bottom-left", "right", "top-right", "bottom-right"];

  // clearOfOverlays moves a card that opened under the person panel, the menu,
  // or the map key to the first side of its pin that none of them covers. When
  // every side is covered the card keeps MapLibre's own choice.
  function clearOfOverlays(popup) {
    var card = popup.getElement();
    var boxes = [];
    overlaySelectors.forEach(function (sel) {
      var node = document.querySelector(sel);
      if (node) {
        boxes.push(node.getBoundingClientRect());
      }
    });
    if (!card || boxes.length === 0) {
      return;
    }
    var view = { left: 0, top: 0, right: window.innerWidth, bottom: window.innerHeight };
    for (var i = 0; i < cardAnchors.length; i++) {
      popup.options.anchor = cardAnchors[i];
      popup.setLngLat(popup.getLngLat());
      var rect = card.getBoundingClientRect();
      var inView = rect.left >= view.left && rect.top >= view.top &&
        rect.right <= view.right && rect.bottom <= view.bottom;
      if (inView && !boxes.some(function (box) { return overlaps(rect, box); })) {
        return;
      }
    }
    popup.options.anchor = undefined;
    popup.setLngLat(popup.getLngLat());
  }

  // overlaps reports whether two screen rectangles share any area.
  function overlaps(a, b) {
    return a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
  }

  // westEdge returns the western edge of the narrowest band of longitude that
  // holds every pin. The band leaves out the widest empty stretch between
  // neighboring pins, so a film shot in California and Sydney frames across the
  // Pacific instead of around the rest of the world.
  function westEdge(pins) {
    var lons = pins.map(function (pin) { return pin.lon; }).sort(function (a, b) { return a - b; });
    if (lons.length < 2) {
      return -180;
    }
    var edge = lons[0];
    var widest = lons[0] + 360 - lons[lons.length - 1];
    for (var i = 1; i < lons.length; i++) {
      if (lons[i] - lons[i - 1] > widest) {
        widest = lons[i] - lons[i - 1];
        edge = lons[i];
      }
    }
    return edge;
  }

  // buildPopup renders the hover card for one pin.
  function buildPopup(pin) {
    var box = document.createElement("div");
    box.className = "pin-popup";
    var name = document.createElement("b");
    name.textContent = pin.name;
    box.appendChild(name);
    if (pin.film) {
      var film = document.createElement("div");
      film.className = "film";
      var label = pin.film + (pin.year ? " (" + pin.year + ")" : "");
      if (pin.movieUrl) {
        var link = document.createElement("a");
        link.href = pin.movieUrl;
        link.textContent = label;
        film.appendChild(link);
      } else {
        film.textContent = label;
      }
      if (pin.role) {
        film.appendChild(document.createTextNode(" · " + pin.role));
      }
      box.appendChild(film);
    }
    if (pin.played) {
      var played = document.createElement("div");
      played.className = "played";
      played.textContent = "On screen this is " + pin.played + ".";
      box.appendChild(played);
    }
    var links = document.createElement("div");
    links.className = "links";
    [["Maps ↗", pin.maps], ["Earth ↗", pin.earth]].forEach(function (pair) {
      if (!pair[1]) {
        return;
      }
      var a = document.createElement("a");
      a.href = pair[1];
      a.target = "_blank";
      a.rel = "noopener";
      a.textContent = pair[0];
      links.appendChild(a);
    });
    box.appendChild(links);
    return box;
  }

  // buildPlayedPopup renders the hover card for a place a film's story is set
  // in, naming where else the film was shot and how far away that was.
  function buildPlayedPopup(p) {
    var box = document.createElement("div");
    box.className = "pin-popup";
    var name = document.createElement("b");
    name.textContent = p.name;
    box.appendChild(name);
    var note = document.createElement("div");
    note.className = "played";
    note.textContent = "Where the story is set.";
    box.appendChild(note);
    var lead = document.createElement("div");
    lead.className = "film";
    lead.textContent = "The camera was really here:";
    box.appendChild(lead);
    box.appendChild(bulletList(p.shots.map(function (s) {
      var line = document.createElement("span");
      line.appendChild(document.createTextNode(s.name));
      var far = document.createElement("span");
      far.className = "pile-place";
      far.textContent = " · " + Math.round(s.km).toLocaleString("en-US") + " km away";
      line.appendChild(far);
      return line;
    })));
    return box;
  }

  // bulletList builds a list in a pin card, one item per line.
  function bulletList(items) {
    var list = document.createElement("ul");
    list.className = "pile-list pin-list";
    items.forEach(function (item) {
      var li = document.createElement("li");
      li.appendChild(item);
      list.appendChild(li);
    });
    return list;
  }

  // buildSpotPopup renders the hover card for one famous place on the home
  // globe: the place, a few films shot there, and the way to every one.
  function buildSpotPopup(pin) {
    var box = document.createElement("div");
    box.className = "pin-popup";
    var name = document.createElement("b");
    name.textContent = pin.name;
    box.appendChild(name);
    if (pin.films && pin.films.length) {
      box.appendChild(bulletList(pin.films.map(function (title) {
        var a = document.createElement("a");
        a.href = "/search?q=" + encodeURIComponent(title);
        a.textContent = title;
        return a;
      })));
    }
    (pin.anniversaries || []).forEach(function (line) {
      var on = document.createElement("div");
      on.className = "anniversary";
      on.textContent = line;
      box.appendChild(on);
    });
    var more = document.createElement("a");
    more.className = "more";
    more.href = pin.place;
    more.textContent = "See the films shot here →";
    box.appendChild(more);
    return box;
  }

  // setupPanelToggle wires the button that folds the person panel down to its
  // header. On a phone the panel opens folded, before the pins frame, so the
  // globe fits the screen below the header instead of below the whole panel.
  function setupPanelToggle() {
    var btn = mount.querySelector(".panel-toggle");
    if (!btn) {
      return;
    }
    var set = function (collapsed) {
      mount.classList.toggle("collapsed", collapsed);
      btn.setAttribute("aria-expanded", collapsed ? "false" : "true");
      btn.setAttribute("aria-label", collapsed ? "Show filters" : "Hide filters");
    };
    set(window.matchMedia("(max-width: 720px)").matches);
    btn.addEventListener("click", function () {
      set(!mount.classList.contains("collapsed"));
    });
  }

  // applyFilter shows only markers whose text contains the query, and updates
  // the count line.
  function applyFilter(entries, raw, countEl, data) {
    var q = (raw || "").trim().toLowerCase();
    var shown = 0;
    entries.forEach(function (entry) {
      entry.match = q === "" || entry.hay.indexOf(q) !== -1;
      if (entry.match) {
        shown++;
      }
    });
    if (stacks) {
      stacks.fold();
    }
    flat.show(entries.filter(function (entry) { return entry.match; }).map(function (entry) { return entry.pin; }));
    report(countEl, data, shown);
    listUnplaced(data.unplaced);
  }

  // report writes the pin and film tallies into the count line.
  function report(countEl, data, shown) {
    if (!countEl) {
      return;
    }
    if (!data.pins || data.pins.length === 0) {
      countEl.textContent = data.pending ? "Looking up filming places…" :
        "None of these titles has an exact filming place on record yet." + tvNote(data);
      return;
    }
    var from = data.resolved === data.titles ? data.titles : data.resolved + " of " + data.titles;
    var msg = data.pins.length + (data.pins.length === 1 ? " pin from " : " pins from ") + from + " titles";
    if (shown < data.pins.length) {
      msg = "Showing " + shown + " of " + msg;
    }
    if (data.pending) {
      msg += " · " + data.pending + " still loading";
    }
    if (data.thin) {
      msg += ". Records come from Wikidata and Wikipedia and are thin for this person." + tvNote(data);
    }
    countEl.textContent = msg;
  }

  // tvNote says why a career spent on series has few pins.
  function tvNote(data) {
    return data.mostlyTv ? " Mostly TV, and TV filming places are rarely recorded." : "";
  }

  // listUnplaced names the titles a thin globe has no pin for, so a long career
  // does not look like an empty one.
  function listUnplaced(titles) {
    var box = mount.querySelector(".globe-unplaced");
    if (!box) {
      return;
    }
    var list = box.querySelector("ul");
    list.textContent = "";
    (titles || []).forEach(function (t) {
      var item = document.createElement("li");
      var link = document.createElement("a");
      link.href = t.url;
      link.textContent = t.title;
      item.appendChild(link);
      if (t.year) {
        item.appendChild(document.createTextNode(" " + t.year));
      }
      list.appendChild(item);
    });
    box.hidden = !list.firstChild;
  }

  // noPinsNote says a title has no pins to show.
  function noPinsNote() {
    var note = document.createElement("div");
    note.className = "empty-note";
    note.textContent = "No exact filming place is on record for this one yet.";
    document.body.appendChild(note);
  }

  // frame turns the whole Earth to face the pins, then flies down to frame
  // them, or notes when there are none. A title's globe starts out facing its
  // pins and skips the turn. Moving the camera during the opening move leaves
  // it where the reader put it.
  function frame(pins, bounds, arrive) {
    spin.stop();
    var arrived = false;
    var land = function () {
      if (arrive && !arrived) {
        arrived = true;
        arrive();
      }
    };
    if (pins.length === 0) {
      if (mode === "movie") {
        noPinsNote();
      }
      return;
    }
    var focus = centroid(pins);
    // A press stops a camera flight even when it moves nothing, which used to
    // strand the globe partway down. Unless the reader goes on to move the
    // camera, the dive picks back up.
    var moved = false;
    var watch = function (e) {
      if (e.originalEvent) {
        moved = true;
      }
    };
    // A drag or pinch that begins mid-flight reports its own start rather
    // than a new move.
    var gestures = ["movestart", "dragstart", "zoomstart", "rotatestart", "pitchstart"];
    gestures.forEach(function (ev) { map.on(ev, watch); });
    // While a finger or button is still down the reader may yet drag, so the
    // call waits for the release.
    var held = false;
    var press = function () { held = true; };
    var release = function () { held = false; };
    var presses = { mousedown: press, touchstart: press, mouseup: release, touchend: release, touchcancel: release };
    Object.keys(presses).forEach(function (ev) { map.on(ev, presses[ev]); });
    var resumes = 0;
    var decide = function (cut) {
      if (held) {
        setTimeout(function () { decide(cut); }, 150);
        return;
      }
      if (cut && !moved && !arrived && !map.isMoving() && resumes < 3) {
        resumes++;
        dive(true);
        return;
      }
      finish();
    };
    var finish = function () {
      gestures.forEach(function (ev) { map.off(ev, watch); });
      Object.keys(presses).forEach(function (ev) { map.off(ev, presses[ev]); });
      land();
    };
    // aim works out the view that frames every pin. The map adds the padding
    // an earlier move left behind to any new framing, so the view is worked
    // out while there is none and kept for the way back.
    var aimed = null;
    var aim = function () {
      var kept = map.getPadding();
      if (!aimed || !(kept.top || kept.bottom || kept.left || kept.right)) {
        aimed = framing(pins, bounds);
      }
      return aimed;
    };
    var dive = function (animate) {
      var ms = animate && !reduceMotion ? diveMs : 0;
      if (!arrived) {
        var began = Date.now();
        map.once("moveend", function () {
          var cut = Date.now() - began < ms - 50;
          setTimeout(function () { decide(cut); }, 300);
        });
      }
      map.flyTo(Object.assign({ duration: ms, essential: true }, aim()));
    };
    world.home = dive;
    world.aim = aim;
    world.label();
    if (reduceMotion) {
      dive(false);
      return;
    }
    if (mode === "movie") {
      // The globe already faces the pins, so it dives at once.
      dive(true);
      return;
    }
    // Only the reader moving the camera calls off the dive. A tap or click
    // that moves nothing leaves the camera to finish.
    var cancelled = false;
    var cancel = function (e) {
      if (e.originalEvent) {
        cancelled = true;
      }
    };
    map.on("movestart", cancel);
    map.easeTo({ center: focus, zoom: worldZoom(), duration: turnMs, essential: true,
      easing: function (t) { return t < 0.5 ? 2 * t * t : 1 - Math.pow(-2 * t + 2, 2) / 2; } });
    map.once("moveend", function () {
      setTimeout(function () {
        map.off("movestart", cancel);
        if (cancelled) {
          finish();
        } else {
          dive(true);
        }
      }, 250);
    });
  }
})();

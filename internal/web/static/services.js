// services.js turns each services text box marked data-service-picker into a
// picker: a button showing the viewer's services, opening a panel of every
// streaming service in their country, as TMDB lists it, to tick, plus a box
// for any the list lacks. The text box stays, hidden, and holds the choice as
// before, comma-separated, so the scripts that read it are unchanged. The
// list comes from the server; the choice never leaves the browser.

(function () {
  "use strict";

  var prefs = window.cinatlasPrefs;
  var inputs = document.querySelectorAll("input[data-service-picker]");
  if (!prefs || !inputs.length) {
    return;
  }

  // SHOWN_LOGOS caps the logos the closed picker shows before a count.
  var SHOWN_LOGOS = 4;

  // lists maps a country to its service list, or to a pending fetch, so
  // several pickers on a page share one request.
  var lists = {};

  // load returns a promise of the region's services, most prominent first.
  function load(region) {
    var key = region || "default";
    if (!lists[key]) {
      var url = "/watch/services" + (region ? "?region=" + encodeURIComponent(region) : "");
      lists[key] = fetch(url, { headers: { Accept: "application/json" } })
        .then(function (r) {
          if (!r.ok) {
            throw new Error("status " + r.status);
          }
          return r.json();
        })
        .then(function (answer) { return answer.services || []; })
        .catch(function (err) {
          delete lists[key];
          throw err;
        });
    }
    return lists[key];
  }

  // squash reads a name as its family with spaces taken out, so "AcornTV"
  // and "Acorn TV Apple TV Channel" compare equal.
  function squash(name) {
    return prefs.family(name).replace(/ /g, "");
  }

  // tokens splits a comma-separated list into trimmed, non-empty names.
  function tokens(raw) {
    return (raw || "").split(",").map(function (s) { return s.trim(); })
      .filter(function (s) { return s.length > 0; });
  }

  // resolve sorts what the viewer named into listed services and other
  // names. A name that is a listed service, or one of its channels or tiers,
  // picks it; so does a short name that matches exactly one listed service,
  // such as "Disney" for Disney Plus. Anything else stays as typed.
  function resolve(raw, services) {
    var byFamily = {};
    services.forEach(function (s) { byFamily[squash(s.name)] = s; });
    var picked = [];
    var other = [];
    tokens(raw).forEach(function (word) {
      var hit = byFamily[squash(word)];
      if (!hit) {
        hit = closest(services.filter(function (s) { return prefs.matches(s.name, word); }), word);
      }
      if (hit) {
        if (picked.indexOf(hit) === -1) {
          picked.push(hit);
        }
      } else if (other.indexOf(word) === -1) {
        other.push(word);
      }
    });
    return { picked: picked, other: other };
  }

  // closest returns the one service a short name means. Matches on whole
  // words come first, so "Disney" means Disney Plus, not DisneyNOW. Of those,
  // it is the only one, or the one every other extends, as Amazon Prime Video
  // is to Amazon Prime Video Free. It returns null when the name is
  // ambiguous.
  function closest(near, word) {
    var whole = new RegExp("(^| )" + prefs.family(word).replace(/[.*+?^${}()|[\]\\]/g, "\\$&") +
      "( |$)");
    var words = near.filter(function (s) { return whole.test(prefs.family(s.name)); });
    if (words.length) {
      near = words;
    }
    if (near.length < 2) {
      return near[0] || null;
    }
    var base = near.reduce(function (a, b) {
      return prefs.family(b.name).length < prefs.family(a.name).length ? b : a;
    });
    var stem = prefs.family(base.name) + " ";
    var coversAll = near.every(function (s) {
      return s === base || prefs.family(s.name).indexOf(stem) === 0;
    });
    return coversAll ? base : null;
  }

  // el builds an element with a class and optional text.
  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) {
      node.className = cls;
    }
    if (text) {
      node.textContent = text;
    }
    return node;
  }

  // logo builds a service logo, or a lettered tile when it has none.
  function logo(service, cls) {
    if (service.logo) {
      var img = el("img", cls);
      img.src = service.logo;
      img.alt = "";
      img.loading = "lazy";
      img.width = 28;
      img.height = 28;
      return img;
    }
    return el("span", cls + " svc-letter", service.name.charAt(0).toUpperCase());
  }

  var count = 0;

  // picker builds the picker for one hidden text box.
  function picker(input) {
    count++;
    var id = "svc-picker-" + count;
    var services = [];
    var state = { picked: [], other: [] };
    var region = prefs.region();
    var failed = false;

    var root = el("div", "svc-picker");
    var toggle = el("button", "svc-toggle");
    toggle.type = "button";
    toggle.id = id + "-toggle";
    toggle.setAttribute("aria-expanded", "false");
    toggle.setAttribute("aria-controls", id + "-panel");
    var faces = el("span", "svc-faces");
    faces.setAttribute("aria-hidden", "true");
    var summary = el("span", "svc-summary");
    var caret = el("span", "svc-caret");
    caret.setAttribute("aria-hidden", "true");
    toggle.append(faces, summary, caret);

    var panel = el("div", "svc-panel");
    panel.id = id + "-panel";
    panel.hidden = true;
    panel.setAttribute("role", "group");
    panel.setAttribute("aria-label", "Your streaming services");
    var head = el("div", "svc-head");
    var search = el("input", "svc-search");
    search.type = "search";
    search.placeholder = "Find a service";
    search.setAttribute("aria-label", "Find a service");
    search.autocomplete = "off";
    search.spellcheck = false;
    var tally = el("span", "svc-tally");
    tally.setAttribute("aria-live", "polite");
    head.append(search, tally);
    var grid = el("div", "svc-grid");
    var empty = el("p", "svc-empty", "No service by that name here. Add it below.");
    empty.hidden = true;
    var foot = el("div", "svc-foot");
    var otherLabel = el("label", "svc-other-label", "Not listed?");
    otherLabel.htmlFor = id + "-other";
    var other = el("input", "svc-other");
    other.type = "text";
    other.id = id + "-other";
    other.placeholder = "Type any others, comma-separated";
    other.autocomplete = "off";
    other.spellcheck = false;
    var done = el("button", "svc-done", "Done");
    done.type = "button";
    foot.append(otherLabel, other, done);
    var source = el("p", "svc-source");
    panel.append(head, grid, empty, foot, source);
    root.append(toggle, panel);

    input.hidden = true;
    input.parentNode.insertBefore(root, input.nextSibling);
    var label = input.id ? document.querySelector("label[for='" + input.id + "']") : null;
    if (label) {
      label.htmlFor = toggle.id;
    }
    var labelledBy = input.getAttribute("aria-labelledby");
    if (labelledBy) {
      toggle.setAttribute("aria-labelledby", labelledBy + " " + toggle.id);
    }

    // value is the choice as the text box holds it.
    function value() {
      return state.picked.map(function (s) { return s.name; }).concat(state.other).join(", ");
    }

    // commit writes the choice to the text box and tells its listeners.
    function commit() {
      input.value = value();
      input.dispatchEvent(new Event("input", { bubbles: true }));
      input.dispatchEvent(new Event("change", { bubbles: true }));
      paintToggle();
    }

    // paintToggle shows the choice on the closed picker.
    function paintToggle() {
      faces.textContent = "";
      state.picked.slice(0, SHOWN_LOGOS).forEach(function (s) {
        faces.append(logo(s, "svc-face"));
      });
      var names = state.picked.map(function (s) { return s.name; }).concat(state.other);
      if (!names.length) {
        summary.textContent = failed ? "Type your services" : "Choose your services";
        summary.classList.add("svc-placeholder");
      } else {
        summary.classList.remove("svc-placeholder");
        summary.textContent = names.length <= 2 ? names.join(", ")
          : names.slice(0, 2).join(", ") + " +" + (names.length - 2);
      }
      toggle.title = names.join(", ");
      tally.textContent = state.picked.length ? state.picked.length + " chosen" : "";
    }

    // paintGrid draws a tile per service that matches the search.
    function paintGrid() {
      grid.textContent = "";
      var q = search.value.trim();
      var shown = 0;
      services.forEach(function (s) {
        if (q && !prefs.matches(s.name, q) && s.name.toLowerCase().indexOf(q.toLowerCase()) === -1) {
          return;
        }
        shown++;
        var tile = el("label", "svc-tile");
        var box = el("input");
        box.type = "checkbox";
        box.checked = state.picked.indexOf(s) !== -1;
        box.addEventListener("change", function () {
          var at = state.picked.indexOf(s);
          if (box.checked && at === -1) {
            state.picked.push(s);
          } else if (!box.checked && at !== -1) {
            state.picked.splice(at, 1);
          }
          commit();
        });
        tile.append(box, logo(s, "svc-logo"), el("span", "svc-name", s.name));
        grid.append(tile);
      });
      empty.hidden = shown > 0 || !q;
    }

    // sync reads the text box again, after another script changed it.
    function sync() {
      state = resolve(input.value, services);
      other.value = state.other.join(", ");
      paintToggle();
      if (!panel.hidden) {
        paintGrid();
      }
    }

    // fetchList loads the country's services and redraws.
    function fetchList() {
      var want = region;
      load(want).then(function (list) {
        if (want !== region) {
          return;
        }
        failed = false;
        services = list;
        source.textContent = list.length + " services in " + (regionName(want) || "your country") +
          ", from TMDB's daily list.";
        sync();
      }).catch(function () {
        failed = true;
        services = [];
        source.textContent = "The service list could not be loaded. Type yours below.";
        sync();
      });
    }

    // place keeps the open panel inside the window, shifting it left when the
    // picker sits too far right for its width.
    function place() {
      panel.style.left = "";
      var over = panel.getBoundingClientRect().right - (document.documentElement.clientWidth - 16);
      if (over > 0) {
        panel.style.left = -over + "px";
      }
    }

    // open shows the panel and puts the cursor in the search box.
    function open() {
      panel.hidden = false;
      place();
      toggle.setAttribute("aria-expanded", "true");
      root.classList.add("svc-open");
      paintGrid();
      if (window.matchMedia("(pointer: fine)").matches) {
        search.focus();
      }
    }

    // close hides the panel, returning focus to the button when asked.
    function close(refocus) {
      if (panel.hidden) {
        return;
      }
      panel.hidden = true;
      toggle.setAttribute("aria-expanded", "false");
      root.classList.remove("svc-open");
      search.value = "";
      if (refocus) {
        toggle.focus();
      }
    }

    window.addEventListener("resize", function () {
      if (!panel.hidden) {
        place();
      }
    });
    toggle.addEventListener("click", function () {
      if (panel.hidden) {
        open();
      } else {
        close(false);
      }
    });
    done.addEventListener("click", function () { close(true); });
    search.addEventListener("input", paintGrid);
    other.addEventListener("input", function () {
      state.other = tokens(other.value);
      commit();
    });
    document.addEventListener("click", function (e) {
      if (!root.contains(e.target)) {
        close(false);
      }
    });
    root.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && !panel.hidden) {
        e.stopPropagation();
        close(true);
      }
    });
    document.addEventListener("cinatlas:prefs", function () {
      var now = prefs.region();
      if (now !== region) {
        region = now;
        fetchList();
        return;
      }
      if (input.value !== value()) {
        sync();
      }
    });

    paintToggle();
    fetchList();
  }

  // regionName returns a country's English name, or "" when unknown.
  function regionName(code) {
    if (!code) {
      return "";
    }
    try {
      var name = new Intl.DisplayNames(["en"], { type: "region" }).of(code) || "";
      return /^(United States|United Kingdom|Netherlands|Philippines|Czech)/.test(name)
        ? "the " + name : name;
    } catch (e) {
      return code;
    }
  }

  Array.prototype.forEach.call(inputs, picker);
})();

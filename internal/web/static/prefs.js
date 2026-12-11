// prefs.js holds the two viewer preferences every page shares: the streaming
// services they pay for and the country they watch in. Both live in
// localStorage on this device only and are never sent anywhere except as the
// country in a streaming lookup.

(function () {
  "use strict";

  var SERVICES_KEY = "cinatlas.services";
  var LEGACY_FIT_SERVICES_KEY = "cinatlas-fit-services";
  var REGION_KEY = "cinatlas.region";

  // read returns a stored value, or "" when storage is empty or disabled.
  function read(key) {
    try {
      return window.localStorage.getItem(key) || "";
    } catch (e) {
      return "";
    }
  }

  // write stores a value, or clears it when empty. Storage may be disabled or
  // full; the page still works for this view.
  function write(key, value) {
    try {
      if (value) {
        window.localStorage.setItem(key, value);
      } else {
        window.localStorage.removeItem(key);
      }
    } catch (e) {
      // Nothing to do: preferences simply do not persist.
    }
  }

  // announce tells other scripts on the page that a preference changed.
  function announce() {
    try {
      document.dispatchEvent(new CustomEvent("cinatlas:prefs"));
    } catch (e) {
      // Very old browsers lack CustomEvent; pages still work without it.
    }
  }

  // validRegion reports whether code is a two-letter country code.
  function validRegion(code) {
    return /^[A-Z]{2}$/.test(code || "");
  }

  // guessRegion reads the country from the browser's language settings, such
  // as GB from en-GB, or returns "" when none names one.
  function guessRegion() {
    var langs = navigator.languages && navigator.languages.length
      ? navigator.languages : [navigator.language || ""];
    for (var i = 0; i < langs.length; i++) {
      var m = /[-_]([A-Za-z]{2})$/.exec(langs[i] || "");
      if (m) {
        return m[1].toUpperCase();
      }
    }
    return "";
  }

  // normalize lowercases a name, spells "+" as "plus", and collapses spaces,
  // so "Disney+" and "Disney Plus" compare equal.
  function normalize(name) {
    return (name || "").toLowerCase().replace(/\+/g, " plus ").split(/\s+/)
      .filter(function (w) { return w.length > 0; }).join(" ");
  }

  // SUFFIXES are the trailing words that name a way to buy a service rather
  // than the service itself: a channel sold inside another store, or a price
  // tier. Longer ones come first. The server keeps the same list.
  var SUFFIXES = ["roku premium channel", "apple tv channel", "amazon channel",
    "standard with ads", "basic with ads", "premium plus", "with ads", "premium",
    "essential", "kids"];

  // family returns the normalized name of the service a provider sells, with
  // channel and tier suffixes taken off, so "Paramount+ Amazon Channel" and
  // "Paramount Plus Premium" both read "paramount plus".
  function family(name) {
    var n = normalize(name);
    for (var stripped = true; stripped;) {
      stripped = false;
      for (var i = 0; i < SUFFIXES.length; i++) {
        var tail = " " + SUFFIXES[i];
        if (n.length > tail.length && n.slice(-tail.length) === tail) {
          n = n.slice(0, -tail.length);
          stripped = true;
          break;
        }
      }
    }
    return n;
  }

  // matches reports whether a service the viewer named matches a provider
  // name. Both are read as their family, case ignored, "+" read as "plus",
  // and the service must start at a word, so "max" matches "HBO Max" but not
  // "Cinemax", and "apple tv" does not match "Starz Apple TV Channel". The
  // server applies the same rule.
  function matches(provider, service) {
    var p = family(provider);
    var s = family(service);
    if (!s) {
      return false;
    }
    for (var at = p.indexOf(s); at !== -1; at = p.indexOf(s, at + 1)) {
      if (at === 0 || !/[a-z0-9]/.test(p.charAt(at - 1))) {
        return true;
      }
    }
    return false;
  }

  // The family fit page once kept its own services list. Fold it into the
  // shared one so both pages agree.
  if (!read(SERVICES_KEY) && read(LEGACY_FIT_SERVICES_KEY)) {
    write(SERVICES_KEY, read(LEGACY_FIT_SERVICES_KEY));
  }

  window.cinatlasPrefs = {
    // rawServices returns the services text exactly as the viewer typed it.
    rawServices: function () { return read(SERVICES_KEY); },
    // setServices stores the services text.
    setServices: function (raw) {
      write(SERVICES_KEY, (raw || "").trim() ? raw : "");
      announce();
    },
    // services returns the lowercased, non-empty service tokens.
    services: function () {
      return read(SERVICES_KEY)
        .split(",")
        .map(function (s) { return s.trim().toLowerCase(); })
        .filter(function (s) { return s.length > 0; });
    },
    // matches reports whether a named service matches a provider name.
    matches: matches,
    // family returns the service a provider name sells, normalized.
    family: family,
    // mine returns, for each service the viewer named that covers a title
    // with the given providers, the viewer's own word for it and the
    // providers it matched, so Netflix and its ad tier count once and a badge
    // reads "Prime", not a long provider name cut short.
    mine: function (providers) {
      var found = [];
      read(SERVICES_KEY).split(",").forEach(function (raw) {
        var word = raw.trim();
        if (!word) {
          return;
        }
        var hits = (providers || []).filter(function (name) { return matches(name, word); });
        if (hits.length) {
          found.push({ label: word.charAt(0).toUpperCase() + word.slice(1), providers: hits });
        }
      });
      return found;
    },
    // chosenRegion returns the country the viewer picked, or "".
    chosenRegion: function () {
      var r = read(REGION_KEY);
      return validRegion(r) ? r : "";
    },
    // region returns the picked country, else the browser's guess, else "".
    region: function () {
      return this.chosenRegion() || guessRegion();
    },
    // setRegion stores the viewer's pick.
    setRegion: function (code) {
      write(REGION_KEY, validRegion(code) ? code : "");
      announce();
    }
  };
})();

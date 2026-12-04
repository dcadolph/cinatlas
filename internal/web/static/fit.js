// Family fit profile builder. The profile lives client-side only: localStorage for
// the active profile, and a base64url payload in the p parameter for share links.
(function () {
  "use strict";

  var STORAGE_KEY = "cinatlas-fit-profile";
  // MAX_FAVORITES caps one person's favorite actors.
  var MAX_FAVORITES = 10;
  // SUGGEST_DELAY is how long typing pauses before a lookup, in milliseconds.
  var SUGGEST_DELAY = 180;

  var membersEl = document.getElementById("members");
  var template = document.getElementById("member-template");
  var builder = document.getElementById("builder");
  var servicesEl = document.getElementById("services");
  var prefs = window.cinatlasPrefs;

  function encodeProfile(profile) {
    var json = JSON.stringify(profile);
    return btoa(unescape(encodeURIComponent(json)))
      .replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  }

  function decodeProfile(param) {
    try {
      var b64 = param.replace(/-/g, "+").replace(/_/g, "/");
      var json = decodeURIComponent(escape(atob(b64)));
      var profile = JSON.parse(json);
      return profile && profile.members && profile.members.length ? profile : null;
    } catch (err) {
      return null;
    }
  }

  function addMemberRow(member) {
    var node = template.content.cloneNode(true);
    var row = node.querySelector(".member");
    if (member) {
      row.querySelector(".member-name").value = member.name || "";
      row.querySelector(".member-ceiling").value = member.ceiling || "";
      (member.hard || []).forEach(function (key) {
        var box = row.querySelector('.hard-vetoes input[value="' + key + '"]');
        if (box) {
          box.checked = true;
          var cat = box.closest(".veto-cat");
          if (cat) cat.open = true;
        }
      });
      (member.soft || []).forEach(function (genre) {
        var box = row.querySelector('.soft-vetoes input[value="' + genre + '"]');
        if (box) box.checked = true;
      });
    }
    row.querySelector(".member-remove").addEventListener("click", function () {
      row.remove();
    });
    setupFavorites(row, (member && member.fav) || []);
    membersEl.appendChild(node);
  }

  // setupFavorites wires one person's favorite actor picker: a search box that
  // suggests actors as you type, and a removable chip per chosen actor. The chosen
  // list lives on the row as favorites, read back by readProfile.
  function setupFavorites(row, initial) {
    var input = row.querySelector(".fav-input");
    var list = row.querySelector(".fav-list");
    var chips = row.querySelector(".fav-chips");
    var timer = 0;
    var pending = null;
    var options = [];
    var active = -1;
    row.favorites = [];

    function renderChips() {
      chips.textContent = "";
      row.favorites.forEach(function (fav, i) {
        var chip = document.createElement("span");
        chip.className = "fav-chip";
        chip.appendChild(document.createTextNode(fav.name));
        var remove = document.createElement("button");
        remove.type = "button";
        remove.textContent = "×";
        remove.setAttribute("aria-label", "Remove " + fav.name);
        remove.addEventListener("click", function () {
          row.favorites.splice(i, 1);
          renderChips();
        });
        chip.appendChild(remove);
        chips.appendChild(chip);
      });
      input.disabled = row.favorites.length >= MAX_FAVORITES;
      input.placeholder = input.disabled ? "That's plenty of favorites" : "Add an actor…";
    }

    function close() {
      list.hidden = true;
      list.textContent = "";
      input.setAttribute("aria-expanded", "false");
      options = [];
      active = -1;
    }

    function highlight(i) {
      active = i;
      Array.prototype.forEach.call(list.children, function (li, j) {
        li.setAttribute("aria-selected", j === i ? "true" : "false");
      });
    }

    function pick(person) {
      var known = row.favorites.some(function (fav) { return fav.id === person.id; });
      if (!known && row.favorites.length < MAX_FAVORITES) {
        row.favorites.push({ id: person.id, name: person.name });
        renderChips();
      }
      input.value = "";
      close();
      input.focus();
    }

    function show(people) {
      close();
      options = people.filter(function (p) {
        return !row.favorites.some(function (fav) { return fav.id === p.id; });
      });
      if (!options.length) {
        return;
      }
      options.forEach(function (person, i) {
        var li = document.createElement("li");
        li.setAttribute("role", "option");
        var img;
        if (person.photo) {
          img = document.createElement("img");
          img.src = person.photo;
          img.alt = "";
          img.loading = "lazy";
        } else {
          img = document.createElement("span");
          img.className = "fav-noimg";
        }
        li.appendChild(img);
        var text = document.createElement("span");
        text.appendChild(document.createTextNode(person.name));
        if (person.known) {
          var known = document.createElement("span");
          known.className = "fav-known";
          known.textContent = " · " + person.known;
          text.appendChild(known);
        }
        li.appendChild(text);
        li.addEventListener("mousedown", function (e) {
          e.preventDefault();
          pick(person);
        });
        li.addEventListener("mouseenter", function () { highlight(i); });
        list.appendChild(li);
      });
      list.hidden = false;
      input.setAttribute("aria-expanded", "true");
    }

    function lookup() {
      var q = input.value.trim();
      if (pending) {
        pending.abort();
        pending = null;
      }
      if (q.length < 2) {
        close();
        return;
      }
      pending = new AbortController();
      fetch("/people/suggest?q=" + encodeURIComponent(q), { signal: pending.signal })
        .then(function (r) { return r.ok ? r.json() : []; })
        .then(function (people) {
          if (input.value.trim() === q) {
            show(people || []);
          }
        })
        .catch(function () { /* A newer lookup replaced this one, or the network failed. */ });
    }

    input.addEventListener("input", function () {
      clearTimeout(timer);
      timer = setTimeout(lookup, SUGGEST_DELAY);
    });
    input.addEventListener("keydown", function (e) {
      if (e.key === "ArrowDown" && options.length) {
        e.preventDefault();
        highlight((active + 1) % options.length);
      } else if (e.key === "ArrowUp" && options.length) {
        e.preventDefault();
        highlight((active - 1 + options.length) % options.length);
      } else if (e.key === "Enter") {
        e.preventDefault();
        if (options.length) {
          pick(options[active >= 0 ? active : 0]);
        }
      } else if (e.key === "Escape") {
        close();
      }
    });
    input.addEventListener("blur", function () { setTimeout(close, 120); });

    initial.forEach(function (fav) {
      if (fav && fav.id && fav.name && row.favorites.length < MAX_FAVORITES) {
        row.favorites.push({ id: fav.id, name: fav.name });
      }
    });
    renderChips();
  }

  function checkedValues(row, selector) {
    return Array.prototype.map.call(
      row.querySelectorAll(selector + " input:checked"),
      function (box) { return box.value; }
    );
  }

  function readProfile() {
    var members = Array.prototype.map.call(
      membersEl.querySelectorAll(".member"),
      function (row, i) {
        return {
          name: row.querySelector(".member-name").value.trim() || "Person " + (i + 1),
          ceiling: row.querySelector(".member-ceiling").value || undefined,
          hard: checkedValues(row, ".hard-vetoes"),
          soft: checkedValues(row, ".soft-vetoes"),
          fav: row.favorites.length ? row.favorites.slice() : undefined
        };
      }
    );
    return { v: 1, members: members };
  }

  function findFilms() {
    var profile = readProfile();
    if (!profile.members.length) {
      addMemberRow(null);
      return;
    }
    localStorage.setItem(STORAGE_KEY, JSON.stringify(profile));
    prefs.setServices(servicesEl.value.trim());
    window.location.href = "/fit?" + fitParams(profile).toString();
  }

  // fitParams builds the query for a profile: the payload, plus the services
  // and the viewer's country when services are given, since the country only
  // matters for checking what those services carry.
  function fitParams(profile) {
    var params = new URLSearchParams();
    params.set("p", encodeProfile(profile));
    var services = servicesEl.value.trim();
    if (services) {
      params.set("services", services);
      var region = prefs.region();
      if (region) params.set("region", region);
    }
    return params;
  }

  function copyShareLink() {
    var profile = readProfile();
    if (!profile.members.length) return;
    var link = window.location.origin + "/fit?" + fitParams(profile).toString();
    navigator.clipboard.writeText(link).then(function () {
      var btn = document.getElementById("share");
      var label = btn.textContent;
      btn.textContent = "Copied";
      setTimeout(function () { btn.textContent = label; }, 1500);
    });
  }

  function initialProfile() {
    var fromLink = decodeProfile(builder.dataset.profile || "");
    if (fromLink) return fromLink;
    try {
      var stored = JSON.parse(localStorage.getItem(STORAGE_KEY) || "null");
      if (stored && stored.members && stored.members.length) return stored;
    } catch (err) { /* Fall through to a fresh profile. */ }
    return null;
  }

  var profile = initialProfile();
  if (profile) {
    profile.members.forEach(addMemberRow);
  } else {
    addMemberRow(null);
  }
  if (!servicesEl.value) {
    servicesEl.value = prefs.rawServices();
  }

  document.getElementById("add-member").addEventListener("click", function () {
    addMemberRow(null);
  });
  document.getElementById("find").addEventListener("click", findFilms);
  document.getElementById("share").addEventListener("click", copyShareLink);
})();

// near.js finds what was shot around the visitor. The browser asks for the
// location only after a press, here or on a link marked data-near elsewhere.
// It is rounded before it is sent, and sent in the body of a request, so it is
// in no address.

(function () {
  "use strict";

  // PRESSED marks, for one page load, that the visitor pressed a link to here.
  var PRESSED = "cinatlas.near";
  // PATIENCE is how long the browser may take to find the visitor, in
  // milliseconds.
  var PATIENCE = 15000;

  // A new tab gets no mark, since the mark stays with this one.
  document.querySelectorAll("a[data-near]").forEach(function (link) {
    link.addEventListener("click", function (event) {
      if (event.button || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
        return;
      }
      try { sessionStorage.setItem(PRESSED, "1"); } catch (e) { /* The page then waits for a press. */ }
    });
  });

  var button = document.getElementById("near-ask");
  if (!button || !navigator.geolocation || !window.fetch) {
    return;
  }
  var status = document.getElementById("near-status");
  var results = document.getElementById("near-results");
  document.getElementById("near-own").hidden = false;

  // say shows how the search is going.
  function say(line) {
    status.textContent = line;
  }

  // done frees the button and says how it went.
  function done(line) {
    button.disabled = false;
    say(line);
  }

  // tenth rounds degrees to one decimal.
  function tenth(degrees) {
    return (Math.round(degrees * 10) / 10).toFixed(1);
  }

  // look asks the server what was shot around a point and shows its answer.
  function look(position) {
    say("Looking around you.");
    fetch("/near/here", {
      method: "POST",
      body: new URLSearchParams({ lat: tenth(position.coords.latitude), lon: tenth(position.coords.longitude) })
    }).then(function (resp) {
      if ((resp.headers.get("Content-Type") || "").indexOf("text/html") !== 0) {
        throw new Error("status " + resp.status);
      }
      return resp.text();
    }).then(function (html) {
      results.innerHTML = html;
      done("");
      var heading = results.querySelector("h2");
      if (heading) {
        heading.tabIndex = -1;
        heading.focus({ preventScroll: true });
      }
      // The new cards get their streaming badges like any others.
      document.dispatchEvent(new Event("cinatlas:prefs"));
    }).catch(function () {
      done("That did not come back. Try again, or type a city.");
    });
  }

  // ask asks the browser where the visitor is.
  function ask() {
    button.disabled = true;
    say("Finding you.");
    navigator.geolocation.getCurrentPosition(look, function (err) {
      done(err.code === err.PERMISSION_DENIED ?
        "Your browser kept your location to itself. Type a city instead." :
        "Your browser could not find you. Type a city instead.");
    }, { enableHighAccuracy: false, maximumAge: 600000, timeout: PATIENCE });
  }

  button.addEventListener("click", ask);
  var pressed = null;
  try {
    pressed = sessionStorage.getItem(PRESSED);
    sessionStorage.removeItem(PRESSED);
  } catch (e) { /* No mark, so nothing is asked. */ }
  if (pressed && !location.search) {
    ask();
  }
})();

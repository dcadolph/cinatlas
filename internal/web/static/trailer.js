// trailer.js plays a title's trailer in a dialog on the page instead of
// sending the viewer off to YouTube. The player loads only on the click, from
// YouTube's privacy-enhanced domain, and is torn down when the dialog closes
// so the video stops. Without this script the button is a plain YouTube link.
(function () {
  "use strict";

  var dialog = null;
  var frameBox = null;
  var heading = null;

  // build makes the dialog once, on the first trailer click.
  function build() {
    dialog = document.createElement("dialog");
    dialog.className = "trailer-dialog";
    dialog.setAttribute("aria-label", "Trailer");
    var bar = document.createElement("div");
    bar.className = "trailer-bar";
    heading = document.createElement("span");
    heading.className = "trailer-title";
    var close = document.createElement("button");
    close.type = "button";
    close.className = "trailer-close";
    close.setAttribute("aria-label", "Close the trailer");
    close.textContent = "✕";
    close.addEventListener("click", function () { dialog.close(); });
    bar.appendChild(heading);
    bar.appendChild(close);
    frameBox = document.createElement("div");
    frameBox.className = "trailer-frame";
    dialog.appendChild(bar);
    dialog.appendChild(frameBox);
    // A click on the backdrop lands on the dialog itself, outside its box.
    dialog.addEventListener("click", function (e) {
      if (e.target === dialog) {
        dialog.close();
      }
    });
    dialog.addEventListener("close", function () { frameBox.textContent = ""; });
    document.body.appendChild(dialog);
  }

  // open plays the video with the given YouTube id.
  function open(key, title) {
    if (!dialog) {
      build();
    }
    heading.textContent = title ? title + " · trailer" : "Trailer";
    var frame = document.createElement("iframe");
    frame.src = "https://www.youtube-nocookie.com/embed/" + encodeURIComponent(key) +
      "?autoplay=1&rel=0&modestbranding=1";
    frame.title = heading.textContent;
    frame.allow = "autoplay; encrypted-media; picture-in-picture; fullscreen";
    frame.allowFullscreen = true;
    frameBox.textContent = "";
    frameBox.appendChild(frame);
    dialog.showModal();
  }

  document.querySelectorAll("[data-trailer]").forEach(function (link) {
    link.addEventListener("click", function (e) {
      if (typeof HTMLDialogElement !== "function") {
        return;
      }
      e.preventDefault();
      open(link.dataset.trailer, link.dataset.title);
    });
  });
})();

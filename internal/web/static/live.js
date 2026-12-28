// Web local: avance de una búsqueda en vivo (Server-Sent Events).
// Sin dependencias; la CSP no permite scripts inline. Sin JS, la página se
// recarga sola (<noscript>).
(function () {
  "use strict";

  var FEED_MAX = 50;
  var nf = new Intl.NumberFormat("es-AR");

  function $(root, sel) { return root.querySelector(sel); }

  // Números que se interpolan en vez de saltar (127 → 137 en ~0,6 s).
  function tween(el, to) {
    var from = Number(el.dataset.v != null ? el.dataset.v : (el.textContent || "0").replace(/\D/g, "")) || 0;
    el.dataset.v = to;
    if (from === to || matchMedia("(prefers-reduced-motion: reduce)").matches) {
      el.textContent = nf.format(to);
      return;
    }
    var start = performance.now(), dur = 600;
    function frame(now) {
      var t = Math.min(1, (now - start) / dur);
      var e = 1 - Math.pow(1 - t, 3);
      el.textContent = nf.format(Math.round(from + (to - from) * e));
      if (t < 1 && el.dataset.v == String(to)) requestAnimationFrame(frame);
    }
    requestAnimationFrame(frame);
  }

  function init() {
    var box = document.getElementById("search-status");
    if (!box || !box.dataset.events || !window.EventSource) return;
    var nowEl = $(document, "[data-now]");
    var feed = $(document, "[data-feed]");
    var wait = $(document, "[data-wait]");
    var waitText = $(document, "[data-wait-text]");
    var waitBar = $(document, "[data-wait-bar]");
    var waitTimer = null;
    var refreshing = false;

    // Trae el bloque de estado del servidor (cambió la forma: apareció el
    // total, empezaron las fichas o terminó).
    function refresh(then) {
      if (refreshing) return;
      refreshing = true;
      fetch(box.dataset.status, { credentials: "same-origin" })
        .then(function (r) { return r.text(); })
        .then(function (html) { box.innerHTML = html; })
        .catch(function () {})
        .then(function () { refreshing = false; if (then) then(); });
    }

    function shapeOf(p) {
      return p.inDetails ? "fichas" : (p.total > 0 ? "listado-total" : "listado");
    }

    function onProgress(p) {
      var tiles = $(box, "[data-shape]");
      if (!tiles || tiles.dataset.shape !== shapeOf(p)) {
        refresh();
      } else {
        box.querySelectorAll("[data-k]").forEach(function (el) {
          var k = el.dataset.k;
          if (k === "eta") {
            el.textContent = p.eta ? " · faltan " + p.eta : "";
          } else if (el.tagName === "PROGRESS") {
            el.value = p[k];
            el.textContent = p[k] + " %";
          } else if (typeof p[k] === "number") {
            tween(el, p[k]);
          }
        });
      }
      if (p.now) nowEl.textContent = p.now;
      stopWait();
    }

    function stopWait() {
      if (waitTimer) clearInterval(waitTimer);
      waitTimer = null;
      wait.hidden = true;
    }

    // Cuenta regresiva hasta el próximo pedido: siempre se ve que algo pasa.
    function onWait(w) {
      stopWait();
      var total = Math.max(1, w.until - Date.now());
      function tick() {
        var left = w.until - Date.now();
        if (left <= 0) { stopWait(); return; }
        waitText.textContent = w.reason + ": próximo pedido en " + Math.ceil(left / 1000) + " s";
        waitBar.value = Math.round(1000 * (1 - left / total));
      }
      wait.hidden = false;
      tick();
      waitTimer = setInterval(tick, 200);
    }

    function onActivity(a, at) {
      var li = document.createElement("li");
      if (a.warn) li.className = "warn";
      var time = document.createElement("time");
      time.textContent = at.toLocaleTimeString("es-AR", { hour: "2-digit", minute: "2-digit", second: "2-digit" });
      li.appendChild(time);
      li.appendChild(document.createTextNode(" " + a.text));
      feed.insertBefore(li, feed.firstChild);
      while (feed.children.length > FEED_MAX) feed.removeChild(feed.lastChild);
    }

    var es = new EventSource(box.dataset.events);
    es.addEventListener("progress", function (e) { onProgress(JSON.parse(e.data)); });
    es.addEventListener("wait", function (e) { onWait(JSON.parse(e.data)); });
    es.addEventListener("activity", function (e) { var a = JSON.parse(e.data); onActivity(a, new Date(a.at || Date.now())); });
    es.addEventListener("done", function (e) {
      // Sin cerrar, EventSource reconectaría para siempre.
      es.close();
      stopWait();
      var d = JSON.parse(e.data);
      if (d.redirect) { location.href = d.redirect; return; }
      refresh(function () {
        document.querySelectorAll("[data-live-hide]").forEach(function (el) { el.hidden = true; });
      });
    });
  }

  document.addEventListener("DOMContentLoaded", init);
})();

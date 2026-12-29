// Portero: comportamiento mínimo (la CSP no permite scripts inline).
(function () {
  "use strict";

  // Chart.js pesa: se baja recién cuando la página trae un gráfico.
  var chartSrc = document.currentScript ? document.currentScript.dataset.libGraficos : "";
  var chartLoad = null;
  function withChart(done) {
    if (window.Chart) { done(); return; }
    if (!chartSrc) return;
    if (!chartLoad) {
      chartLoad = new Promise(function (resolve) {
        var s = document.createElement("script");
        s.src = chartSrc;
        s.onload = resolve;
        document.head.appendChild(s);
      });
    }
    chartLoad.then(done);
  }

  // Con scripts, los filtros de Explorar se abren a pedido en pantallas chicas.
  document.documentElement.classList.add("js");
  function syncFiltros() {
    var panel = document.getElementById("filtros");
    if (!panel) return;
    var open = panel.classList.contains("is-open");
    document.querySelectorAll("[data-toggle-filtros]").forEach(function (b) {
      b.setAttribute("aria-expanded", open ? "true" : "false");
    });
  }
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-toggle-filtros]");
    if (!b) return;
    var panel = document.getElementById("filtros");
    if (!panel) return;
    panel.classList.toggle("is-open");
    syncFiltros();
  });

  // Gráficos: <canvas data-chart='{"title","labels","format","prefix","datasets":[{label,values,style,color}]}'>
  function css(name) {
    return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  }
  function fmt(v) {
    return Math.round(v).toLocaleString("es-AR");
  }
  function alpha(color, a) {
    // #rrggbb → rgba
    var m = /^#?([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(color);
    if (!m) return color;
    return "rgba(" + parseInt(m[1], 16) + "," + parseInt(m[2], 16) + "," + parseInt(m[3], 16) + "," + a + ")";
  }
  function dataset(d, colors) {
    var c = colors[d.color] || colors.accent;
    var base = { label: d.label, data: d.values, borderColor: c, backgroundColor: c, borderWidth: 2,
      pointRadius: 2, spanGaps: false, order: 1 };
    switch (d.style) {
      case "step":
        return Object.assign(base, { type: "line", stepped: "before", pointRadius: 3 });
      case "band-low":
        return Object.assign(base, { type: "line", borderWidth: 0, pointRadius: 0, fill: false, order: 3 });
      case "band-high":
        return Object.assign(base, { type: "line", borderWidth: 0, pointRadius: 0, fill: "-1",
          backgroundColor: alpha(c, 0.15), order: 3 });
      case "bar":
        return Object.assign(base, { type: "bar", backgroundColor: alpha(c, 0.55), borderWidth: 0, order: 2 });
    }
    return Object.assign(base, { type: "line", tension: 0 });
  }
  // Dispersión: {"kind":"scatter","x_label","y_label","prefix","datasets":[{label,color,radius,points:[{x,y,label}]}]}
  function scatter(el, spec, colors, grid, text) {
    var money = function (v) { return (spec.prefix ? spec.prefix + " " : "") + fmt(v); };
    return new window.Chart(el, {
      type: "scatter",
      data: { datasets: spec.datasets.map(function (d) {
        var c = colors[d.color] || colors.accent;
        return { label: d.label, data: d.points, pointRadius: d.radius, pointHoverRadius: d.radius + 2,
          backgroundColor: d.color === "accent" ? c : alpha(c, 0.55), borderColor: c, borderWidth: 1 };
      }) },
      options: {
        responsive: true, maintainAspectRatio: false, animation: false,
        plugins: {
          legend: { labels: { color: text, boxWidth: 12 } },
          tooltip: { callbacks: { label: function (c) {
            var p = c.raw;
            return (p.label ? p.label + ": " : "") + fmt(p.x) + " " + spec.x_label + " · " + money(p.y);
          } } }
        },
        scales: {
          x: { grid: { color: grid }, title: { display: true, text: spec.x_label, color: text }, ticks: { color: text, callback: fmt } },
          y: { grid: { color: grid }, title: { display: true, text: spec.y_label, color: text }, ticks: { color: text, callback: fmt } }
        }
      }
    });
  }

  // Instancias de Chart.js: al imprimir se redibujan al ancho de la hoja.
  var charts = [];
  function resizeCharts() { charts.forEach(function (c) { c.resize(); }); }
  window.addEventListener("beforeprint", resizeCharts);
  window.addEventListener("afterprint", resizeCharts);

  function initCharts(root) {
    if (!root.querySelector("canvas[data-chart]")) return;
    withChart(function () { drawCharts(root); });
  }
  function drawCharts(root) {
    window.Chart.defaults.font.family = css("--font");
    root.querySelectorAll("canvas[data-chart]").forEach(function (el) {
      if (el.dataset.ready) return;
      el.dataset.ready = "1";
      var spec = JSON.parse(el.dataset.chart);
      var colors = { accent: css("--accent"), muted: css("--muted"), down: css("--down"), up: css("--up"),
        s1: css("--series-1"), s2: css("--series-2"), s3: css("--series-3"), s4: css("--series-4") };
      var grid = css("--border"), text = css("--muted");
      if (spec.kind === "scatter") { charts.push(scatter(el, spec, colors, grid, text)); return; }
      var money = spec.format === "money", pct = spec.format === "pct";
      var tick = pct ? function (v) { return fmt(v) + " %"; } : fmt;
      var hasBand = spec.datasets.some(function (d) { return d.style === "band-high"; });
      var dense = spec.labels.length > 40; // muchos puntos: marcadores solo al pasar el mouse
      charts.push(new window.Chart(el, {
        data: { labels: spec.labels, datasets: spec.datasets.map(function (d) {
          var ds = dataset(d, colors);
          if (dense && ds.type === "line") { ds.pointRadius = 0; ds.pointHoverRadius = 4; }
          return ds;
        }) },
        options: {
          responsive: true, maintainAspectRatio: false, animation: false,
          interaction: { mode: "index", intersect: false },
          plugins: {
            legend: { display: spec.datasets.length > 1 && !hasBand, labels: { color: text, boxWidth: 12 } },
            tooltip: { callbacks: { label: function (c) {
              if (c.parsed.y == null) return null;
              if (pct) return c.dataset.label + ": " + c.parsed.y.toFixed(1).replace(".", ",") + " %";
              return c.dataset.label + ": " + (money && spec.prefix ? spec.prefix + " " : "") + fmt(c.parsed.y);
            } } }
          },
          scales: {
            x: { grid: { color: grid }, ticks: { color: text, maxRotation: 0, autoSkipPadding: 12 } },
            y: { grid: { color: grid }, beginAtZero: !money, max: pct ? 100 : undefined, ticks: { color: text, callback: tick } }
          }
        }
      }));
    });
  }

  // "Imprimir / PDF" y "Copiar" (la CSP no deja onclick inline).
  document.addEventListener("click", function (e) {
    var p = e.target.closest && e.target.closest("[data-print]");
    if (p) { window.print(); return; }
    var c = e.target.closest && e.target.closest("[data-copy]");
    if (!c) return;
    var input = document.querySelector(c.dataset.copy);
    if (!input) return;
    input.select();
    var done = function () {
      var old = c.textContent;
      c.textContent = "Copiado";
      setTimeout(function () { c.textContent = old; }, 1500);
    };
    if (navigator.clipboard) navigator.clipboard.writeText(input.value).then(done, function () {});
    else { document.execCommand("copy"); done(); }
  });

  // Filtro de texto para listas de checkboxes largas (barrios).
  document.addEventListener("input", function (e) {
    var id = e.target.dataset && e.target.dataset.filterList;
    if (!id) return;
    var q = e.target.value.toLowerCase().normalize("NFD").replace(/[̀-ͯ]/g, "");
    document.querySelectorAll("#" + id + " label").forEach(function (l) {
      var t = l.textContent.toLowerCase().normalize("NFD").replace(/[̀-ͯ]/g, "");
      l.hidden = q !== "" && t.indexOf(q) < 0;
    });
  });

  // Cambiar la operación recarga la página entera (tipos y barrios dependen de ella).
  document.addEventListener("change", function (e) {
    if (!e.target.hasAttribute || !e.target.hasAttribute("data-reload-form")) return;
    var form = e.target.form;
    var params = new URLSearchParams();
    params.set(e.target.name, e.target.value);
    var edit = form.querySelector("input[name=editar]");
    if (edit) params.set("editar", edit.value);
    window.location.href = form.getAttribute("action") + "?" + params.toString();
  }, true);

  // Selects que navegan (cada option es una URL).
  document.addEventListener("change", function (e) {
    if (e.target.hasAttribute && e.target.hasAttribute("data-nav-select")) {
      window.location.href = e.target.value;
    }
  });

  // "Volver" usa el historial si hay.
  document.addEventListener("click", function (e) {
    var a = e.target.closest && e.target.closest("a[data-back]");
    if (a && window.history.length > 1) {
      e.preventDefault();
      window.history.back();
    }
  });

  // Alto de la franja de filtros aplicados: los títulos de la tabla se
  // pegan justo debajo, tenga una línea de filtros o varias.
  var franja = window.ResizeObserver ? new ResizeObserver(medirFranja) : null;
  function medirFranja() {
    var el = document.querySelector(".aplicados");
    document.documentElement.style.setProperty("--aplicados-h", (el ? el.offsetHeight : 0) + "px");
  }
  function seguirFranja() {
    if (franja) {
      franja.disconnect();
      var el = document.querySelector(".aplicados");
      if (el) franja.observe(el);
    }
    medirFranja();
  }

  document.addEventListener("DOMContentLoaded", function () { initCharts(document); seguirFranja(); });
  document.addEventListener("htmx:afterSwap", function (e) { initCharts(e.target); syncFiltros(); seguirFranja(); });
})();

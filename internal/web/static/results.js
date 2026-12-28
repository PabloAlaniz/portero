// Web local: tablero de resultados de una búsqueda.
// Los datos vienen en <script type="application/json" id="dash-data"> y todo
// se calcula acá: filtrar recalcula KPIs, gráficos y tablas al instante.
// Sin dependencias además de Chart.js; la CSP no permite scripts ni estilos
// inline, así que nada de style="" (clases y atributos hidden).
(function () {
  "use strict";

  var src = document.getElementById("dash-data");
  var root = document.getElementById("dash");
  if (!src || !root) return;
  var DATA = JSON.parse(src.textContent);
  var META = DATA.meta, ITEMS = DATA.items;
  var RENT = META.op === "alquiler" || META.op === "alquiler-temporal";
  var DEAL = -0.2; // 20 % debajo de la mediana de su grupo = oferta
  var MIN_STATS = 8; // menos avisos que esto: sin gráficos estadísticos
  var PAGE = 50;
  var ROOM_KEYS = ["1", "2", "3", "4", "5+"];
  var FX_KEY = "portero.fx";
  var MIXED = ITEMS.some(function (it) { return it.c && it.c !== ITEMS[0].c; }); // hay que convertir

  // ---------- utilidades ----------
  var nf0 = new Intl.NumberFormat("es-AR", { maximumFractionDigits: 0 });
  var nfc = new Intl.NumberFormat("es-AR", { notation: "compact", maximumFractionDigits: 1 });
  function $(sel, el) { return (el || document).querySelector(sel); }
  function $$(sel, el) { return Array.prototype.slice.call((el || document).querySelectorAll(sel)); }
  function css(name) { return getComputedStyle(document.documentElement).getPropertyValue(name).trim(); }
  function fold(s) { return (s || "").toLowerCase().normalize("NFD").replace(/[̀-ͯ]/g, ""); }
  function esc(s) {
    return String(s == null ? "" : s).replace(/[&<>"']/g, function (c) {
      return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c];
    });
  }
  // avisoPath: la clave de un aviso es "fuente/id" (p. ej. zonaprop/123).
  function avisoPath(key) { return "/aviso/" + String(key).split("/").map(encodeURIComponent).join("/"); }
  function sym(cur) { return cur === "USD" ? "US$" : "$"; }
  var nf1 = new Intl.NumberFormat("es-AR", { maximumFractionDigits: 1 });
  function money(v, cur) { return v > 0 ? sym(cur || S.cur) + "\u00a0" + (v < 100 ? nf1 : nf0).format(v) : "–"; }
  function moneyC(v, cur) { return v > 0 ? sym(cur || S.cur) + "\u00a0" + (v < 1000 ? nf0 : nfc).format(v) : "–"; }
  function pct(v, digits) {
    var s = (v * 100).toFixed(digits == null ? 0 : digits).replace(".", ",");
    return (v > 0 ? "+" : v < 0 ? "−" : "") + s.replace("-", "") + " %";
  }
  function quantile(sorted, q) {
    if (!sorted.length) return NaN;
    var pos = (sorted.length - 1) * q, lo = Math.floor(pos), hi = Math.ceil(pos);
    return sorted[lo] + (sorted[hi] - sorted[lo]) * (pos - lo);
  }
  function sortedOf(arr, f) {
    var out = [];
    arr.forEach(function (x) { var v = f(x); if (v > 0 && isFinite(v)) out.push(v); });
    return out.sort(function (a, b) { return a - b; });
  }
  function median(arr, f) { return quantile(sortedOf(arr, f), 0.5); }
  // Con precios redondos hay avisos justo en el umbral: la tolerancia evita
  // que cambiar de moneda (un redondeo distinto) los saque o los meta.
  function isDeal(it) { return it.score != null && it.score <= DEAL + 1e-9; }
  function roomKey(r) { return !r ? "" : r >= 5 ? "5+" : String(r); }
  function roomLabel(k) { return k === "1" ? "1 amb." : k ? k + " amb." : "s/d"; }
  function short(s, n) { s = s || ""; return s.length > n ? s.slice(0, n - 1) + "…" : s; }
  function itemName(it) { return it.t || it.a || "Aviso " + it.id; }
  // num redondea para el CSV (punto decimal, sin separador de miles).
  function num(v, d) {
    if (v == null || !isFinite(v)) return "";
    var f = Math.pow(10, d == null ? 2 : d);
    return Math.round(v * f) / f; // número: csvCell no lo toma como fórmula
  }
  function storeGet(k) { try { return localStorage.getItem(k); } catch (e) { return null; } }
  function storeSet(k, v) { try { localStorage.setItem(k, v); } catch (e) { /* sin storage */ } }

  // ---------- estado (va en el hash para compartir/volver) ----------
  var DEFAULTS = { tab: "resumen", q: "", rooms: [], pmin: "", pmax: "", amin: "", amax: "",
    cur: META.cur, fx: Number(storeGet(FX_KEY)) || META.fx, exp: false, out: true, del: true };
  var S = Object.assign({}, DEFAULTS);
  function readHash() {
    var h = new URLSearchParams(location.hash.slice(1));
    if (h.get("tab")) S.tab = h.get("tab");
    ["q", "pmin", "pmax", "amin", "amax"].forEach(function (k) { if (h.has(k)) S[k] = h.get(k); });
    if (h.get("r")) S.rooms = h.get("r").split(",");
    if (h.get("cur") === "ARS" || h.get("cur") === "USD") S.cur = h.get("cur");
    if (Number(h.get("fx")) > 0) S.fx = Number(h.get("fx"));
    if (h.has("exp")) S.exp = h.get("exp") === "1";
    if (h.has("out")) S.out = h.get("out") === "1";
    if (h.has("del")) S.del = h.get("del") === "1";
  }
  function writeHash() {
    var h = new URLSearchParams();
    if (S.tab !== DEFAULTS.tab) h.set("tab", S.tab);
    ["q", "pmin", "pmax", "amin", "amax"].forEach(function (k) { if (S[k]) h.set(k, S[k]); });
    if (S.rooms.length) h.set("r", S.rooms.join(","));
    if (S.cur !== DEFAULTS.cur) h.set("cur", S.cur);
    if (S.fx !== META.fx) h.set("fx", S.fx);
    if (S.exp) h.set("exp", "1");
    if (!S.out) h.set("out", "0");
    if (!S.del) h.set("del", "0");
    var s = h.toString();
    history.replaceState(null, "", s ? "#" + s : location.pathname + location.search);
  }
  function activeFilters() {
    var n = 0;
    if (S.q) n++;
    if (S.rooms.length) n++;
    if (S.pmin || S.pmax) n++;
    if (S.amin || S.amax) n++;
    if (S.exp) n++;
    if (!S.out) n++;
    if (!S.del) n++;
    return n;
  }

  // ---------- derivados (dependen de moneda, TC y expensas) ----------
  function conv(v, from) {
    if (!(v > 0)) return 0;
    from = from || "ARS";
    if (from === S.cur) return v;
    return S.cur === "USD" ? v / S.fx : v * S.fx;
  }
  var REF = {}; // mediana de $/m² por grupo de ambientes (búsqueda entera)
  function derive() {
    ITEMS.forEach(function (it) {
      it.price = conv(it.p, it.c);
      it.expC = conv(it.e, it.ec);
      it.cost = it.price > 0 ? it.price + (S.exp && RENT ? it.expC : 0) : 0;
      it.ppm2 = it.cost > 0 && it.m2 > 0 ? it.cost / it.m2 : 0;
      it.rk = roomKey(it.r);
      it.drop = it.p0 > 0 && it.p > 0 && it.p < it.p0 ? it.p / it.p0 - 1 : 0;
      it.vpd = it.v != null && it.d != null ? it.v / Math.max(it.d, 1) : null;
      it.isNew = META.runs > 1 && META.last_run && it.fs >= META.last_run;
      it.outlier = "";
      it.score = null;
    });
    // Atípicos: fuera de 1,5 × IQR en escala logarítmica (de $/m², o del
    // precio si falta la superficie). Suelen ser moneda o venta mal cargadas.
    var live = ITEMS.filter(function (it) { return !it.del && it.cost > 0; });
    function fence(f) {
      var xs = sortedOf(live, f).map(Math.log);
      var q1 = quantile(xs, 0.25), q3 = quantile(xs, 0.75), k = 1.5 * (q3 - q1);
      return [Math.exp(q1 - k), Math.exp(q3 + k)];
    }
    if (live.length >= MIN_STATS) {
      var fm = fence(function (it) { return it.ppm2; }), fp = fence(function (it) { return it.cost; });
      live.forEach(function (it) {
        var v = it.ppm2 || it.cost, f = it.ppm2 ? fm : fp, what = it.ppm2 ? "precio por m²" : "precio";
        if (v < f[0]) it.outlier = what + " demasiado bajo";
        else if (v > f[1]) it.outlier = what + " demasiado alto";
      });
    }
    // Referencia para el score de oferta: mediana de su grupo de ambientes
    // (si el grupo tiene menos de 5 avisos, la de toda la búsqueda).
    // Con varios barrios, el grupo es ambientes × barrio (Retiro no se
    // compara con Puerto Madero); si es chico, ambientes; si no, todo.
    var base = live.filter(function (it) { return !it.outlier && it.ppm2 > 0; });
    var perM2 = function (it) { return it.ppm2; };
    var multi = META.hoods.length > 1;
    var groups = {};
    base.forEach(function (it) {
      (groups[it.rk] = groups[it.rk] || []).push(it);
      if (multi) (groups[it.rk + "|" + it.b] = groups[it.rk + "|" + it.b] || []).push(it);
    });
    REF = { all: median(base, perM2) };
    Object.keys(groups).forEach(function (k) { if (groups[k].length >= 5) REF[k] = median(groups[k], perM2); });
    ITEMS.forEach(function (it) {
      var hk = it.rk + "|" + it.b, ref, label;
      if (multi && it.rk && REF[hk]) { ref = REF[hk]; label = roomLabel(it.rk) + " en " + it.b; }
      else if (it.rk && REF[it.rk]) { ref = REF[it.rk]; label = roomLabel(it.rk); }
      else { ref = REF.all; label = "la búsqueda"; }
      if (it.ppm2 > 0 && ref > 0 && !it.outlier) it.score = it.ppm2 / ref - 1;
      it.refLabel = label;
      it.ref = ref > 0 ? ref : 0;
    });
  }

  function filtered() {
    var q = fold(S.q), pmin = Number(S.pmin) || 0, pmax = Number(S.pmax) || Infinity,
      amin = Number(S.amin) || 0, amax = Number(S.amax) || Infinity;
    return ITEMS.filter(function (it) {
      if (S.del && it.del) return false;
      if (S.out && it.outlier) return false;
      if (S.rooms.length && S.rooms.indexOf(it.rk) < 0) return false;
      if ((pmin || pmax < Infinity) && !(it.cost >= pmin && it.cost <= pmax)) return false;
      if ((amin || amax < Infinity) && !(it.m2 >= amin && it.m2 <= amax)) return false;
      if (q && fold(it.t + " " + it.a + " " + it.pub + " " + it.b).indexOf(q) < 0) return false;
      return true;
    });
  }
  // Para estadísticas: con precio y sin atípicos (aunque se muestren).
  function statSet(F) { return F.filter(function (it) { return it.cost > 0 && !it.outlier; }); }

  // ---------- gráficos ----------
  var charts = {};
  function colors() {
    return { accent: css("--accent"), muted: css("--muted"), text: css("--text"), grid: css("--border"),
      surface: css("--surface"), down: css("--down"), up: css("--up"),
      s: [css("--series-1"), css("--series-2"), css("--series-3"), css("--series-4"), css("--series-5")] };
  }
  function alpha(color, a) {
    var m = /^#?([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(color);
    return m ? "rgba(" + parseInt(m[1], 16) + "," + parseInt(m[2], 16) + "," + parseInt(m[3], 16) + "," + a + ")" : color;
  }
  function draw(id, cfg) {
    if (charts[id]) { charts[id].destroy(); delete charts[id]; }
    var el = document.getElementById(id);
    if (!el || !window.Chart) return;
    cfg.options = Object.assign({ responsive: true, maintainAspectRatio: false, animation: false }, cfg.options || {});
    charts[id] = new window.Chart(el, cfg);
  }
  function axes(c, o) {
    o = o || {};
    function ax(extra) {
      return Object.assign({ grid: { color: c.grid }, border: { display: false }, ticks: { color: c.muted } }, extra || {});
    }
    return { x: ax(o.x), y: ax(o.y) };
  }
  // Etiquetas del eje de categorías en barras horizontales: cortas en el
  // teléfono para que las barras tengan lugar (el nombre entero va en el tooltip).
  function axisLabel(v) {
    var l = this.getLabelForValue(v);
    return this.chart.width < 520 ? short(l, 16) : l;
  }
  function legendOff() { return { legend: { display: false } }; }
  var TOOLTIP = { padding: 10, cornerRadius: 6, displayColors: true, boxPadding: 4 };

  // Figura: título, lienzo y tabla con los datos (accesible, sin color).
  var FIGDATA = {}, FIGTITLE = {}, TABLEDATA = {};
  function figure(id, title, opts) {
    opts = opts || {};
    FIGTITLE[id] = title;
    return '<figure class="chart dash-chart' + (opts.wide ? " chart-wide" : "") + (opts.tall ? " chart-tall" : "") + '">' +
      '<figcaption><span class="fig-title">' + esc(title) + '</span>' +
      (opts.note ? '<span class="fig-note">' + opts.note + "</span>" : "") + "</figcaption>" +
      '<div class="canvas-box"><canvas id="' + id + '" role="img" aria-label="' + esc(title) + '"></canvas></div>' +
      (opts.legend ? '<ul class="legend" id="' + id + '-legend"></ul>' : "") +
      '<div class="fig-tools"><details class="fig-data"><summary>Ver datos</summary><div id="' + id + '-table"></div></details>' +
      '<button type="button" class="linkish fig-csv" data-csv="' + id + '">Descargar CSV</button></div>' +
      "</figure>";
  }
  // figTable muestra la tabla "Ver datos" (rows, ya formateadas) y guarda los
  // datos crudos para el CSV (csvHead/csvRows: números sin formato y, si
  // conviene, más filas que las que se ven).
  function figTable(id, head, rows, csvHead, csvRows) {
    FIGDATA[id] = { title: FIGTITLE[id] || id, head: csvHead || head, rows: csvRows || rows };
    var el = document.getElementById(id + "-table");
    if (!el) return;
    el.innerHTML = '<table class="data data-compact"><thead><tr>' + head.map(function (h, i) {
      return "<th scope=\"col\"" + (i ? ' class="num"' : "") + ">" + esc(h) + "</th>";
    }).join("") + "</tr></thead><tbody>" + rows.map(function (r) {
      return "<tr>" + r.map(function (v, i) { return i ? '<td class="num">' + esc(v) + "</td>" : "<td>" + esc(v) + "</td>"; }).join("") + "</tr>";
    }).join("") + "</tbody></table>";
  }
  function legend(id, entries) {
    var el = document.getElementById(id + "-legend");
    if (!el) return;
    el.innerHTML = entries.map(function (e) {
      return '<li><span class="swatch ' + e.cls + '"></span>' + esc(e.label) +
        ' <span class="legend-val">' + esc(e.value) + "</span></li>";
    }).join("");
  }
  function emptyNote(msg) { return '<p class="dash-empty">' + msg + "</p>"; }

  // ---------- tablas ----------
  function thumb(it) {
    return it.ph ? '<img class="thumb" src="' + esc(it.ph) + '" alt="" loading="lazy" referrerpolicy="no-referrer">' :
      '<span class="thumb thumb-empty"></span>';
  }
  function titleCell(it, sub) {
    return '<th scope="row"><div class="cell-title">' + thumb(it) + '<span><a href="' + esc(avisoPath(it.id)) + '">' +
      esc(short(itemName(it), 70)) + '</a><span class="sub">' + esc(sub != null ? sub : it.a || "") + "</span></span></div></th>";
  }
  function vsBadge(it) {
    if (it.score == null) return '<span class="muted">–</span>';
    var cls = isDeal(it) ? "vs-deal" : it.score < 0 ? "vs-below" : "vs-above";
    return '<span class="vs ' + cls + '" title="vs. mediana de ' + esc(it.refLabel) + '">' + pct(it.score) + "</span>";
  }
  // Botón para bajar una tabla de avisos (todos los de la lista, no solo
  // las filas visibles) con las mismas columnas que "Exportar CSV".
  function tableCSV(id, title, items) {
    TABLEDATA[id] = { title: title, items: items };
    return items.length ? '<button type="button" class="linkish no-print" data-csv-table="' + id + '">Descargar CSV</button>' : "";
  }
  var PRINT_TABLE = 15;
  function miniTable(cols, rows, empty) {
    if (!rows.length) return emptyNote(empty);
    var more = "";
    if (PRINTING && rows.length > PRINT_TABLE) {
      more = '<p class="muted small print-more">En el informe van los primeros ' + PRINT_TABLE + "; el resto está en el CSV.</p>";
      rows = rows.slice(0, PRINT_TABLE);
    }
    return more + '<div class="table-wrap"><table class="data"><thead><tr>' + cols.map(function (c) {
      return '<th scope="col"' + (c.num ? ' class="num"' : "") + ">" + c.h + "</th>";
    }).join("") + "</tr></thead><tbody>" + rows.map(function (it) {
      return "<tr" + (it.del ? ' class="row-delisted"' : "") + ">" + cols.map(function (c) {
        var v = c.f(it);
        return c.row ? v : "<td" + (c.num ? ' class="num"' : "") + ">" + v + "</td>";
      }).join("") + "</tr>";
    }).join("") + "</tbody></table></div>";
  }
  var COL = {
    title: { h: "Aviso", row: true, f: function (it) { return titleCell(it); } },
    rooms: { h: "Amb.", num: true, f: function (it) { return it.r || "–"; } },
    m2: { h: "m²", num: true, f: function (it) { return it.m2 ? nf0.format(it.m2) : "–"; } },
    cost: { h: "Precio", num: true, f: function (it) {
      return money(it.cost) + (it.c && it.c !== S.cur ? '<span class="sub">' + money(it.p, it.c) + "</span>" : "");
    } },
    ppm2: { h: "Por m²", num: true, f: function (it) { return money(it.ppm2); } },
    vs: { h: "vs. mediana", num: true, f: vsBadge },
    pub: { h: "Anunciante", f: function (it) { return esc(short(it.pub, 28)) || '<span class="muted">–</span>'; } }
  };

  // ---------- pestañas ----------
  var F = [], ST = [];
  var dirty = {};
  var PANELS = {
    resumen: renderResumen, ofertas: renderOfertas, comparar: renderComparar,
    demanda: renderDemanda, listado: renderListado
  };

  function renderTiles() {
    var el = $("#tiles");
    var n = F.length, total = ITEMS.filter(function (it) { return !S.del || !it.del; }).length;
    var withM2 = ST.filter(function (it) { return it.ppm2 > 0; });
    var drops = F.filter(function (it) { return it.drop < 0; }).length;
    var deals = F.filter(function (it) { return it.score != null && isDeal(it); }).length;
    var tiles = [
      ["Avisos", nf0.format(n), n === total ? "todos los de la búsqueda" : "de " + nf0.format(total)],
      ["Precio mediano", money(median(ST, function (it) { return it.cost; })), (S.exp && RENT ? "con expensas · " : "") + "la mitad entre " +
        moneyC(quantile(sortedOf(ST, function (it) { return it.cost; }), 0.25)) + " y " +
        moneyC(quantile(sortedOf(ST, function (it) { return it.cost; }), 0.75)) + (MIXED ? " · TC $ " + nf0.format(S.fx) : "")],
      ["Precio por m²", money(median(withM2, function (it) { return it.ppm2; })), "mediana" + (withM2.length < ST.length ? " · " + nf0.format(withM2.length) + " con m²" : "")],
      ["Superficie", (function (v) { return v > 0 ? nf0.format(v) + " m²" : "–"; })(median(ST, function (it) { return it.m2; })), "mediana"],
      ["Bajaron de precio", nf0.format(drops), drops ? Math.round(drops / (n || 1) * 100) + " % de los avisos" : "desde que los viste"],
      ["Ofertas", nf0.format(deals), "20 % o más debajo de su grupo"]
    ];
    el.innerHTML = tiles.map(function (t) {
      return '<div class="tile"><div class="tile-label">' + t[0] + '</div><div class="tile-value">' + t[1] +
        '</div><div class="tile-sub">' + t[2] + "</div></div>";
    }).join("");
  }

  function needData(panel) {
    if (ST.length >= MIN_STATS) return false;
    panel.innerHTML = '<div class="empty-state"><h2>' + (F.length ? "Pocos avisos para graficar" : "Ningún aviso con estos filtros") +
      '</h2><p class="muted">' + (F.length ? "Con menos de " + MIN_STATS + " avisos las medianas y distribuciones engañan. Mirá el listado." :
      "Probá aflojar algún filtro.") + '</p><p><button type="button" class="btn" data-reset>Limpiar filtros</button>' +
      (F.length ? ' <button type="button" class="btn btn-ghost" data-goto="listado">Ver listado</button>' : "") + "</p></div>";
    return true;
  }

  function renderResumen(panel) {
    if (needData(panel)) return;
    var c = colors();
    var deals = F.filter(function (it) { return it.score != null && it.score < 0; })
      .sort(function (a, b) { return a.score - b.score; }).slice(0, 5);
    panel.innerHTML = '<div class="charts dash-grid">' +
      figure("c-hist", "¿Cuánto cuesta?", { note: "Cantidad de avisos por rango de " + (S.exp && RENT ? "precio + expensas" : "precio") }) +
      figure("c-rooms", "¿Qué hay?", { legend: true, note: "Avisos por ambientes" }) +
      figure("c-scatter", "Precio según superficie", { wide: true, tall: true,
        note: 'Cada punto es un aviso. <span class="key key-deal"></span> ofertas · <span class="key key-rest"></span> resto.<span class="no-print"> Tocá un punto para abrir el aviso.</span>' }) +
      "</div>" +
      '<section class="dash-section"><div class="table-head"><h2>Los 5 más baratos por m² frente a su grupo</h2>' +
      '<span class="table-tools">' + tableCSV("t-top5", "mas-baratos", deals) +
      '<button type="button" class="linkish" data-goto="ofertas">Ver todas las ofertas →</button></span></div>' +
      miniTable([COL.title, COL.rooms, COL.m2, COL.cost, COL.ppm2, COL.vs], deals, "No hay avisos con superficie para comparar.") +
      "</section>";

    // Histograma: rangos parejos entre el p2 y el p92; las colas se juntan en
    // los extremos (los precios tienen cola larga y aplastarían el resto).
    var xs = sortedOf(ST, function (it) { return it.cost; });
    var lo = quantile(xs, 0.02), hi = quantile(xs, 0.92), bins = 12, w = (hi - lo) / bins || 1;
    var counts = new Array(bins).fill(0);
    xs.forEach(function (v) { counts[Math.min(bins - 1, Math.max(0, Math.floor((v - lo) / w)))]++; });
    var labels = counts.map(function (_, i) {
      var a = lo + i * w, b = a + w;
      return (i === 0 ? "≤ " + moneyC(b) : i === bins - 1 ? "≥ " + moneyC(a) : moneyC(a) + "–" + (b < 1000 ? nf0 : nfc).format(b));
    });
    var med = quantile(xs, 0.5), medBin = Math.min(bins - 1, Math.max(0, Math.floor((med - lo) / w)));
    draw("c-hist", { type: "bar", data: { labels: labels, datasets: [{ label: "Avisos", data: counts,
      backgroundColor: counts.map(function (_, i) { return i === medBin ? c.accent : alpha(c.accent, 0.45); }),
      borderRadius: { topLeft: 4, topRight: 4 }, borderSkipped: "bottom", barPercentage: 0.92, categoryPercentage: 0.96 }] },
      options: { plugins: Object.assign(legendOff(), { tooltip: Object.assign({}, TOOLTIP, { displayColors: false, callbacks: {
        title: function (t) { return t[0].label; }, label: function (t) { return nf0.format(t.parsed.y) + " avisos"; } } }) }),
        scales: axes(c, { x: { grid: { display: false }, ticks: { color: c.muted, maxRotation: 0, autoSkipPadding: 8 } },
          y: { beginAtZero: true, ticks: { color: c.muted, precision: 0 } } }) } });
    var hf = panel.querySelector("#c-hist").closest("figure").querySelector(".fig-note");
    hf.innerHTML += ' · mediana <strong>' + money(med) + "</strong> (barra marcada)";
    figTable("c-hist", ["Rango", "Avisos"], labels.map(function (l, i) { return [l, counts[i]]; }),
      ["desde", "hasta", "avisos"], counts.map(function (n, i) {
        return [i === 0 ? "" : num(lo + i * w), i === bins - 1 ? "" : num(lo + (i + 1) * w), n];
      }));

    // Ambientes (dona): color fijo por cantidad de ambientes.
    var rk = ROOM_KEYS.concat([""]), rc = rk.map(function (k) { return F.filter(function (it) { return it.rk === k; }).length; });
    var keep = rk.map(function (k, i) { return { k: k, n: rc[i], i: i }; }).filter(function (x) { return x.n > 0; });
    var tot = F.length || 1;
    draw("c-rooms", { type: "doughnut", data: { labels: keep.map(function (x) { return roomLabel(x.k); }),
      datasets: [{ data: keep.map(function (x) { return x.n; }), borderColor: c.surface, borderWidth: 2,
        backgroundColor: keep.map(function (x) { return x.k ? c.s[x.i] : alpha(c.muted, 0.5); }) }] },
      options: { cutout: "62%", plugins: Object.assign(legendOff(), { tooltip: Object.assign({}, TOOLTIP, { callbacks: {
        label: function (t) { return " " + t.label + ": " + t.parsed + " (" + Math.round(t.parsed / tot * 100) + " %)"; } } }) }) } });
    legend("c-rooms", keep.map(function (x) {
      return { cls: x.k ? "swatch-s" + (x.i + 1) : "swatch-muted", label: roomLabel(x.k), value: x.n + " · " + Math.round(x.n / tot * 100) + " %" };
    }));
    figTable("c-rooms", ["Ambientes", "Avisos", "%"], keep.map(function (x) { return [roomLabel(x.k), x.n, Math.round(x.n / tot * 100) + " %"]; }),
      ["ambientes", "avisos", "pct"], keep.map(function (x) { return [x.k || "s/d", x.n, num(x.n / tot * 100, 1)]; }));

    // Dispersión superficie vs precio: ofertas vs resto (2 colores).
    var pts = ST.filter(function (it) { return it.m2 > 0; });
    var maxX = quantile(sortedOf(pts, function (it) { return it.m2; }), 0.99);
    function pt(it) { return { x: it.m2, y: it.cost, id: it.id, label: short(itemName(it), 48), s: it.score }; }
      draw("c-scatter", { type: "scatter", data: { datasets: [
      { label: "Resto", data: pts.filter(function (it) { return !isDeal(it); }).map(pt), pointRadius: 3.5, pointHoverRadius: 6,
        backgroundColor: alpha(c.muted, 0.35), borderColor: alpha(c.muted, 0.6), borderWidth: 1 },
      { label: "Ofertas", data: pts.filter(isDeal).map(pt), pointRadius: 4.5, pointHoverRadius: 7,
        backgroundColor: c.down, borderColor: c.surface, borderWidth: 1.5 }] },
      options: { onClick: openPoint, onHover: pointerOnPoint,
        plugins: Object.assign(legendOff(), { tooltip: Object.assign({}, TOOLTIP, { callbacks: {
          label: function (t) { var p = t.raw; return [p.label, nf0.format(p.x) + " m² · " + money(p.y) + (p.s != null ? " · " + pct(p.s) + " vs. su grupo" : "")]; } } }) }),
        scales: axes(c, { x: { type: "linear", max: Math.ceil(maxX * 1.05), title: { display: true, text: "Superficie (m²)", color: c.muted },
          ticks: { color: c.muted } }, y: { title: { display: true, text: "Precio (" + sym(S.cur) + ")", color: c.muted },
          ticks: { color: c.muted, callback: function (v) { return nfc.format(v); } } } }) } });
    figTable("c-scatter", ["Aviso", "m²", "Precio", "vs. grupo"], pts.slice(0, 200).map(function (it) {
      return [short(itemName(it), 50), nf0.format(it.m2), money(it.cost), it.score != null ? pct(it.score) : "–"];
    }), ["id", "titulo", "m2", "precio_" + S.cur, "vs_mediana_pct", "oferta"], pts.map(function (it) {
      return [it.id, itemName(it), it.m2, num(it.cost), it.score != null ? num(it.score * 100, 1) : "", isDeal(it) ? "si" : "no"];
    }));
  }
  // En pantallas táctiles, el primer toque muestra el tooltip y el segundo
  // (sobre el mismo punto) abre el aviso.
  var TOUCH = window.matchMedia && matchMedia("(hover: none)").matches, lastTap = "";
  function tapOK(chart, el) {
    if (!TOUCH) return true;
    var k = chart.canvas.id + ":" + el.datasetIndex + ":" + el.index;
    if (lastTap === k) return true;
    lastTap = k;
    return false;
  }
  function openPoint(e, els, chart) {
    if (!els.length || !tapOK(chart, els[0])) return;
    var p = chart.data.datasets[els[0].datasetIndex].data[els[0].index];
    if (p && p.id) location.href = avisoPath(p.id);
  }
  function pointerOnPoint(e, els) {
    if (e.native && e.native.target) e.native.target.classList.toggle("is-pointing", els.length > 0);
  }

  function renderOfertas(panel) {
    var c = colors();
    var scored = F.filter(function (it) { return it.score != null; }).sort(function (a, b) { return a.score - b.score; });
    var deals = scored.filter(function (it) { return isDeal(it); });
    var drops = F.filter(function (it) { return it.drop < 0; }).sort(function (a, b) { return a.drop - b.drop; });
    var news = F.filter(function (it) { return it.isNew; }).sort(function (a, b) { return (a.score == null) - (b.score == null) || a.score - b.score; });
    var odd = ITEMS.filter(function (it) { return it.outlier && (!S.del || !it.del); });
    var refs = ROOM_KEYS.filter(function (k) { return REF[k]; }).map(function (k) {
      return roomLabel(k) + " " + moneyC(REF[k]);
    });
    var top = scored.slice(0, 15);

    panel.innerHTML =
      '<p class="dash-lede">Una oferta es un aviso cuyo precio por m² está <strong>20 % o más</strong> debajo de la mediana de los ' +
      "avisos con la misma cantidad de ambientes" + (META.hoods.length > 1 ? " en su barrio" : "") +
      ". Medianas por m² de toda la búsqueda: " + esc(refs.join(" · ") || "—") + ".</p>" +
      (top.length >= 3 ? '<div class="charts dash-grid">' + figure("c-deals", "Los más baratos por m² frente a su grupo", { wide: true, tall: true,
        note: "% de su precio por m² debajo de la mediana de su grupo · en verde, las ofertas" }) + "</div>" : "") +
      '<section class="dash-section"><div class="table-head"><h2>Ofertas <span class="count">' + deals.length + "</span></h2>" + tableCSV("t-deals", "ofertas", deals) + "</div>" +
      miniTable([COL.title, COL.rooms, COL.m2, COL.cost, COL.ppm2, COL.vs, COL.pub], deals.slice(0, 50),
        "Ningún aviso está 20 % debajo de su grupo con estos filtros.") + "</section>" +
      '<div class="two-col dash-two">' +
      '<section class="dash-section"><div class="table-head"><h2>Bajaron de precio <span class="count">' + drops.length + "</span></h2>" + tableCSV("t-drops", "bajaron-de-precio", drops) + "</div>" +
      miniTable([COL.title, { h: "Antes", num: true, f: function (it) { return money(it.p0, it.c); } },
        { h: "Ahora", num: true, f: function (it) { return money(it.p, it.c); } },
        { h: "Cambio", num: true, f: function (it) { return '<span class="down">' + pct(it.drop, 1) + "</span>"; } }],
        drops.slice(0, 20), "Ningún aviso bajó de precio desde que lo viste. Repetí la búsqueda en unos días para seguirlos.") + "</section>" +
      '<section class="dash-section"><div class="table-head"><h2>Nuevos <span class="count">' + news.length + "</span></h2>" + tableCSV("t-new", "nuevos", news) + "</div>" +
      (META.runs > 1 ? miniTable([COL.title, COL.cost, COL.vs], news.slice(0, 20), "No apareció nada nuevo en la última corrida.") :
        emptyNote("Es la primera vez que corrés esta búsqueda. Cuando la repitas, acá vas a ver lo que apareció desde la anterior.")) +
      "</section></div>" +
      '<section class="dash-section"><div class="table-head"><h2>Para revisar <span class="count">' + odd.length + "</span></h2>" + tableCSV("t-odd", "para-revisar", odd) +
      '<p class="muted small">Precios fuera de rango: casi siempre la moneda o la operación están mal cargadas. ' +
      (S.out ? "Quedan afuera del resto del tablero. Destildá «Excluir atípicos» para verlos en las listas." :
        "Aparecen en las listas, pero no cuentan para medianas ni gráficos.") + "</p></div>" +
      miniTable([COL.title, COL.m2, { h: "Precio publicado", num: true, f: function (it) { return money(it.p, it.c); } },
        COL.ppm2, { h: "Motivo", f: function (it) { return esc(it.outlier); } }], odd.slice(0, 30), "No hay precios fuera de rango.") +
      "</section>";

    if (top.length >= 3) {
      draw("c-deals", { type: "bar", data: { labels: top.map(function (it) { return short(itemName(it), 38); }),
        datasets: [{ label: "vs. mediana", data: top.map(function (it) { return -it.score * 100; }), ids: top.map(function (it) { return it.id; }),
          backgroundColor: top.map(function (it) { return isDeal(it) ? c.down : alpha(c.muted, 0.5); }),
          borderRadius: 4, borderSkipped: "start", barPercentage: 0.8 }] },
        options: { indexAxis: "y", onClick: function (e, els, ch) {
          if (els.length && tapOK(ch, els[0])) location.href = avisoPath(ch.data.datasets[0].ids[els[0].index]);
        }, onHover: pointerOnPoint,
          plugins: Object.assign(legendOff(), { tooltip: Object.assign({}, TOOLTIP, { displayColors: false, callbacks: {
            title: function (t) { return itemName(top[t[0].dataIndex]); },
            label: function (t) { var it = top[t.dataIndex]; return [pct(it.score) + " vs. la mediana de " + it.refLabel, money(it.ppm2) + "/m² · " + money(it.cost)]; } } }) }),
          scales: axes(c, { x: { beginAtZero: true, ticks: { color: c.muted, callback: function (v) { return v + " %"; } } },
            y: { grid: { display: false }, ticks: { color: c.text, autoSkip: false, font: { size: 12 }, callback: axisLabel } } }) } });
      figTable("c-deals", ["Aviso", "vs. mediana", "Por m²", "Precio"], top.map(function (it) {
        return [short(itemName(it), 50), pct(it.score), money(it.ppm2), money(it.cost)];
      }), ["id", "titulo", "grupo", "vs_mediana_pct", "precio_m2_" + S.cur, "precio_" + S.cur], scored.map(function (it) {
        return [it.id, itemName(it), it.refLabel, num(it.score * 100, 1), num(it.ppm2), num(it.cost)];
      }));
    }
  }

  function groupStats(arr, keyF, valF, keys) {
    return keys.map(function (k) {
      var xs = sortedOf(arr.filter(function (it) { return keyF(it) === k; }), valF);
      return { k: k, n: xs.length, p25: quantile(xs, 0.25), p50: quantile(xs, 0.5), p75: quantile(xs, 0.75) };
    });
  }
  // Barras flotantes p25–p75 con la mediana marcada.
  function bandChart(id, rows, labelF, c) {
    rows = rows.filter(function (r) { return r.n >= 3; });
    draw(id, { type: "bar", data: { labels: rows.map(labelF), datasets: [
      { type: "line", label: "Mediana", data: rows.map(function (r) { return r.p50; }), showLine: false, pointStyle: "line",
        pointRadius: 16, pointHoverRadius: 16, borderColor: c.text, borderWidth: 2.5, order: 0 },
      { label: "p25–p75", data: rows.map(function (r) { return [r.p25, r.p75]; }), backgroundColor: alpha(c.accent, 0.35),
        borderColor: c.accent, borderWidth: 0, borderRadius: 4, borderSkipped: false, barPercentage: 0.6, order: 1 }] },
      options: { interaction: { mode: "index", intersect: false }, plugins: Object.assign(legendOff(), { tooltip: Object.assign({}, TOOLTIP, {
        displayColors: false, callbacks: { label: function (t) {
          var r = rows[t.dataIndex];
          return t.datasetIndex === 0 ? "Mediana " + money(r.p50) : "La mitad entre " + money(r.p25) + " y " + money(r.p75) + " · " + r.n + " avisos";
        } } }) }),
        scales: axes(c, { x: { grid: { display: false } }, y: { ticks: { color: c.muted, callback: function (v) { return nfc.format(v); } } } }) } });
    figTable(id, ["Grupo", "Avisos", "p25", "Mediana", "p75"], rows.map(function (r) {
      return [labelF(r), r.n, money(r.p25), money(r.p50), money(r.p75)];
    }), ["grupo", "avisos", "p25_m2_" + S.cur, "mediana_m2_" + S.cur, "p75_m2_" + S.cur], rows.map(function (r) {
      return [labelF(r), r.n, num(r.p25), num(r.p50), num(r.p75)];
    }));
    return rows.length;
  }

  function renderComparar(panel) {
    if (needData(panel)) return;
    var c = colors();
    var withM2 = ST.filter(function (it) { return it.ppm2 > 0; });
    var AGE = [["A estrenar", 0, 0], ["1–10 años", 1, 10], ["11–30", 11, 30], ["31–60", 31, 60], ["Más de 60", 61, 1e9]];
    var ageRows = AGE.map(function (a) {
      var xs = sortedOf(withM2.filter(function (it) { return it.age != null && it.age >= a[1] && it.age <= a[2]; }), function (it) { return it.ppm2; });
      return { k: a[0], n: xs.length, p50: quantile(xs, 0.5) };
    }).filter(function (r) { return r.n >= 3; });
    var withAge = withM2.filter(function (it) { return it.age != null; }).length;
    var withExp = ST.filter(function (it) { return it.expC > 0; });
    var det = F.filter(function (it) { return it.det; });
    var multiHood = META.hoods.length > 1, multiType = META.types.length > 1;

    panel.innerHTML = '<div class="charts dash-grid">' +
      figure("c-band", "Precio por m² según ambientes", { note: "La barra va del p25 al p75 (la mitad central); la raya es la mediana" }) +
      (ageRows.length >= 2 ? figure("c-age", "Precio por m² según antigüedad", { note: "Mediana · " + withAge + " avisos con antigüedad informada" }) : "") +
      figure("c-curve", "Curva de oferta", { wide: true, note: "Qué parte de lo publicado entra en cada presupuesto" }) +
      (RENT && withExp.length >= MIN_STATS ? figure("c-exp", "Expensas según ambientes", { note: "Mediana en " + sym(S.cur) + " · " + withExp.length + " avisos que las informan" }) : "") +
      (det.length >= 5 ? figure("c-amen", "Qué tienen", { tall: true, note: "% de los " + det.length + " avisos con ficha leída (" + Math.round(det.length / (F.length || 1) * 100) + " % del total)" }) : "") +
      (multiHood ? figure("c-hood", "Precio por m² por barrio", { wide: true, note: "Mediana, barrios con 3 avisos o más" }) : "") +
      (multiType ? figure("c-type", "Precio por m² por tipo", { note: "Mediana" }) : "") +
      "</div>" +
      (det.length < 5 ? emptyNote("Las amenities, la antigüedad y las vistas salen de la ficha de cada aviso. Si la búsqueda las leyó, aparecen acá.") : "");

    bandChart("c-band", groupStats(withM2, function (it) { return it.rk; }, function (it) { return it.ppm2; }, ROOM_KEYS),
      function (r) { return roomLabel(r.k); }, c);

    if (ageRows.length >= 2) {
      draw("c-age", { type: "line", data: { labels: ageRows.map(function (r) { return r.k; }),
        datasets: [{ label: "Mediana por m²", data: ageRows.map(function (r) { return r.p50; }), borderColor: c.accent,
          backgroundColor: c.accent, borderWidth: 2, pointRadius: 4, pointHoverRadius: 6, tension: 0 }] },
        options: { plugins: Object.assign(legendOff(), { tooltip: Object.assign({}, TOOLTIP, { displayColors: false, callbacks: {
          label: function (t) { return money(t.parsed.y) + "/m² · " + ageRows[t.dataIndex].n + " avisos"; } } }) }),
          scales: axes(c, { x: { grid: { display: false } }, y: { ticks: { color: c.muted, callback: function (v) { return nfc.format(v); } } } }) } });
      figTable("c-age", ["Antigüedad", "Avisos", "Mediana por m²"], ageRows.map(function (r) { return [r.k, r.n, money(r.p50)]; }),
        ["antiguedad", "avisos", "mediana_m2_" + S.cur], ageRows.map(function (r) { return [r.k, r.n, num(r.p50)]; }));
    }

    // Curva de oferta: x = % acumulado, y = precio.
    var xs = sortedOf(ST, function (it) { return it.cost; });
    var steps = Math.min(100, xs.length), labels = [], ys = [];
    for (var i = 0; i <= steps; i++) {
      var q = i / steps;
      labels.push(Math.round(q * 100) + " %");
      ys.push(quantile(xs, q));
    }
    draw("c-curve", { type: "line", data: { labels: labels, datasets: [{ label: "Precio", data: ys, borderColor: c.accent,
      backgroundColor: alpha(c.accent, 0.12), fill: "origin", borderWidth: 2, pointRadius: 0, pointHoverRadius: 5, tension: 0 }] },
      options: { interaction: { mode: "index", intersect: false }, plugins: Object.assign(legendOff(), {
        tooltip: Object.assign({}, TOOLTIP, { displayColors: false, callbacks: {
          title: function () { return ""; },
          label: function (t) { return "Con " + money(t.parsed.y) + " accedés al " + t.label + " de lo publicado"; } } }) }),
        scales: axes(c, { x: { title: { display: true, text: "% de los avisos", color: c.muted }, grid: { display: false },
          ticks: { color: c.muted, maxRotation: 0, autoSkip: true, maxTicksLimit: 11 } },
          y: { title: { display: true, text: "Precio (" + sym(S.cur) + ")", color: c.muted }, ticks: { color: c.muted, callback: function (v) { return nfc.format(v); } } } }) } });
    figTable("c-curve", ["% de avisos", "Precio hasta"], [10, 25, 50, 75, 90].map(function (p) { return [p + " %", money(quantile(xs, p / 100))]; }),
      ["pct_avisos", "precio_hasta_" + S.cur], ys.map(function (y, i) { return [Math.round(i / steps * 100), num(y)]; }));

    if (RENT && withExp.length >= MIN_STATS) {
      var er = groupStats(withExp, function (it) { return it.rk; }, function (it) { return it.expC; }, ROOM_KEYS).filter(function (r) { return r.n >= 3; });
      draw("c-exp", { type: "bar", data: { labels: er.map(function (r) { return roomLabel(r.k); }), datasets: [{ label: "Expensas",
        data: er.map(function (r) { return r.p50; }), backgroundColor: er.map(function (r) { return c.s[ROOM_KEYS.indexOf(r.k)]; }),
        borderRadius: { topLeft: 4, topRight: 4 }, borderSkipped: "bottom", barPercentage: 0.6 }] },
        options: { plugins: Object.assign(legendOff(), { tooltip: Object.assign({}, TOOLTIP, { displayColors: false, callbacks: {
          label: function (t) { return "Mediana " + money(t.parsed.y) + " · " + er[t.dataIndex].n + " avisos"; } } }) }),
          scales: axes(c, { x: { grid: { display: false } }, y: { beginAtZero: true, ticks: { color: c.muted, callback: function (v) { return nfc.format(v); } } } }) } });
      figTable("c-exp", ["Ambientes", "Avisos", "Mediana"], er.map(function (r) { return [roomLabel(r.k), r.n, money(r.p50)]; }),
        ["ambientes", "avisos", "mediana_expensas_" + S.cur], er.map(function (r) { return [r.k, r.n, num(r.p50)]; }));
    }

    if (det.length >= 5) {
      var counts = {};
      det.forEach(function (it) { (it.am || []).forEach(function (a) { counts[a] = (counts[a] || 0) + 1; }); });
      var am = Object.keys(counts).map(function (k) { return { k: k, n: counts[k] }; }).sort(function (a, b) { return b.n - a.n; }).slice(0, 12);
      draw("c-amen", { type: "bar", data: { labels: am.map(function (a) { return a.k; }), datasets: [{ label: "% de avisos",
        data: am.map(function (a) { return a.n / det.length * 100; }), backgroundColor: c.accent, borderRadius: 4, borderSkipped: "start", barPercentage: 0.75 }] },
        options: { indexAxis: "y", plugins: Object.assign(legendOff(), { tooltip: Object.assign({}, TOOLTIP, { displayColors: false, callbacks: {
          label: function (t) { return Math.round(t.parsed.x) + " % · " + am[t.dataIndex].n + " de " + det.length; } } }) }),
          scales: axes(c, { x: { beginAtZero: true, suggestedMax: Math.min(100, Math.ceil(am.length ? am[0].n / det.length * 10 + 1 : 10) * 10), ticks: { color: c.muted, callback: function (v) { return v + " %"; } } },
            y: { grid: { display: false }, ticks: { color: c.text, autoSkip: false } } }) } });
      figTable("c-amen", ["Amenity", "Avisos", "%"], am.map(function (a) { return [a.k, a.n, Math.round(a.n / det.length * 100) + " %"]; }),
        ["amenity", "avisos", "pct_con_ficha"], Object.keys(counts).sort(function (a, b) { return counts[b] - counts[a]; }).map(function (k) {
          return [k, counts[k], num(counts[k] / det.length * 100, 1)];
        }));
    }

    function byDim(id, f, keys, limit) {
      var rows = groupStats(withM2, f, function (it) { return it.ppm2; }, keys).filter(function (r) { return r.n >= 3; })
        .sort(function (a, b) { return a.p50 - b.p50; }).slice(0, limit);
      if (rows.length < 2) {
        var fig = document.getElementById(id);
        if (fig) fig.closest("figure").remove();
        return;
      }
      draw(id, { type: "bar", data: { labels: rows.map(function (r) { return r.k; }), datasets: [{ label: "Mediana por m²",
        data: rows.map(function (r) { return r.p50; }), backgroundColor: c.accent, borderRadius: { topLeft: 4, topRight: 4 }, borderSkipped: "bottom", barPercentage: 0.7 }] },
        options: { plugins: Object.assign(legendOff(), { tooltip: Object.assign({}, TOOLTIP, { displayColors: false, callbacks: {
          label: function (t) { return money(t.parsed.y) + "/m² · " + rows[t.dataIndex].n + " avisos"; } } }) }),
          scales: axes(c, { x: { grid: { display: false }, ticks: { color: c.muted, maxRotation: 45 } }, y: { beginAtZero: true, ticks: { color: c.muted, callback: function (v) { return nfc.format(v); } } } }) } });
      figTable(id, ["Grupo", "Avisos", "Mediana por m²"], rows.map(function (r) { return [r.k, r.n, money(r.p50)]; }),
        ["grupo", "avisos", "mediana_m2_" + S.cur], rows.map(function (r) { return [r.k, r.n, num(r.p50)]; }));
    }
    if (multiHood) byDim("c-hood", function (it) { return it.b; }, META.hoods, 20);
    if (multiType) byDim("c-type", function (it) { return it.ty; }, META.types, 10);
  }

  function renderDemanda(panel) {
    var c = colors();
    var pubs = {};
    F.forEach(function (it) { var k = it.pub || "Sin dato"; pubs[k] = (pubs[k] || 0) + 1; });
    var ranked = Object.keys(pubs).map(function (k) { return { k: k, n: pubs[k] }; })
      .sort(function (a, b) { return b.n - a.n || a.k.localeCompare(b.k); });
    var top = ranked.filter(function (r) { return r.k !== "Sin dato"; }).slice(0, 10);
    var top5 = ranked.filter(function (r) { return r.k !== "Sin dato"; }).slice(0, 5);
    var rest = F.length - top5.reduce(function (s, r) { return s + r.n; }, 0);
    // Concentración: qué parte de los avisos publica cada tamaño de anunciante.
    var SIZES = [["Con 1 aviso", 1, 1], ["2 a 4 avisos", 2, 4], ["5 a 9 avisos", 5, 9], ["10 o más", 10, 1e9]];
    var sizes = SIZES.map(function (z) {
      var pubsN = 0, ads = 0;
      ranked.forEach(function (r) { if (r.k !== "Sin dato" && r.n >= z[1] && r.n <= z[2]) { pubsN++; ads += r.n; } });
      return { k: z[0], pubs: pubsN, n: ads };
    });
    var withViews = F.filter(function (it) { return it.vpd != null; });
    var viewed = withViews.slice().sort(function (a, b) { return b.vpd - a.vpd; }).slice(0, 15);
    var stale = F.filter(function (it) { return it.d != null && it.score != null; });

    panel.innerHTML =
      '<p class="dash-lede">' + nf0.format(ranked.length) + " anunciantes. " +
      (top5.length ? "Los 5 con más avisos publican el " + Math.round((F.length - rest) / (F.length || 1) * 100) + " % de la oferta." : "") + "</p>" +
      '<div class="charts dash-grid">' +
      (top.length ? figure("c-pubs", "Quién publica más", { tall: true, note: "Avisos por anunciante, top " + top.length }) : "") +
      (top5.length ? figure("c-share", "¿Inmobiliarias grandes o chicas?", { legend: true, note: "Avisos según cuántos publica su anunciante en esta búsqueda" }) : "") +
      (stale.length >= MIN_STATS ? figure("c-stale", "Caros que no se mueven", { wide: true, tall: true,
        note: "Días publicado contra diferencia con su grupo: arriba a la derecha, caros y hace mucho.<span class=\"no-print\"> Tocá un punto para abrirlo.</span>" +
        ' <span class="key key-deal"></span> ofertas · <span class="key key-up"></span> 15 % o más sobre su grupo' }) : "") +
      "</div>" +
      '<section class="dash-section"><div class="table-head"><h2>Los más vistos por día</h2>' + tableCSV("t-views", "mas-vistos", withViews.slice().sort(function (a, b) { return b.vpd - a.vpd; })) +
      '<p class="muted small">Datos de vistas: ' + withViews.length + " de " + F.length + " avisos (los que tienen ficha leída)</p></div>" +
      miniTable([COL.title, COL.cost, { h: "Vistas", num: true, f: function (it) { return nf0.format(it.v); } },
        { h: "Días", num: true, f: function (it) { return nf0.format(it.d); } },
        { h: "Por día", num: true, f: function (it) { return it.vpd.toFixed(1).replace(".", ","); } }, COL.vs],
        viewed, "Ningún aviso tiene vistas medidas. Salen de la ficha de cada aviso: la búsqueda las lee cuando termina de recorrer los listados.") +
      "</section>";

    if (top.length) {
      draw("c-pubs", { type: "bar", data: { labels: top.map(function (r) { return short(r.k, 30); }), datasets: [{ label: "Avisos",
        data: top.map(function (r) { return r.n; }), backgroundColor: c.accent, borderRadius: 4, borderSkipped: "start", barPercentage: 0.75 }] },
        options: { indexAxis: "y", plugins: Object.assign(legendOff(), { tooltip: Object.assign({}, TOOLTIP, { displayColors: false, callbacks: {
          title: function (t) { return top[t[0].dataIndex].k; }, label: function (t) { return t.parsed.x + " avisos"; } } }) }),
          scales: axes(c, { x: { beginAtZero: true, ticks: { color: c.muted, precision: 0 } }, y: { grid: { display: false }, ticks: { color: c.text, autoSkip: false, callback: axisLabel } } }) } });
      figTable("c-pubs", ["Anunciante", "Avisos"], top.map(function (r) { return [r.k, r.n]; }),
        ["anunciante", "avisos"], ranked.map(function (r) { return [r.k, r.n]; }));
    }
    if (top5.length) {
      var slices = sizes.filter(function (z) { return z.n > 0; });
      var tot = slices.reduce(function (s, z) { return s + z.n; }, 0) || 1;
      draw("c-share", { type: "pie", data: { labels: slices.map(function (r) { return r.k; }), datasets: [{
        data: slices.map(function (r) { return r.n; }), borderColor: c.surface, borderWidth: 2,
        backgroundColor: slices.map(function (r) { return c.s[SIZES.findIndex(function (z) { return z[0] === r.k; })]; }) }] },
        options: { plugins: Object.assign(legendOff(), { tooltip: Object.assign({}, TOOLTIP, { callbacks: {
          label: function (t) { return " " + t.label + ": " + t.parsed + " (" + Math.round(t.parsed / tot * 100) + " %)"; } } }) }) } });
      legend("c-share", slices.map(function (r) {
        var i = SIZES.findIndex(function (z) { return z[0] === r.k; });
        return { cls: "swatch-s" + (i + 1), label: r.k, value: Math.round(r.n / tot * 100) + " % · " + r.pubs + " anunciantes" };
      }));
      figTable("c-share", ["Anunciantes", "Cuántos", "Avisos", "%"], slices.map(function (r) { return [r.k, r.pubs, r.n, Math.round(r.n / tot * 100) + " %"]; }),
        ["tamano_anunciante", "anunciantes", "avisos", "pct"], slices.map(function (r) { return [r.k, r.pubs, r.n, num(r.n / tot * 100, 1)]; }));
    }
    if (stale.length >= MIN_STATS) {
      draw("c-stale", { type: "scatter", data: { datasets: [{ label: "Avisos", data: stale.map(function (it) {
        return { x: it.d, y: it.score * 100, id: it.id, label: short(itemName(it), 48) };
      }), pointRadius: 4, pointHoverRadius: 7, backgroundColor: stale.map(function (it) { return isDeal(it) ? c.down : it.score >= 0.15 ? c.up : alpha(c.muted, 0.45); }),
        borderColor: c.surface, borderWidth: 1 }] },
        options: { onClick: openPoint, onHover: pointerOnPoint, plugins: Object.assign(legendOff(), { tooltip: Object.assign({}, TOOLTIP, { displayColors: false, callbacks: {
          label: function (t) { var p = t.raw; return [p.label, p.x + " días · " + pct(p.y / 100) + " vs. su grupo"]; } } }) }),
          scales: axes(c, { x: { type: "linear", beginAtZero: true, title: { display: true, text: "Días publicado", color: c.muted } },
            y: { title: { display: true, text: "% vs. mediana de su grupo", color: c.muted }, ticks: { color: c.muted, callback: function (v) { return v + " %"; } } } }) } });
      figTable("c-stale", ["Aviso", "Días", "vs. grupo"], stale.slice(0, 200).map(function (it) { return [short(itemName(it), 50), it.d, pct(it.score)]; }),
        ["id", "titulo", "dias_publicado", "vs_mediana_pct"], stale.map(function (it) { return [it.id, itemName(it), it.d, num(it.score * 100, 1)]; }));
    }
  }

  // ---------- listado ordenable ----------
  var LIST = { key: "cost", dir: 1, page: 0 };
  var LIST_COLS = [
    { k: "title", h: "Aviso", row: true, f: function (it) { return titleCell(it, [it.a, it.pub].filter(Boolean).join(" · ")); }, v: function (it) { return fold(itemName(it)); } },
    { k: "r", h: "Amb.", num: true, f: COL.rooms.f, v: function (it) { return it.r || null; } },
    { k: "m2", h: "m²", num: true, f: COL.m2.f, v: function (it) { return it.m2 || null; } },
    { k: "cost", h: "Precio", num: true, f: COL.cost.f, v: function (it) { return it.cost || null; } },
    { k: "ppm2", h: "Por m²", num: true, f: COL.ppm2.f, v: function (it) { return it.ppm2 || null; } },
    { k: "score", h: "vs. mediana", num: true, f: vsBadge, v: function (it) { return it.score; } },
    { k: "e", h: "Expensas", num: true, f: function (it) { return it.expC ? money(it.expC) : "–"; }, v: function (it) { return it.expC || null; } },
    { k: "drop", h: "Cambio", num: true, f: function (it) { return it.drop ? '<span class="down">' + pct(it.drop, 1) + "</span>" : ""; }, v: function (it) { return it.drop || null; } },
    { k: "d", h: "Días", num: true, f: function (it) { return it.d != null ? nf0.format(it.d) : "–"; }, v: function (it) { return it.d; } },
    { k: "v", h: "Vistas", num: true, f: function (it) { return it.v != null ? nf0.format(it.v) : "–"; }, v: function (it) { return it.v; } }
  ];
  // Los avisos filtrados en el orden del listado (también el del CSV).
  function sortedRows() {
    var col = LIST_COLS.filter(function (c) { return c.k === LIST.key; })[0] || LIST_COLS[3];
    return F.slice().sort(function (a, b) {
      var x = col.v(a), y = col.v(b);
      if (x == null && y == null) return 0;
      if (x == null) return 1; // sin dato, siempre al final
      if (y == null) return -1;
      return (x < y ? -1 : x > y ? 1 : 0) * LIST.dir;
    });
  }
  var PRINT_ROWS = 100;
  function renderListado(panel) {
    // Columnas sin ningún dato (p. ej. "Cambio" en la primera corrida) no se muestran.
    var cols = LIST_COLS.filter(function (c) { return c.row || F.some(function (it) { var v = c.v(it); return v != null && v !== 0; }); });
    var rows = sortedRows();
    var pages = Math.max(1, Math.ceil(rows.length / PAGE));
    LIST.page = Math.min(LIST.page, pages - 1);
    var slice = rows.slice(LIST.page * PAGE, (LIST.page + 1) * PAGE);
    var note = "Mostrando " + (LIST.page * PAGE + 1) + "–" + (LIST.page * PAGE + slice.length) + " de " + nf0.format(rows.length) +
      ". Tocá un encabezado para ordenar.";
    if (PRINTING) {
      // En el informe: los primeros 100, sin paginador.
      slice = rows.slice(0, PRINT_ROWS);
      pages = 1;
      note = rows.length > PRINT_ROWS ? "Se muestran los primeros " + PRINT_ROWS + " de " + nf0.format(rows.length) +
        " avisos. El listado completo está en el CSV (Exportar CSV)." : nf0.format(rows.length) + " avisos.";
    }
    panel.innerHTML = '<div class="table-head"><p class="muted small">' + (rows.length ? note : "") + "</p></div>" +
      (rows.length ? '<div class="table-wrap"><table class="data data-list"><thead><tr>' + cols.map(function (c) {
        var sorted = c.k === LIST.key;
        return '<th scope="col"' + (c.num ? ' class="num"' : "") + (sorted ? ' aria-sort="' + (LIST.dir > 0 ? "ascending" : "descending") + '"' : "") +
          '><button type="button" class="th-sort" data-sort="' + c.k + '">' + c.h + '<span class="sort-ind" aria-hidden="true">' +
          (sorted ? (LIST.dir > 0 ? "▲" : "▼") : "") + "</span></button></th>";
      }).join("") + "</tr></thead><tbody>" + slice.map(function (it) {
        return "<tr" + (it.del ? ' class="row-delisted"' : "") + ">" + cols.map(function (c) {
          return c.row ? c.f(it) : "<td" + (c.num ? ' class="num"' : "") + ">" + c.f(it) + "</td>";
        }).join("") + "</tr>";
      }).join("") + "</tbody></table></div>" : emptyNote('Ningún aviso con estos filtros. <button type="button" class="linkish" data-reset>Limpiar filtros</button>')) +
      (pages > 1 ? '<nav class="pager" aria-label="Páginas">' +
        '<button type="button" class="btn btn-sm" data-page="-1"' + (LIST.page === 0 ? " disabled" : "") + ">← Anterior</button>" +
        '<span class="muted small">Página ' + (LIST.page + 1) + " de " + pages + "</span>" +
        '<button type="button" class="btn btn-sm" data-page="1"' + (LIST.page >= pages - 1 ? " disabled" : "") + ">Siguiente →</button></nav>" : "");
  }

  // ---------- exportar: CSV ----------
  // Igual que csvSafe del servidor: un texto que empieza con =, +, -, @, tab
  // o retorno se toma como fórmula al abrirlo en una planilla.
  function csvCell(v) {
    if (v == null) return "";
    var str = String(v);
    if (typeof v === "string" && /^[=+\-@\t\r]/.test(str)) str = "'" + str;
    return /[",\n\r]/.test(str) ? '"' + str.replace(/"/g, '""') + '"' : str;
  }
  function today() {
    var d = new Date();
    return d.getFullYear() + "-" + ("0" + (d.getMonth() + 1)).slice(-2) + "-" + ("0" + d.getDate()).slice(-2);
  }
  function slug(s) { return fold(s).replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, ""); }
  function downloadCSV(section, head, rows) {
    var text = "﻿" + [head].concat(rows).map(function (r) { return r.map(csvCell).join(","); }).join("\r\n") + "\r\n";
    var url = URL.createObjectURL(new Blob([text], { type: "text/csv;charset=utf-8" }));
    var a = document.createElement("a");
    a.href = url;
    a.download = META.key + "-" + today() + (section ? "-" + slug(section) : "") + ".csv";
    a.hidden = true;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    setTimeout(function () { URL.revokeObjectURL(url); }, 1000);
  }
  // Los avisos con todo lo que se calcula en el tablero.
  var AVISO_HEAD = ["id", "titulo", "direccion", "barrio", "tipo", "anunciante", "ambientes", "dormitorios", "banos", "m2",
    "antiguedad", "cocheras", "moneda_publicada", "precio_publicado", "expensas_publicadas", "moneda_expensas",
    "moneda_analisis", "tipo_cambio", "precio", "expensas", "costo", "precio_m2", "grupo", "mediana_grupo_m2",
    "vs_mediana_pct", "oferta", "atipico", "precio_inicial", "cambio_pct", "nuevo", "dias_publicado", "vistas",
    "vistas_dia", "amenities", "baja", "primera_vez", "url"];
  function avisoRow(it) {
    var opt = function (v) { return v == null ? "" : v; };
    return [it.id, it.t || "", it.a || "", it.b || "", it.ty || "", it.pub || "", it.r || "", it.bd || "", it.bt || "", it.m2 || "",
      opt(it.age), opt(it.g), it.c || "", it.p || "", it.e || "", it.e ? (it.ec || "ARS") : "",
      S.cur, S.fx, num(it.price), num(it.expC), num(it.cost), num(it.ppm2), it.refLabel || "", num(it.ref),
      it.score != null ? num(it.score * 100, 1) : "", isDeal(it) ? "si" : "no", it.outlier || "", it.p0 || "",
      it.drop ? num(it.drop * 100, 1) : "", it.isNew ? "si" : "no", opt(it.d), opt(it.v),
      it.vpd != null ? num(it.vpd) : "", (it.am || []).join("|"), it.del ? "si" : "no",
      it.fs ? new Date(it.fs * 1000).toISOString().slice(0, 10) : "", it.u || ""];
  }
  function avisosCSV(section, items) { downloadCSV(section, AVISO_HEAD, items.map(avisoRow)); }
  function flash(btn, text) {
    var old = btn.textContent;
    btn.textContent = text;
    setTimeout(function () { btn.textContent = old; }, 1500);
  }

  // ---------- exportar: PDF (imprimir todas las pestañas) ----------
  var PRINTING = false, savedTitle = "";
  function filterSummary() {
    var parts = [];
    if (S.q) parts.push("texto «" + S.q + "»");
    if (S.rooms.length) parts.push("ambientes " + S.rooms.slice().sort().join(", "));
    if (S.pmin || S.pmax) parts.push("precio " + (S.pmin ? "desde " + money(Number(S.pmin)) : "") +
      (S.pmin && S.pmax ? " " : "") + (S.pmax ? "hasta " + money(Number(S.pmax)) : ""));
    if (S.amin || S.amax) parts.push("superficie " + (S.amin ? "desde " + S.amin + " m²" : "") +
      (S.amin && S.amax ? " " : "") + (S.amax ? "hasta " + S.amax + " m²" : ""));
    if (S.exp && RENT) parts.push("precio con expensas");
    if (!S.out) parts.push("incluye atípicos");
    if (!S.del) parts.push("incluye dados de baja");
    return parts;
  }
  function preparePrint() {
    if (PRINTING) return;
    PRINTING = true;
    document.documentElement.classList.add("printing");
    var total = ITEMS.filter(function (it) { return !S.del || !it.del; }).length;
    var f = filterSummary();
    $("#print-summary").textContent = "Informe del " + new Date().toLocaleString("es-AR", { dateStyle: "long", timeStyle: "short" }) +
      " · " + nf0.format(F.length) + " de " + nf0.format(total) + " avisos · " + (f.length ? "Filtros: " + f.join(" · ") : "Sin filtros") +
      " · Precios en " + (S.cur === "USD" ? "dólares" : "pesos") + (MIXED ? " (TC 1 USD = $ " + nf0.format(S.fx) + ")" : "") +
      " · " + META.key;
    savedTitle = document.title;
    document.title = $("h1").textContent + " · " + today();
    // Todas las pestañas visibles y dibujadas con los colores claros.
    $$(".tab-panel").forEach(function (p) { p.hidden = false; });
    Object.keys(PANELS).forEach(function (k) {
      var panel = document.getElementById("p-" + k);
      Object.keys(charts).forEach(function (id) {
        var el = document.getElementById(id);
        if (!el || panel.contains(el)) { charts[id].destroy(); delete charts[id]; }
      });
      PANELS[k](panel);
      dirty[k] = false;
    });
    Object.keys(charts).forEach(function (id) { charts[id].resize(); });
  }
  function restorePrint() {
    if (!PRINTING) return;
    PRINTING = false;
    document.documentElement.classList.remove("printing");
    document.title = savedTitle;
    $$(".tab-panel").forEach(function (p) { p.hidden = p.id !== "p-" + S.tab; });
    Object.keys(PANELS).forEach(function (k) { dirty[k] = true; });
    renderActive();
  }
  window.addEventListener("beforeprint", preparePrint);
  // Safari (y a veces Firefox) disparan afterprint apenas se abre el diálogo,
  // antes de armar el PDF: si se restaurara ahí, saldría solo la pestaña
  // activa. Se vuelve a la vista normal recién cuando el usuario vuelve a usar
  // la página.
  window.addEventListener("afterprint", function () {
    var evs = ["pointerdown", "keydown", "wheel", "touchstart"];
    var once = function () {
      evs.forEach(function (ev) { window.removeEventListener(ev, once, true); });
      restorePrint();
    };
    evs.forEach(function (ev) { window.addEventListener(ev, once, true); });
  });

  // Botones de exportar (los de la cabecera están fuera de #dash).
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-export], [data-csv], [data-csv-table]");
    if (!b || b.disabled) return;
    if (b.dataset.export === "csv") {
      avisosCSV("", sortedRows());
      flash(b, "Descargado");
    } else if (b.dataset.export === "pdf") {
      preparePrint();
      window.print();
    } else if (b.dataset.csv && FIGDATA[b.dataset.csv]) {
      var d = FIGDATA[b.dataset.csv];
      downloadCSV(d.title, d.head, d.rows);
      flash(b, "Descargado");
    } else if (b.dataset.csvTable && TABLEDATA[b.dataset.csvTable]) {
      var t = TABLEDATA[b.dataset.csvTable];
      avisosCSV(t.title, t.items);
      flash(b, "Descargado");
    }
  });
  function syncExport() {
    $$("[data-export]").forEach(function (b) {
      b.hidden = false;
      b.disabled = F.length === 0;
      b.title = F.length ? "" : "No hay avisos para exportar";
    });
  }

  // ---------- orquestación ----------
  function renderActive() {
    var panel = document.getElementById("p-" + S.tab);
    if (!panel || !dirty[S.tab]) return;
    dirty[S.tab] = false;
    // Los gráficos de este panel se rehacen; los de otras pestañas quedan.
    Object.keys(charts).forEach(function (id) {
      var el = document.getElementById(id);
      if (!el || panel.contains(el)) { charts[id].destroy(); delete charts[id]; }
    });
    PANELS[S.tab](panel);
  }
  function refresh(rederive) {
    if (rederive) derive();
    COL.cost.h = LIST_COLS[3].h = S.exp && RENT ? "Precio + exp." : "Precio";
    F = filtered();
    ST = statSet(F);
    Object.keys(PANELS).forEach(function (k) { dirty[k] = true; });
    renderTiles();
    syncForm();
    syncExport();
    renderActive();
    writeHash();
  }
  var timer;
  function refreshSoon(rederive) {
    clearTimeout(timer);
    timer = setTimeout(function () { refresh(rederive); }, 150);
  }

  function selectTab(name, focus) {
    if (!PANELS[name]) name = "resumen";
    S.tab = name;
    $$('[role="tab"]').forEach(function (t) {
      var on = t.dataset.tab === name;
      t.setAttribute("aria-selected", on ? "true" : "false");
      t.tabIndex = on ? 0 : -1;
      if (on && focus) t.focus();
    });
    $$(".tab-panel").forEach(function (p) { p.hidden = p.id !== "p-" + name; });
    renderActive();
    writeHash();
  }

  // Formulario ↔ estado.
  var form = $("#filter-form");
  function syncForm() {
    if (document.activeElement !== form.q) form.q.value = S.q;
    ["pmin", "pmax", "amin", "amax"].forEach(function (k) { if (document.activeElement !== form[k]) form[k].value = S[k]; });
    if (document.activeElement !== form.fx) form.fx.value = S.fx;
    form.exp.checked = S.exp; form.out.checked = S.out; form.del.checked = S.del;
    $$("[data-cur]", form).forEach(function (b) { b.setAttribute("aria-pressed", b.dataset.cur === S.cur ? "true" : "false"); });
    $$("[data-room]", form).forEach(function (b) { b.setAttribute("aria-pressed", S.rooms.indexOf(b.dataset.room) >= 0 ? "true" : "false"); });
    $('[data-out="cur-label"]').textContent = "(" + sym(S.cur) + ")";
    var total = ITEMS.filter(function (it) { return !S.del || !it.del; }).length;
    $('[data-out="count"]').textContent = nf0.format(F.length) + " de " + nf0.format(total) + " avisos";
    var n = activeFilters();
    $('[data-out="active"]').textContent = n ? "(" + n + ")" : "";
  }
  function buildRoomChips() {
    var counts = {};
    ITEMS.forEach(function (it) { var k = roomKey(it.r); counts[k] = (counts[k] || 0) + 1; });
    $("#f-rooms").innerHTML = ROOM_KEYS.filter(function (k) { return counts[k]; }).map(function (k) {
      return '<button type="button" class="chip" data-room="' + k + '" aria-pressed="false" aria-label="' +
        (k === "1" ? "1 ambiente" : k + " ambientes") + ", " + counts[k] + ' avisos">' + k + ' <span class="muted">' + counts[k] + "</span></button>";
    }).join("");
  }

  form.addEventListener("submit", function (e) { e.preventDefault(); });
  form.addEventListener("input", function (e) {
    var t = e.target;
    if (t.name === "q" || /^[pa]m(in|ax)$/.test(t.name)) { S[t.name] = t.value.trim(); LIST.page = 0; refreshSoon(false); }
    // Menos de 10 pesos por dólar es casi seguro un "1.450" leído como 1,45.
    if (t.name === "fx" && Number(t.value) >= 10) { S.fx = Number(t.value); storeSet(FX_KEY, String(S.fx)); refreshSoon(true); }
  });
  form.addEventListener("change", function (e) {
    var t = e.target;
    if (t.name === "exp") { S.exp = t.checked; refresh(true); }
    if (t.name === "out" || t.name === "del") { S[t.name] = t.checked; LIST.page = 0; refresh(false); }
  });
  root.addEventListener("click", function (e) {
    var b = e.target.closest("button, [data-goto]");
    if (!b) return;
    if (b.dataset.cur && b.dataset.cur !== S.cur) {
      // Los rangos de precio están en la moneda anterior: se convierten.
      var from = S.cur;
      S.cur = b.dataset.cur;
      ["pmin", "pmax"].forEach(function (k) { if (S[k]) S[k] = String(Math.round(conv(Number(S[k]), from))); });
      refresh(true);
    } else if (b.dataset.room) {
      var i = S.rooms.indexOf(b.dataset.room);
      if (i >= 0) S.rooms.splice(i, 1); else S.rooms.push(b.dataset.room);
      LIST.page = 0;
      refresh(false);
    } else if (b.hasAttribute("data-reset")) {
      Object.assign(S, { q: "", rooms: [], pmin: "", pmax: "", amin: "", amax: "", exp: false, out: true, del: true });
      LIST.page = 0;
      refresh(true);
    } else if (b.dataset.goto) {
      selectTab(b.dataset.goto, true);
      $("#tablist").scrollIntoView({ block: "start" });
    } else if (b.dataset.sort) {
      // Primer click: vistas y días de mayor a menor; el resto, de menor a mayor.
      LIST.dir = LIST.key === b.dataset.sort ? -LIST.dir : (b.dataset.sort === "v" || b.dataset.sort === "d" ? -1 : 1);
      LIST.key = b.dataset.sort;
      LIST.page = 0;
      dirty.listado = true;
      renderActive();
      var th = $('[data-sort="' + LIST.key + '"]');
      if (th) th.focus();
    } else if (b.dataset.page) {
      var dir = b.dataset.page;
      LIST.page += Number(dir);
      dirty.listado = true;
      renderActive();
      $("#tablist").scrollIntoView({ block: "start" });
      var next = $('[data-page="' + dir + '"]:not([disabled])') || $("[data-page]:not([disabled])");
      if (next) next.focus({ preventScroll: true });
    } else if (b.dataset.tab) {
      selectTab(b.dataset.tab, false);
    }
  });
  // Pestañas con teclado (flechas, Inicio, Fin).
  $("#tablist").addEventListener("keydown", function (e) {
    var tabs = $$('[role="tab"]'), i = tabs.indexOf(document.activeElement);
    if (i < 0) return;
    var j = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: tabs.length - 1 }[e.key];
    if (j == null) return;
    e.preventDefault();
    selectTab(tabs[(j + tabs.length) % tabs.length].dataset.tab, true);
  });

  // Modo oscuro/claro: los colores de los gráficos salen de los tokens.
  if (window.matchMedia) {
    var mq = matchMedia("(prefers-color-scheme: dark)");
    var onScheme = function () { Object.keys(PANELS).forEach(function (k) { dirty[k] = true; }); renderActive(); };
    if (mq.addEventListener) mq.addEventListener("change", onScheme);
  }
  // Filtros desplegados en pantallas anchas; en el teléfono, plegados.
  var wide = matchMedia("(min-width: 901px)");
  function syncFilters() { $("#filters").open = wide.matches || activeFilters() > 0; }

  function start() {
    readHash();
    buildRoomChips();
    $$("[data-rent-only]").forEach(function (el) { el.hidden = !RENT; });
    $("#fallback-table").remove();
    $("#filters").hidden = false;
    $("#tiles").hidden = false;
    $("#tablist").hidden = false;
    syncFilters();
    if (wide.addEventListener) wide.addEventListener("change", syncFilters);
    derive();
    F = filtered();
    ST = statSet(F);
    Object.keys(PANELS).forEach(function (k) { dirty[k] = true; });
    renderTiles();
    syncForm();
    syncExport();
    selectTab(S.tab, false);
  }
  if (window.Chart) {
    window.Chart.defaults.font.family = getComputedStyle(document.body).fontFamily;
    window.Chart.defaults.font.size = 12;
    window.Chart.defaults.locale = "es-AR";
  }
  start();
})();

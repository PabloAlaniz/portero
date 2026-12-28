// Carga Google Tag Manager sin scripts inline (la CSP no los permite). El
// contenedor viene en data-container; solo se sirve si el servidor tiene uno
// configurado (portero serve --tag-manager).
(function () {
  "use strict";
  var me = document.currentScript;
  var id = me && me.getAttribute("data-container");
  if (!/^GTM-[A-Z0-9]+$/.test(id || "")) return;
  window.dataLayer = window.dataLayer || [];
  window.dataLayer.push({ "gtm.start": new Date().getTime(), event: "gtm.js" });
  var s = document.createElement("script");
  s.async = true;
  s.src = "https://www.googletagmanager.com/gtm.js?id=" + encodeURIComponent(id);
  document.head.appendChild(s);
})();

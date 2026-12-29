---
name: portero
description: El libro de novedades donde queda anotado lo que entra, lo que sale y lo que cambia de precio.
colors:
  bg: "#f4f7fb"
  surface: "#fcfdff"
  surface-2: "#eceff0"
  border: "#c5d6e4"
  border-strong: "#8ba3ba"
  text: "#171a2b"
  muted: "#4b556e"
  accent: "#1f3fbf"
  accent-strong: "#172f91"
  accent-soft: "#e3e9fb"
  on-accent: "#ffffff"
  tapa: "#15171c"
  on-tapa: "#eef2f8"
  lomo: "#8e1b2c"
  lomo-vivo: "#e0556c"
  margen: "#dc6f82"
  sello: "#8e1b2c"
  entro: "#1f3fbf"
  down: "#0a7340"
  up: "#b8243a"
  danger: "#b8243a"
  warn-bg: "#fbf1cf"
  err-bg: "#fbe6e8"
  ok-bg: "#e0f2e6"
  series-1: "#2a78d6"
  series-2: "#eb6834"
  series-3: "#1baf7a"
  series-4: "#eda100"
  series-5: "#e87ba4"
typography:
  display:
    fontFamily: "Archivo, ui-sans-serif, system-ui, -apple-system, Segoe UI, Roboto, Arial, sans-serif"
    fontSize: "clamp(2.75rem, 6.4vw, 5.75rem)"
    fontWeight: 800
    lineHeight: 0.95
    letterSpacing: "-0.01em"
    fontVariation: "'wdth' 66"
  cifra:
    fontFamily: "Archivo, ui-sans-serif, system-ui, -apple-system, Segoe UI, Roboto, Arial, sans-serif"
    fontSize: "clamp(2.2rem, 4vw, 3.4rem)"
    fontWeight: 800
    lineHeight: 1.05
    fontVariation: "'wdth' 78"
    fontFeature: "'tnum'"
  headline:
    fontFamily: "Archivo, ui-sans-serif, system-ui, -apple-system, Segoe UI, Roboto, Arial, sans-serif"
    fontSize: "2.1rem"
    fontWeight: 800
    lineHeight: 1.1
    fontVariation: "'wdth' 78"
  title:
    fontFamily: "Archivo, ui-sans-serif, system-ui, -apple-system, Segoe UI, Roboto, Arial, sans-serif"
    fontSize: "1.4rem"
    fontWeight: 800
    lineHeight: 1.1
    fontVariation: "'wdth' 78"
  subtitle:
    fontFamily: "Archivo, ui-sans-serif, system-ui, -apple-system, Segoe UI, Roboto, Arial, sans-serif"
    fontSize: "1.1rem"
    fontWeight: 800
    lineHeight: 1.1
    fontVariation: "'wdth' 78"
  body:
    fontFamily: "Archivo, ui-sans-serif, system-ui, -apple-system, Segoe UI, Roboto, Arial, sans-serif"
    fontSize: "1rem"
    fontWeight: 400
    lineHeight: 1.5
  renglon:
    fontFamily: "Archivo, ui-sans-serif, system-ui, -apple-system, Segoe UI, Roboto, Arial, sans-serif"
    fontSize: "1.05rem"
    fontWeight: 400
    lineHeight: 1.5
  small:
    fontFamily: "Archivo, ui-sans-serif, system-ui, -apple-system, Segoe UI, Roboto, Arial, sans-serif"
    fontSize: "0.875rem"
    fontWeight: 400
    lineHeight: 1.5
  label:
    fontFamily: "Archivo, ui-sans-serif, system-ui, -apple-system, Segoe UI, Roboto, Arial, sans-serif"
    fontSize: "0.9rem"
    fontWeight: 650
    lineHeight: 1.5
  sello:
    fontFamily: "Chivo Mono, ui-monospace, SFMono-Regular, Menlo, Consolas, monospace"
    fontSize: "0.74rem"
    fontWeight: 500
    lineHeight: 1.2
    letterSpacing: "0.02em"
rounded:
  radius: "2px"
spacing:
  gutter: "clamp(1rem, 2.4vw, 2.75rem)"
  rail: "6.5rem"
  renglon: "0.7rem"
  columna: "2.5rem"
  seccion: "3rem"
components:
  tapa:
    backgroundColor: "{colors.tapa}"
    textColor: "{colors.on-tapa}"
    padding: "0.55rem {spacing.gutter}"
  marca:
    backgroundColor: "{colors.on-tapa}"
    textColor: "{colors.tapa}"
    padding: "0.5rem 0.9rem 0.55rem"
  btn:
    backgroundColor: "transparent"
    textColor: "{colors.text}"
    rounded: "{rounded.radius}"
    padding: "0.5rem 1.05rem"
    height: "2.75rem"
  btn-hover:
    backgroundColor: "{colors.text}"
    textColor: "{colors.bg}"
  btn-primary:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.on-accent}"
    rounded: "{rounded.radius}"
    padding: "0.5rem 1.05rem"
    height: "2.75rem"
  btn-primary-hover:
    backgroundColor: "{colors.accent-strong}"
    textColor: "{colors.on-accent}"
  btn-tapa-fill:
    backgroundColor: "{colors.on-tapa}"
    textColor: "{colors.tapa}"
    rounded: "{rounded.radius}"
  input:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.accent-strong}"
    rounded: "{rounded.radius}"
    padding: "0.5rem 0.65rem"
    height: "2.5rem"
  quitar:
    backgroundColor: "{colors.accent-soft}"
    textColor: "{colors.accent-strong}"
    rounded: "{rounded.radius}"
    padding: "0.25rem 0.7rem"
    height: "2.4rem"
  quitar-hover:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.on-accent}"
  mitad-activa:
    backgroundColor: "{colors.text}"
    textColor: "{colors.bg}"
  asiento:
    backgroundColor: "transparent"
    textColor: "{colors.text}"
    typography: "{typography.renglon}"
    padding: "0.7rem 0"
---

# Design System: portero

## Overview

**Creative North Star: "El libro de novedades"**

portero se ve como el libro de tapa dura donde el portero de un edificio anota lo que pasó: tapa negra arriba, lomo bordó pegado al borde izquierdo de la pantalla, una hoja fría con renglones celestes y una línea de margen roja que corre a todo lo alto. Lo que el sitio sabe está impreso en tinta casi negra; lo que alguien anotó o escribió va en azul de birome. Las fechas no se escriben: se sellan, en monoespaciada y en bordó, colgadas del margen.

Todo dato se presenta como un renglón del libro o como una frase, nunca como una pieza suelta. La página no tiene tarjetas, sombras ni paneles de relleno para agrupar contenido: la estructura la dan los renglones (líneas de 1px), el margen de fechas y el ancho completo del navegador. El sistema rechaza el tablero de fichas iguales y la fila de indicadores con número grande.

**Alcance de este documento.** Lo que sigue está tomado de lo construido en la portada, Explorar, la ficha de un aviso, Barrios, Estadísticas, Zonas y las páginas de cuenta (`internal/web/templates/` y la parte de `partials.html` anterior a `jobs-table`). El tablero local (`internal/web/local/templates/`, `results.js`) usa las mismas reglas: el resumen de una búsqueda y su avance son oraciones (`.resumen`), y cada gráfico va sobre la hoja con una regla arriba, sin caja. Las páginas de administración y la comparación con la zona siguen con los bloques `.tiles` y `.cards`: son reglas anteriores remapeadas a los tokens nuevos y no son referencia para superficies nuevas.

**Key Characteristics:**
- Tapa negra, lomo bordó de 0,5rem a la izquierda de toda la página, hoja fría, margen rojo de 1px.
- Un margen fijo de fechas (6,5rem) del que cuelgan los sellos; desaparece por debajo de 860px.
- Una tinta fija por novedad: Entró, Bajó, Subió, Salió.
- Renglones y frases en lugar de tarjetas y fichas de números.
- Sin sombras, sin elevación, radio de 2px.
- Ancho completo del navegador; solo la prosa tiene medida.
- Todo recurso se sirve desde el propio sitio: fuentes, estilos y scripts.

## Colors

Una hoja azulada casi blanca, tinta impresa casi negra, un solo azul de birome para todo lo interactivo, y el bordó del lomo reservado al objeto libro y al sello de las fechas.

### Primary
- **Azul birome** (`accent`): enlaces, botón principal, foco, casillas marcadas y el borde inferior del buscador de la portada. Es también la tinta de «Entró» (`entro`, mismo valor).
- **Azul birome cargado** (`accent-strong`): lo que la persona escribe en un campo y el texto de los filtros aplicados; estado hover del botón principal.
- **Azul lavado** (`accent-soft`): fondo de los filtros aplicados, de una casilla al pasar el cursor y de la fila resaltada de una tabla. Nunca fondo de un bloque de contenido.

### Secondary
- **Bordó del lomo** (`lomo`): la franja izquierda de la página y el filete interior de la marca. Es parte del objeto, no un color de interfaz.
- **Bordó vivo** (`lomo-vivo`): solo sobre la tapa negra, para marcar la sección actual de la navegación y el foco de la marca.
- **Tinta del fechador** (`sello`): el color de todo texto sellado (fechas, folio). En claro coincide con el lomo; en oscuro es un rosado más claro para que se lea.
- **Margen** (`margen`): la línea vertical de 1px de la hoja. No se usa para texto.

### Tertiary
- **Verde de baja** (`down`): la palabra «Bajó» y todo porcentaje negativo de precio.
- **Rojo de suba** (`up`, `danger`): la palabra «Subió», todo porcentaje positivo de precio y los errores.
- **Series** (`series-1` a `series-5`): colores categóricos de los gráficos, en orden fijo. Solo se usan dentro de un gráfico y de su referencia.

### Neutral
- **Hoja** (`bg`): el fondo de toda la página. **Hoja limpia** (`surface`): el fondo de los campos de formulario. **Hoja gris** (`surface-2`): el hueco de una foto que no cargó y el hover de las pestañas de operación.
- **Renglón** (`border`): la línea de 1px entre filas y la grilla de los gráficos. **Renglón fuerte** (`border-strong`): borde de campos y marca de favorito sin activar.
- **Tinta impresa** (`text`): texto, líneas de cierre de sección (1px) y el borde de los botones. **Tinta gris** (`muted`): datos secundarios, encabezados de tabla, y «Salió».
- **Tapa** (`tapa`) y **sobre tapa** (`on-tapa`): cabecera y pie. El texto secundario sobre la tapa es `on-tapa` al 78–80 % de opacidad.
- **Tintes de estado** (`warn-bg`, `err-bg`, `ok-bg`): fondo de avisos del sistema y de etiquetas de estado. Solo para mensajes, nunca para agrupar contenido.

### Modo oscuro
Se activa por preferencia del sistema (`prefers-color-scheme: dark`), sin interruptor. Cada token tiene su par oscuro en el segundo bloque `:root` de `app.css`: la hoja pasa a `#12141a`, la tinta impresa a `#e8eaf2`, el azul birome a `#9db1ff` (con texto `#0e1330` encima), el sello a `#f07a8e`, «Bajó» a `#57cf8f` y «Subió» a `#ff8c98`. La tapa se oscurece a `#08090c` y sigue siendo más oscura que la hoja. La impresión fuerza siempre los valores claros.

### Named Rules
**La regla de la tinta fija.** Cada novedad tiene una palabra y una tinta, siempre las mismas: «Entró» en azul birome (`entro`), «Bajó» en verde (`down`), «Subió» en rojo (`up`), «Salió» en tinta gris (`muted`) y tachado con una línea de 1px. Esos colores no significan otra cosa en ninguna parte de la hoja, y el color nunca va solo: siempre lo acompaña la palabra o el signo del porcentaje.

**La regla de la birome.** El azul es de quien anota: enlaces, acciones y lo que se escribe en un campo. El texto que el sitio imprime por su cuenta va en tinta impresa.

**La regla del sello.** Todo texto sellado usa `sello`. El bordó del lomo (`lomo`) es para superficies y filetes del objeto, no para texto sobre la hoja.

## Typography

**Display Font:** Archivo variable (con respaldo ui-sans-serif, system-ui), usada condensada: el eje de ancho baja a 66–80 % en títulos y cifras y queda en 100 % para leer.
**Body Font:** Archivo variable a ancho normal.
**Label/Mono Font:** Chivo Mono variable (con respaldo ui-monospace), solo para lo sellado y para identificadores.

Una sola familia hace todo el trabajo cambiando de ancho y de peso; la monoespaciada entra únicamente donde el libro usaría un fechador. Las dos se sirven desde `internal/web/static/fonts/` (subconjunto latino, woff2 variable, SIL OFL 1.1; ver `LICENSE.txt` en esa carpeta). Solo Archivo se precarga.

### Hierarchy
- **Display** (800, ancho 66 %, `clamp(2.75rem, 6.4vw, 5.75rem)`, interlineado 0,95): la fecha de hoy en la portada, a escala de cartel. Un único uso por página.
- **Cifra** (800, ancho 78 %, `clamp(2.2rem, 4vw, 3.4rem)`, interlineado 1,05, números tabulares): el precio de hoy en la ficha, entre dos líneas de tinta impresa.
- **Headline** (800, ancho 78 %, 2,1rem, interlineado 1,1): el `h1` de cada página.
- **Title** (800, ancho 78 %, 1,4rem): el `h2` de cada sección. **Subtitle** (1,1rem) para `h3`.
- **Body** (400, 1rem, interlineado 1,5): prosa, con medida de 68ch.
- **Renglón** (400, 1,05rem): el texto de un asiento y la frase de resumen. La palabra de la novedad dentro del renglón va en 800 y ancho 78 %.
- **Small** (400, 0,875rem, `muted`): dónde y qué de un asiento, notas al pie de sección (medida 70ch).
- **Label** (650, 0,9rem): etiquetas y leyendas de formulario. Los encabezados de tabla son 650 a 0,82rem en tinta gris.
- **Sello** (Chivo Mono 500, 0,74rem, mayúsculas, tracking 0,02em, sin corte de línea): fechas y folio.

Los pesos intermedios del eje variable se usan a propósito: 550 para enlaces de la navegación y títulos de aviso en tabla, 650 para botones, etiquetas, montos y porcentajes, 750–800 para títulos.

### Named Rules
**La regla de los números en columna.** Todo monto, porcentaje o conteo lleva números tabulares (`font-variant-numeric: tabular-nums`) y, en tablas y asientos, va alineado a la derecha.

**La regla del fechador.** La monoespaciada es para lo que se sella (fechas con formato `29 DIC 26`, folio) y para identificadores (el número del aviso en la fuente). No se usa para títulos, etiquetas ni cifras.

## Layout

La página usa todo el ancho del navegador: `.page` no tiene `max-width`. Lo único que tiene medida es la prosa (68ch), las notas (70ch), la frase de resumen (80ch) y los avisos del sistema (75ch).

**La hoja.** El cuerpo lleva el lomo como borde izquierdo de 0,5rem. El contenido se separa del borde por `gutter` (`clamp(1rem, 2.4vw, 2.75rem)`) más `rail` (6,5rem), que es el margen de fechas. La línea de margen (1px, `margen`) corre a todo lo alto de la hoja, 1,1rem a la izquierda del contenido. El pie repite el mismo sangrado para que su texto quede alineado con el de la hoja.

**El margen de fechas.** Los asientos, las tablas del libro, la tira de filtros aplicados y las pestañas de operación se extienden hacia la izquierda con un margen negativo igual a `rail`, de modo que su primera columna (el sello) cae dentro del margen y sus líneas cruzan la línea roja. En la lista diaria de la portada la fecha se sella una sola vez por día; los renglones siguientes del mismo día dejan el margen vacío (la fecha queda solo para lectores de pantalla).

**Ritmo.** 3rem entre secciones; 0,7rem arriba y abajo de cada renglón; 1,5rem entre las columnas de un asiento; 2,5rem entre columnas de página.

**Explorar.** Dos columnas: el libro (`minmax(0, 1fr)`) y los filtros a la derecha (19rem; 16rem por debajo de 1100px), fijos al tope con su propio scroll. Los filtros aplicados viven en una tira fija (`position: sticky; top: 0`) sobre los resultados, que repinta la línea de margen al pasar por encima.

**Cortes.**
- **1100px o más:** en la lista diaria, el cuerpo del asiento se abre en dos columnas (qué, y dónde en 17rem) y el monto reserva 21rem.
- **860px o menos:** `rail` pasa a 0; la hoja queda con 1,6rem a la izquierda y la línea de margen a 0,7rem del borde. El sello sube a su propia línea encima del renglón y el monto baja a la izquierda. Las tablas del libro pasan a renglones de dos líneas (precio primero, medidas con su unidad después). Los filtros se pliegan detrás de un botón «Filtros» dentro de la tira de aplicados; sin scripts quedan desplegados arriba de los resultados. La navegación de la tapa pasa a una fila con scroll horizontal. El folio se oculta.
- **Puntero grueso:** todo control chico sube a 2,75rem de alto.

### Named Rules
**La regla del ancho completo.** Ninguna página se encierra en un contenedor centrado. Se limita la medida del texto corrido, no la de la hoja.

**La regla de los filtros a la vista.** Lo que está filtrando los resultados se lee siempre arriba de ellos, en la tira fija, y cada filtro se quita con un toque. Si no hay ninguno, la tira lo dice con una frase.

## Elevation & Depth

Plano. No hay sombras ni capas: `--shadow` vale `none` y ningún elemento flota sobre otro. La profundidad es la del objeto: la tapa y el pie son más oscuros que la hoja, y el lomo la bordea.

**Shadow Vocabulary:** el único `box-shadow` del sistema es un filete interior de 3px (`inset 0 -3px 0`) bajo los enlaces de la navegación de la tapa, usado como subrayado de sección actual (`lomo-vivo`) y de hover (`on-tapa` al 35 %). No es elevación.

La jerarquía entre líneas reemplaza a la elevación: 1px en tinta impresa abre una lista, una tabla o un bloque de cifra; 1px en color renglón separa las filas; 2px en tinta impresa cierra las pestañas de operación.

## Shapes

Esquinas casi rectas: radio de 2px en botones, campos, filtros aplicados, avisos y etiquetas. La marca, la tapa, las pestañas de operación y el buscador de la portada no tienen radio. Las fotos de la galería van sin radio y las miniaturas con 1px.

Los bordes son siempre de 1px, llenos, en tinta impresa (botones, controles segmentados) o en color renglón (filas). La única línea punteada es el borde de una etiqueta de amenity deducida del texto del aviso.

Los íconos son SVG propios en línea de 16px, de un solo trazo de 1,5px con puntas y uniones redondeadas, sin relleno, y heredan el color del texto. Hay dos: la marca de favorito (un señalador, que se rellena en bordó cuando está activo) y la cruz de quitar.

## Components

### Tapa y marca
La cabecera es la tapa del libro: fondo `tapa`, texto `on-tapa`. La marca «portero» es una etiqueta pegada en la tapa: fondo `on-tapa`, texto `tapa`, 800 a ancho 75 % y 1,3rem, con un filete de 1px en `lomo` metido 4px hacia adentro. La navegación son enlaces de peso 550 sin subrayado, al 78 % de opacidad; la sección actual va al 100 % con el filete inferior de 3px en `lomo-vivo`. El pie repite la tapa.

### Botones
Rectos y delineados, sin relleno por defecto.
- **Base:** borde de 1px en tinta impresa, fondo transparente, peso 650, alto mínimo 2,75rem, padding 0,5rem 1,05rem, radio 2px. Hover: se invierte (fondo tinta, texto hoja). Deshabilitado: 45 % de opacidad.
- **Principal:** fondo y borde `accent`, texto `on-accent`; hover en `accent-strong`. Uno por vista como mucho.
- **Chico:** alto 2,4rem (2,75rem con puntero grueso), 0,9rem.
- **Activado** (un aviso ya guardado en una lista): fondo `accent-soft`, borde `accent`, texto `accent-strong`.
- **Peligro:** texto y borde `danger`; hover relleno.
- **Sobre la tapa:** delineado en `on-tapa` al 45 %, o relleno `on-tapa` con texto `tapa` para la acción de crear cuenta.
- **Transición:** color y fondo en 0,15s; se anula con movimiento reducido.

### Campos
Lo que se escribe va en tinta azul (`accent-strong`) sobre `surface`, con borde de 1px `border-strong`, radio 2px y alto mínimo 2,5rem; el texto de ejemplo va en tinta gris. Foco: contorno de 2px `accent` pegado al borde. El buscador de la portada es la variante de renglón: sin caja, solo una línea inferior de 2px `accent` que engrosa a 4px al enfocar, texto de 1,3rem y 3,25rem de alto.

Las listas de casillas son filas de 2rem con el conteo a la derecha en tinta gris; la lista larga hace scroll entre dos renglones (máximo 16rem, o 11rem la corta) y se puede filtrar por texto.

### Mitades (Alquiler / Venta)
La operación divide el libro en mitades. En la portada es un par de radios dibujado como control segmentado (borde de 1px tinta, la mitad elegida invertida). En Explorar son pestañas de carpeta apoyadas sobre una línea de 2px: 800 condensado a 1,1rem, borde de 1px sin base, la actual invertida. El control segmentado chico (períodos: 7, 30, 90 días) sigue la misma lógica a 0,9rem.

### Pestañas de vista
Texto de peso 650 en tinta gris sobre una línea de 1px; la actual pasa a tinta impresa con un subrayado de 3px. Sin fondo ni caja.

### Filtros aplicados
Cada filtro aplicado es un enlace que lo quita: fondo `accent-soft`, borde de 1px `accent`, texto `accent-strong` de peso 600, alto 2,4rem, con la cruz de 12px a la derecha. Hover: relleno `accent` con texto `on-accent`. Al lado, «Limpiar todo» como enlace. La misma pieza se reutiliza en el estado sin resultados para ofrecer qué filtro aflojar.

### Asiento (componente firma)
Un renglón del libro. Grilla de tres columnas: el sello en el margen (`rail`), el cuerpo, y el monto a la derecha. Abre la lista una línea de 1px en tinta impresa; separa cada asiento una línea de 1px en color renglón.
- **Qué:** la palabra de la novedad en su tinta (800 condensado), seguida del título del aviso como enlace con subrayado atenuado al 40 %.
- **Dónde:** operación, barrio y tipo, en small y tinta gris.
- **Monto:** peso 650, tabular, sin corte. Si hubo cambio: el monto anterior tachado en tinta gris y peso 400, el nuevo, y el porcentaje en la tinta de la novedad.
- **Asiento de cierre** («Visto publicado por última vez»): mismo renglón en tinta gris, sin palabra de novedad.
- **Entrada:** solo en la portada, los asientos aparecen con una subida de 0,35rem y fundido en 0,6s (`cubic-bezier(.16, 1, .3, 1)`), escalonados de a 40ms hasta el séptimo. Se anula con movimiento reducido.

### Tabla del libro
Una tabla sin caja: encabezados en tinta gris sobre una línea de 1px en tinta impresa, filas separadas por renglones, primera columna con el sello dentro del margen, números a la derecha y precio en 700. La fila bajo el cursor toma un velo de `accent-soft` al 55 %. Los avisos dados de baja van en tinta gris con «salió el …» tachado. Por debajo de 860px cada fila pasa a un renglón de dos líneas.

### Resumen en frase
Los totales de una búsqueda se escriben: «34 avisos activos con precio en USD. La mitad pide entre … y …; el del medio, …». Va a 1,05rem, con las cifras en negrita y tabulares, y lo que queda fuera de la cuenta como segunda oración en tinta gris. En la ficha, el precio de hoy es una sola cifra grande entre dos líneas, con una oración debajo que dice con cuánto entró y cuánto cambió.

### Gráficos
Se dibujan directo sobre la hoja: sin marco, sin fondo, con una leyenda corta en tinta gris arriba. Grilla en color renglón, ejes en tinta gris, tipografía Archivo, líneas de 2px sin suavizado (escalonadas para precios), sin animación; alto de 260px (240px cuando van en grilla). Los colores salen de los tokens (`accent`, `down`, `up`, `series-*`), así siguen al modo oscuro.

En la ficha, el gráfico aparece solo cuando el historial tiene tres o más montos anotados; con menos, alcanzan los renglones. En la pestaña Evolución de Explorar, la serie semanal se grafica desde la segunda semana con datos; antes de eso se explica en una frase cuánto hay.

### Estados vacíos y avisos
El vacío es prosa en tinta gris (medida 68ch), sin ilustración ni caja. Cuando una búsqueda no trae avisos porque nadie anotó la zona, se ofrecen los pasos para correrla y aportarla como lista numerada con renglones y numeración en mono; cuando el filtro es muy estrecho, se ofrecen los filtros a quitar. Los avisos del sistema son la única pieza con fondo: tinte de estado, borde de 1px y radio 2px.

### Foco y enlaces
Foco visible en todo: contorno de 2px `accent` separado 2px (en la tapa, `on-tapa`). Los enlaces van siempre subrayados (1px, separado 0,18em) y engrosan a 2px al pasar el cursor. Primer elemento de cada página: «Saltar al contenido».

## Do's and Don'ts

### Do:
- **Usá** la misma palabra y la misma tinta para cada novedad: Entró `entro`, Bajó `down`, Subió `up`, Salió `muted` tachado.
- **Sellá** las fechas en Chivo Mono con el color `sello` y colgalas del margen de 6,5rem; por debajo de 860px, ponelas en su propia línea encima del renglón.
- **Escribí** los resúmenes de números como una oración con las cifras en negrita.
- **Separá** con líneas de 1px: tinta impresa para abrir un bloque, color renglón entre filas.
- **Dejá** que la hoja ocupe todo el ancho del navegador y limitá solo la medida de la prosa (68ch).
- **Mantené** los filtros aplicados en la tira fija sobre los resultados, cada uno quitable con un toque.
- **Dibujá** los gráficos sobre la hoja, con colores tomados de los tokens, y solo cuando hay datos suficientes: tres o más montos en un historial, dos o más semanas en una serie.
- **Serví** todo desde el propio sitio: fuentes en `static/fonts/`, estilos en `app.css`, comportamiento en `app.js` enganchado por atributos `data-*`.
- **Definí** cada token nuevo en los dos bloques `:root` (claro y oscuro) y también en los valores de impresión si afecta al papel.
- **Usá** radio de 2px (`--radius`) en todo control con caja.

### Don't:
- **No** uses tarjetas, sombras ni paneles con fondo para agrupar contenido.
- **No** armes filas de fichas con número grande y etiqueta para resumir una búsqueda o un aviso.
- **No** encierres la página en un contenedor con `max-width`.
- **No** uses el verde, el rojo o el tachado para otra cosa que una novedad de precio o de baja; tampoco el color solo, sin su palabra o su signo.
- **No** escribas estilos ni scripts en línea (`style=""`, `<style>`, `onclick`, `<script>` con contenido): la política de seguridad de contenido del sitio los bloquea. Tampoco cargues fuentes, hojas de estilo o scripts de otro dominio.
- **No** uses la monoespaciada para títulos, etiquetas o cifras: es del fechador.
- **No** uses `lomo` como color de texto sobre la hoja; el texto sellado usa `sello`.
- **No** tomes como modelo los bloques heredados de `app.css` (`.tiles`, `.cards`): están remapeados a los tokens pero todavía no fueron rediseñados. Para cifras por categoría usá una tabla corta (`.tabla-corta`) o una oración (`.resumen`).
- **No** muestres un gráfico con uno o dos puntos como si fuera una tendencia.

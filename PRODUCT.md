# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

El visitante principal de portero.ar es **quien busca vivienda**: una persona que quiere alquilar o comprar en Argentina y necesita saber si el precio de un aviso es razonable y cuáles bajaron. No es técnica y no conoce el proyecto.

Audiencias secundarias: quien mira el mercado sin buscar un aviso puntual (precios por barrio y su evolución) y quien ya corre la herramienta en su computadora y aporta búsquedas.

## Product Purpose

portero sigue el mercado inmobiliario como el portero de un edificio: ve lo que entra, lo que sale y lo que cambia. Lee avisos de portales inmobiliarios, guarda el historial de cada uno y muestra cómo cambian los precios. Funciona cuando el visitante sale sabiendo si un precio es razonable para su barrio y qué pasó con un aviso desde que se publicó.

## Positioning

Dos cosas que un portal inmobiliario no puede decir:

- **Historial de precios.** Cada aviso muestra cuánto pedía antes, cuándo bajó o subió y cuándo se dio de baja.
- **Hecho por la comunidad.** Los datos los aporta la gente que busca desde su propia computadora y elige compartir; no hay un crawler central.

Proyecto independiente, sin relación con ningún portal.

## Operating Context

- **Web pública (portero.ar):** explorar avisos con filtros, ficha de cada aviso con su historial, precios por barrio, estadísticas del mercado y frescura de cada zona. Explorar no requiere cuenta; la cuenta sirve para guardar búsquedas, favoritos y comparaciones.
- **Tablero local (`portero app`):** la misma herramienta en la computadora de cada persona, con formulario de búsqueda, avance en vivo y resultados. Comparte estilos y lenguaje visual con la web pública.
- **Línea de comandos:** búsquedas, exportación y alertas por Telegram, Slack o webhook.

## Capabilities and Constraints

- Una zona aparece en la web solo si alguien la buscó y la aportó; cada zona está tan al día como su último aporte.
- La historia se acumula desde que portero empezó a registrar; no hay histórico anterior. Las series cortas son un estado normal.
- Las fuentes se nombran por su nombre real («Zonaprop», «MercadoLibre»), nunca «Fuente 1».
- Las fotos se enlazan desde la fuente; no se alojan.
- Renderizado en servidor con templates de Go y htmx. La política de seguridad de contenido prohíbe estilos y scripts en línea y fuentes externas: todo recurso se sirve desde el propio sitio.
- Idioma: español rioplatense, con voseo.

## Brand Commitments

- Nombre: **portero**. La marca de ningún portal va en el nombre del proyecto.
- La metáfora del portero del edificio es la voz del producto.
- Un mismo mundo visual para la web pública y el tablero local.

## Evidence on Hand

- Datos reales en producción: avisos activos, medianas por barrio y por ambientes, series semanales, cantidad de zonas y aportantes.
- No hay testimonios, prensa, logotipo diseñado ni ilustraciones. No inventarlos.

## Product Principles

1. El historial es el producto: lo que cambió importa más que lo que hay.
2. Decir de dónde sale cada dato y qué tan fresco está.
3. Hablarle a quien busca vivienda, no a quien administra el sistema.
4. Los pocos datos se muestran como pocos datos, no como tendencia.
5. Explorar es libre; la cuenta nunca es una barrera.

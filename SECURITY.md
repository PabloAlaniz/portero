# Seguridad

## Versiones con soporte

Solo la última versión publicada en
[Releases](https://github.com/PabloAlaniz/portero/releases) recibe
arreglos de seguridad.

## Cómo reportar una vulnerabilidad

**No abras un issue público.** Usá el reporte privado de GitHub: pestaña
**Security** del repo → **Report a vulnerability**
([enlace directo](https://github.com/PabloAlaniz/portero/security/advisories/new)).

Contá, si podés:

- qué parte afecta (CLI, `portero app`, `portero serve`, aportes, imagen Docker…);
- cómo reproducirlo, con la versión (`portero version`) y el sistema;
- qué impacto ves (lectura de datos ajenos, ejecución de código, etc.).

Respondemos dentro de los 7 días. Una vez confirmado, acordamos con vos la
fecha de publicación del arreglo y del aviso, y te damos crédito si querés.

## Qué entra

- `portero serve` y la web compartida: autenticación, sesiones, CSRF,
  inyección, acceso a datos de otros usuarios, endpoint de aportes.
- `portero app`: la web local escucha solo en `127.0.0.1`; cualquier forma de
  alcanzarla desde otro origen o desde la red es un problema de seguridad.
- Firma de webhooks (`X-Portero-Signature`), manejo de credenciales y claves
  de aportante.
- Binarios e imagen Docker publicados.

## Qué no entra

- Bloqueos o cambios en las fuentes (son cambios del sitio, no
  vulnerabilidades de portero): abrí un issue normal.
- Instancias de `portero serve` que corre otra persona.

package ports

import (
	"net/url"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// Source es todo lo que los casos de uso necesitan de una fuente de avisos
// (un portal, una inmobiliaria…). Sumar una fuente es implementar esta
// interfaz en internal/sources/<id> y registrarla en internal/app: ni el
// dominio, ni los ports, ni los casos de uso cambian. Cada implementación
// tiene que pasar el kit de conformidad de internal/sources/sourcetest.
type Source interface {
	Info() SourceInfo
	Policy() SourcePolicy
	// SearchURL arma la URL de la página `page` (1-based) de la búsqueda.
	// Devuelve domain.ErrInvalidQuery si la fuente no admite algún filtro.
	SearchURL(q domain.SearchQuery, page int) (string, error)
	// DetailURL acepta el id del aviso en la fuente o una URL de ficha.
	DetailURL(idOrURL string) (string, error)
	// ListingID devuelve el id del aviso si rawURL es una ficha de la fuente.
	// Tiene que ser estricta con la forma de la URL (la ruta de una ficha,
	// no cualquier página que termine parecido ni el id en la query): la
	// ficha de un aviso aportado es lo que el servidor baja para verificarlo.
	ListingID(rawURL string) (id string, ok bool)
	// Owns indica si la URL es del sitio de la fuente (cualquier página).
	Owns(rawURL string) bool
	// ParseListingPage lee una página de resultados. Los avisos salen con
	// Source = Info().ID y su ID, el de la fuente (sin "/" ni espacios).
	// Paging.TotalPages tiene que venir informado (0 solo si la búsqueda no
	// tiene resultados): los casos de uso lo usan para saber si una vuelta
	// fue completa y marcar bajas. Sin datos reconocibles devuelve ErrNoData.
	ParseListingPage(body []byte, pageURL string) (domain.SearchResultPage, error)
	// ParseDetail lee la ficha de un aviso (con Source = Info().ID).
	ParseDetail(body []byte, pageURL string) (domain.Listing, error)
}

// SourceInfo describe una fuente.
type SourceInfo struct {
	ID      domain.SourceID // "zonaprop"
	Name    string          // "Zonaprop": lo que ve el usuario
	BaseURL string          // la efectiva (con el override de la config)
	// PhotoHosts son los dominios desde los que la fuente sirve sus fotos
	// ("cdn.com" incluye sus subdominios). La web pública solo muestra fotos
	// de estos dominios y un aporte no puede traer fotos de otros.
	PhotoHosts []string
}

// OwnsPhoto indica si rawURL es una foto servida por la fuente: https y de
// uno de sus PhotoHosts (o de un subdominio).
func (i SourceInfo) OwnsPhoto(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, h := range i.PhotoHosts {
		if h = strings.ToLower(h); h != "" && (host == h || strings.HasSuffix(host, "."+h)) {
			return true
		}
	}
	return false
}

// SourcePolicy son las reglas de cortesía y forma de la fuente.
type SourcePolicy struct {
	// PageSize es la cantidad de avisos por página de resultados.
	PageSize int
	// MaxPagesPerSearch es el tope de páginas que se piden de una misma
	// búsqueda (0 = sin tope propio). Una
	// búsqueda más larga se parte por precio (ver PriceSplit) o se trunca.
	MaxPagesPerSearch int
	// PriceSplit indica que partir una búsqueda en dos rangos de precio la
	// cubre entera: la fuente filtra por precio en una moneda y convierte
	// los avisos publicados en otra. Sin esto, no se parte: se trunca.
	PriceSplit bool
	// MinWatchInterval es el intervalo mínimo de `watch` contra el sitio
	// real (0 = sin mínimo, p. ej. contra un sitio de prueba).
	MinWatchInterval time.Duration
	// Fetcher es el método de descarga que necesita el sitio ("browser");
	// vacío = el de siempre. Lo que el usuario elige con --fetcher manda.
	Fetcher string
	// SplitCurrency es la moneda en la que se parte por precio; vacía = la
	// habitual de la operación (domain.Operation.DefaultCurrency).
	SplitCurrency domain.Currency
	// StableSort es el orden con el que recorrer una búsqueda entera si el
	// pedido puede repetir y saltear avisos entre páginas (p. ej. por precio,
	// cuando el sitio no desempata); vacío = el pedido.
	StableSort domain.SortOrder
	// NotFoundIsEmpty indica que el sitio contesta 404 a una búsqueda sin
	// resultados. Solo se usa para los rangos de precio en que se partió una
	// búsqueda que sí los tenía.
	NotFoundIsEmpty bool
	// Private indica que lo que se lee de la fuente no se aporta a la web
	// compartida: queda en la salida local.
	Private bool
}

// SearchURLParser es una capacidad opcional: convertir una URL de búsqueda
// pegada del navegador en una búsqueda (con Query.Native).
type SearchURLParser interface {
	ParseSearchURL(rawURL string) (domain.SearchQuery, error)
}

// BlockDetector es una capacidad opcional: reconocer, por la URL a la que
// terminó llegando un pedido, que el sitio lo frenó (p. ej. lo mandó a una
// página de verificación) en vez de responderlo. El caso de uso lo informa
// como *ChallengeError y no como una redirección a otra búsqueda.
type BlockDetector interface {
	// Blocked devuelve el motivo y true si finalURL es una página de bloqueo.
	Blocked(finalURL string) (reason string, ok bool)
}

// SitemapSource es una capacidad opcional: la fuente publica un sitemap de
// avisos que el servidor lee para saber qué se publicó sin paginar.
type SitemapSource interface {
	Source
	SitemapIndexURL() string
	// ParseSitemap lee un índice (Index, solo archivos que listan avisos) o
	// una lista de avisos (Entries, con Source = Info().ID).
	ParseSitemap(body []byte) (domain.Sitemap, error)
}

// SourceCatalog son las fuentes registradas.
type SourceCatalog interface {
	// Get devuelve la fuente pedida; id vacío = Default(). Un id desconocido
	// devuelve un error que lista los válidos.
	Get(id domain.SourceID) (Source, error)
	Default() Source
	// ByURL busca la fuente dueña de una URL (ver Source.Owns).
	ByURL(rawURL string) (Source, bool)
	All() []Source
}

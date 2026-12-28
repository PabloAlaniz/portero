package usecase

import (
	"context"
	"fmt"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// SearchInput son los parámetros de SearchListings.
type SearchInput struct {
	Query domain.SearchQuery
	// Pages es la cantidad máxima de páginas a recorrer (>=1).
	Pages int
	// Details: cuántas fichas visitar para completar los avisos (0 = ninguna).
	Details int
}

// SearchOutput es el resultado de SearchListings.
type SearchOutput struct {
	Listings []domain.Listing
	Paging   domain.Paging
	Pages    int
}

// SearchListings recorre las primeras N páginas de una búsqueda, deduplica
// por id y opcionalmente completa con la ficha. Si se pasa un exporter, escribe
// cada página a medida que llega.
type SearchListings struct {
	loader pageLoader
	out    ports.ListingExporter // opcional
}

// NewSearchListings construye el caso de uso.
func NewSearchListings(d Deps, out ports.ListingExporter) *SearchListings {
	return &SearchListings{loader: pageLoader{d: d}, out: out}
}

// Execute ejecuta la búsqueda.
func (uc *SearchListings) Execute(ctx context.Context, in SearchInput) (SearchOutput, error) {
	if err := in.Query.Validate(); err != nil {
		return SearchOutput{}, err
	}
	if in.Pages < 1 {
		in.Pages = 1
	}
	src, err := uc.loader.source(in.Query.Source)
	if err != nil {
		return SearchOutput{}, err
	}
	var out SearchOutput
	seen := map[string]bool{}
	detailsLeft := in.Details
	for page := 1; page <= in.Pages; page++ {
		u, err := src.SearchURL(in.Query, page)
		if err != nil {
			return out, err
		}
		res, err := uc.loader.loadListingPage(ctx, src, u)
		if err != nil {
			return out, fmt.Errorf("página %d: %w", page, err)
		}
		out.Pages++
		if page == 1 {
			out.Paging = res.Paging
		}
		fresh := make([]domain.Listing, 0, len(res.Listings))
		for _, li := range res.Listings {
			if li.Validate() != nil || seen[li.ID] {
				continue
			}
			seen[li.ID] = true
			if detailsLeft > 0 {
				detailsLeft--
				li = enrichWithDetail(ctx, uc.loader, src, li)
			}
			fresh = append(fresh, li)
		}
		out.Listings = append(out.Listings, fresh...)
		if uc.out != nil && len(fresh) > 0 {
			if err := uc.out.Write(ctx, fresh...); err != nil {
				return out, fmt.Errorf("exportando: %w", err)
			}
		}
		if len(res.Listings) == 0 || (res.Paging.TotalPages > 0 && page >= res.Paging.TotalPages) {
			break
		}
	}
	return out, nil
}

// enrichWithDetail visita la ficha; si falla, deja el aviso como estaba.
func enrichWithDetail(ctx context.Context, l pageLoader, src ports.Source, li domain.Listing) domain.Listing {
	out, _ := tryDetail(ctx, l, src, li)
	return out
}

// tryDetail es enrichWithDetail devolviendo el error (para cortar ante el
// anti-bot en vez de seguir insistiendo ficha por ficha).
func tryDetail(ctx context.Context, l pageLoader, src ports.Source, li domain.Listing) (domain.Listing, error) {
	if src == nil || li.URL == "" {
		return li, nil
	}
	d, err := l.loadDetail(ctx, src, li.URL)
	if err != nil {
		l.d.logger().Warn("no se pudo leer la ficha", "id", li.ID, "err", err)
		return li, err
	}
	out := li.MergeDetail(d)
	// Las fichas van despacio (un pedido cada una): sin esta línea una
	// corrida con --details parece colgada entre página y página.
	l.d.logger().Info("ficha obtenida", "fuente", src.Info().ID, "id", li.ID, "vistas", intOrZero(out.Views), "dias_publicado", intOrZero(out.DaysOnline))
	return out, nil
}

func intOrZero(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

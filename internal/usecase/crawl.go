package usecase

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// CrawlInput son los parámetros del crawl.
type CrawlInput struct {
	Query domain.SearchQuery
	// MaxPagesPerSearch: si una búsqueda tiene más páginas, se parte por rango
	// de precio (si SplitByPrice) o se trunca.
	MaxPagesPerSearch int
	SplitByPrice      bool
	MaxSplitDepth     int
	// MaxPages es el tope total de páginas pedidas en esta corrida (0 = sin tope).
	MaxPages int
	// MaxListings corta cuando se exportaron tantos avisos nuevos (0 = sin tope).
	MaxListings int
	// Details: fichas a visitar en esta corrida (0 = ninguna).
	Details int
	// WantDetail, si no es nil, decide aviso por aviso si visitar su ficha
	// (vistas, días publicado, descripción), sin el tope de Details.
	WantDetail func(domain.Listing) bool
	// ResumeKey identifica el checkpoint; vacío = no reanudar ni guardar.
	ResumeKey string
	// MaxConsecutiveChallenges corta el crawl (circuit breaker) tras N páginas
	// seguidas bloqueadas por el anti-bot (ya reintentadas).
	MaxConsecutiveChallenges int
	// OnProgress, si no es nil, se llama después de cada página.
	OnProgress func(CrawlProgress)
}

// CrawlProgress es el avance de un crawl, contando lo hecho antes de una
// reanudación.
type CrawlProgress struct {
	Pages    int // páginas pedidas
	Listings int // avisos distintos guardados
	Total    int // avisos que informa la fuente para la búsqueda entera (0 = todavía no se sabe)
	// Last es la página que se acaba de leer (vacía si el paso no leyó
	// nada, p. ej. un challenge que se va a reintentar).
	Last CrawlStep
}

// CrawlStep describe una página leída: qué sub-búsqueda, qué página y qué
// trajo. Sirve para mostrar el avance en detalle.
type CrawlStep struct {
	Page       int
	TotalPages int
	// Range es el rango de precio de la sub-búsqueda (nil = sin rango).
	Range *domain.PriceRange
	Found int // avisos en la página
	New   int // avisos que no se habían visto
	// Split: la búsqueda tenía demasiadas páginas y se partió en dos rangos
	// (los avisos de esta página llegan por los rangos hijos).
	Split  bool
	Ranges []domain.PriceRange // los dos rangos hijos, si Split
}

// CrawlStats resume una corrida.
type CrawlStats struct {
	Pages       int `json:"pages"`
	NewListings int `json:"new_listings"`
	Duplicates  int `json:"duplicates"`
	Splits      int `json:"splits"`
	Truncated   int `json:"truncated"`
	Details     int `json:"details"` // fichas visitadas con éxito
	// DetailsBlocked: se dejaron de pedir fichas por el anti-bot.
	DetailsBlocked bool `json:"details_blocked,omitempty"`
	Resumed        bool `json:"resumed"`
	Completed      bool `json:"completed"`
}

// NothingRead indica que la corrida terminó sin leer ninguna página: la
// fuente salteó la búsqueda entera (la redirige o no la tiene). No es una
// búsqueda sin resultados, y no sirve para dar avisos de baja.
func (s CrawlStats) NothingRead() bool {
	return s.Completed && s.Pages == 0 && !s.Resumed
}

// ErrNothingRead es el error de una corrida que no leyó ninguna página.
var ErrNothingRead = errors.New("la búsqueda no devolvió ninguna página: ¿ubicación, tipo u operación inválidos? (la fuente redirige o da 404)")

// ErrCrawlAborted indica que el crawl se cortó por demasiados challenges.
var ErrCrawlAborted = errors.New("crawl abortado por challenges anti-bot consecutivos")

// Crawl recorre una búsqueda completa: pagina, deduplica por id, parte por
// precio las búsquedas que no entran en MaxPagesPerSearch, guarda checkpoint
// después de cada página y exporta en streaming.
type Crawl struct {
	loader pageLoader
	out    ports.ListingExporter
	store  ports.CheckpointStore // opcional
}

// NewCrawl construye el caso de uso.
func NewCrawl(d Deps, out ports.ListingExporter, store ports.CheckpointStore) *Crawl {
	return &Crawl{loader: pageLoader{d: d}, out: out, store: store}
}

// Execute corre (o reanuda) el crawl.
func (uc *Crawl) Execute(ctx context.Context, in CrawlInput) (CrawlStats, error) {
	if err := in.Query.Validate(); err != nil {
		return CrawlStats{}, err
	}
	src, err := uc.loader.source(in.Query.Source)
	if err != nil {
		return CrawlStats{}, err
	}
	r := &crawlRun{uc: uc, src: src, in: in.withDefaults(src.Policy()), log: uc.loader.d.logger(), state: domain.NewCrawlState(in.Query)}
	r.detailsLeft = r.in.Details
	if err := r.restore(ctx); err != nil {
		return r.stats, err
	}
	for len(r.state.Frontier) > 0 {
		if r.limitReached() {
			return r.stats, r.save(ctx)
		}
		if err := r.step(ctx); err != nil {
			return r.stats, err
		}
		if r.in.OnProgress != nil {
			r.in.OnProgress(CrawlProgress{Pages: r.state.Pages, Listings: r.state.Listings, Total: r.state.Total, Last: r.last})
		}
	}
	r.state.Completed = true
	r.stats.Completed = true
	return r.stats, r.save(ctx)
}

// withDefaults completa los parámetros y aplica la política de la fuente:
// nunca más páginas por búsqueda que las que permite, y sin partir por
// precio si la fuente no lo admite.
func (in CrawlInput) withDefaults(p ports.SourcePolicy) CrawlInput {
	if p.MaxPagesPerSearch > 0 && (in.MaxPagesPerSearch <= 0 || in.MaxPagesPerSearch > p.MaxPagesPerSearch) {
		in.MaxPagesPerSearch = p.MaxPagesPerSearch
	}
	if in.MaxPagesPerSearch <= 0 {
		in.MaxPagesPerSearch = 50
	}
	if !p.PriceSplit {
		in.SplitByPrice = false
	}
	if in.MaxSplitDepth <= 0 {
		in.MaxSplitDepth = 30
	}
	if in.MaxConsecutiveChallenges <= 0 {
		in.MaxConsecutiveChallenges = 2
	}
	return in
}

// crawlRun es el estado mutable de una corrida.
type crawlRun struct {
	uc          *Crawl
	src         ports.Source
	in          CrawlInput
	log         *slog.Logger
	state       domain.CrawlState
	stats       CrawlStats
	detailsLeft int
	// detailsBlocked: el anti-bot frenó una ficha; no se piden más.
	detailsBlocked bool
	challenges     int       // challenges consecutivos
	last           CrawlStep // la página del último paso (para OnProgress)
}

// restore carga el checkpoint si hay uno sin completar.
func (r *crawlRun) restore(ctx context.Context) error {
	if r.uc.store == nil || r.in.ResumeKey == "" {
		return nil
	}
	st, ok, err := r.uc.store.Load(ctx, r.in.ResumeKey)
	if err != nil {
		return fmt.Errorf("leyendo checkpoint: %w", err)
	}
	if ok && !st.Completed {
		r.state = st
		r.stats.Resumed = true
		r.log.Info("reanudando crawl", "pendientes", len(st.Frontier), "vistos", len(st.Seen))
	}
	return nil
}

func (r *crawlRun) save(ctx context.Context) error {
	if r.uc.store == nil || r.in.ResumeKey == "" {
		return nil
	}
	return r.uc.store.Save(ctx, r.in.ResumeKey, r.state)
}

func (r *crawlRun) limitReached() bool {
	if r.in.MaxPages > 0 && r.stats.Pages >= r.in.MaxPages {
		r.log.Info("tope de páginas alcanzado", "paginas", r.stats.Pages)
		return true
	}
	if r.in.MaxListings > 0 && r.stats.NewListings >= r.in.MaxListings {
		r.log.Info("tope de avisos alcanzado", "avisos", r.stats.NewListings)
		return true
	}
	return false
}

// step procesa la próxima página del primer nodo de la frontera.
func (r *crawlRun) step(ctx context.Context) error {
	node := &r.state.Frontier[0]
	r.last = CrawlStep{}
	q := node.Query
	// Con un tope importa cuáles vienen primero; sin tope, que vengan todos.
	if s := r.src.Policy().StableSort; s != "" && r.in.MaxPages <= 0 && r.in.MaxListings <= 0 {
		q.Sort = s
	}
	u, err := r.src.SearchURL(q, node.NextPage)
	if err != nil {
		return err
	}
	page, err := r.uc.loader.loadListingPage(ctx, r.src, u)
	if err != nil {
		return r.handleLoadError(ctx, u, err)
	}
	r.challenges = 0
	r.stats.Pages++
	r.state.Pages++
	r.last = CrawlStep{Page: node.NextPage, TotalPages: page.Paging.TotalPages, Found: len(page.Listings)}
	if p := node.Query.Price; p != nil {
		pr := *p
		r.last.Range = &pr
	}

	if node.NextPage == 1 {
		if node.Depth == 0 {
			r.state.Total = page.Paging.Total
		}
		node.TotalPages = page.Paging.TotalPages
		if node.TotalPages > r.in.MaxPagesPerSearch && r.trySplit(node, page.Paging) {
			// Los avisos de esta página aparecerán en los hijos; no se exportan acá.
			r.last.Split = true
			r.last.Ranges = []domain.PriceRange{*r.state.Frontier[0].Query.Price, *r.state.Frontier[1].Query.Price}
			return r.save(ctx)
		}
	}
	before := r.state.Listings
	if err := r.emit(ctx, page.Listings); err != nil {
		return err
	}
	r.last.New = r.state.Listings - before
	r.advance(node, len(page.Listings))
	return r.save(ctx)
}

// handleLoadError decide si un error de carga corta el crawl (lo devuelve) o
// se puede seguir (devuelve nil).
func (r *crawlRun) handleLoadError(ctx context.Context, u string, err error) error {
	switch {
	case r.emptyRange(err):
		// La búsqueda que se partió tenía avisos; en este rango no hay.
		r.challenges = 0
		r.log.Debug("rango sin avisos", "url", u)
		r.state.Frontier = r.state.Frontier[1:]
		return r.save(ctx)
	case ports.IsChallenge(err):
		r.challenges++
		if r.challenges >= r.in.MaxConsecutiveChallenges {
			_ = r.save(ctx)
			return fmt.Errorf("%w: %w", ErrCrawlAborted, err)
		}
		return nil // se reintenta el mismo nodo
	case errors.Is(err, ErrRedirected), errors.Is(err, ports.ErrNoData):
		r.log.Warn("salteo búsqueda", "url", u, "err", err)
		r.state.Frontier = r.state.Frontier[1:]
		return r.save(ctx)
	default:
		_ = r.save(ctx)
		return err
	}
}

// emptyRange indica si err es la forma en que la fuente dice que un rango de
// precio (de una búsqueda partida) no tiene avisos.
func (r *crawlRun) emptyRange(err error) bool {
	var se *ports.StatusError
	return r.src.Policy().NotFoundIsEmpty && r.state.Frontier[0].Depth > 0 && r.state.Frontier[0].NextPage == 1 &&
		errors.As(err, &se) && se.StatusCode == http.StatusNotFound
}

// trySplit reemplaza el nodo por dos mitades de precio. Si no se puede partir,
// marca la búsqueda como truncada y devuelve false.
func (r *crawlRun) trySplit(node *domain.CrawlNode, paging domain.Paging) bool {
	if r.in.SplitByPrice && node.Query.Splittable() && node.Depth < r.in.MaxSplitDepth {
		if lo, hi, ok := node.Query.EffectivePriceRange(r.src.Policy().SplitCurrency).Split(); ok {
			r.log.Info("parto búsqueda por precio", "total", paging.Total, "paginas", node.TotalPages,
				"rango_bajo", fmt.Sprintf("%d-%d", lo.Min, lo.Max), "rango_alto", fmt.Sprintf("%d-%d", hi.Min, hi.Max))
			children := []domain.CrawlNode{
				{Query: node.Query.WithPrice(lo), NextPage: 1, Depth: node.Depth + 1},
				{Query: node.Query.WithPrice(hi), NextPage: 1, Depth: node.Depth + 1},
			}
			r.state.Frontier = append(children, r.state.Frontier[1:]...)
			r.stats.Splits++
			return true
		}
	}
	r.stats.Truncated++
	r.log.Warn("búsqueda truncada", "paginas", node.TotalPages, "tope", r.in.MaxPagesPerSearch)
	return false
}

// emit deduplica, completa con fichas y exporta los avisos nuevos.
func (r *crawlRun) emit(ctx context.Context, listings []domain.Listing) error {
	fresh := make([]domain.Listing, 0, len(listings))
	for _, li := range listings {
		if li.Validate() != nil {
			continue
		}
		if !r.state.MarkSeen(li.ID) {
			r.stats.Duplicates++
			continue
		}
		switch {
		case r.in.WantDetail != nil:
			if !r.detailsBlocked && r.in.WantDetail(li) {
				var err error
				li, err = tryDetail(ctx, r.uc.loader, r.src, li)
				switch {
				case err == nil:
					r.stats.Details++
				case ports.IsChallenge(err):
					// Las fichas están bloqueadas: se sigue con el listado
					// (precios, bajas) sin insistir con el resto.
					r.detailsBlocked = true
					r.stats.DetailsBlocked = true
					r.log.Warn("fichas bloqueadas por el anti-bot: el resto de la vuelta sigue sin fichas")
				}
			}
		case r.detailsLeft > 0:
			r.detailsLeft--
			li = enrichWithDetail(ctx, r.uc.loader, r.src, li)
			if li.DetailLoaded {
				r.stats.Details++
			}
		}
		fresh = append(fresh, li)
	}
	if len(fresh) > 0 {
		if err := r.uc.out.Write(ctx, fresh...); err != nil {
			return fmt.Errorf("exportando: %w", err)
		}
	}
	r.stats.NewListings += len(fresh)
	r.state.Listings += len(fresh)
	return nil
}

// advance pasa a la página siguiente o saca el nodo de la frontera.
func (r *crawlRun) advance(node *domain.CrawlNode, got int) {
	last := node.TotalPages
	if last == 0 || last > r.in.MaxPagesPerSearch {
		last = r.in.MaxPagesPerSearch
	}
	if got == 0 || node.NextPage >= last {
		// Sin total informado y con la última página llena, puede haber más:
		// no se da la búsqueda por completa (no marca bajas).
		if node.TotalPages == 0 && got > 0 && got >= r.src.Policy().PageSize {
			r.stats.Truncated++
			r.log.Warn("búsqueda truncada: la fuente no informó el total", "tope", r.in.MaxPagesPerSearch)
		}
		r.state.Frontier = r.state.Frontier[1:]
	} else {
		node.NextPage++
	}
}

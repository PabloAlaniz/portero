package main

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/observe"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
	"github.com/pabloalaniz/portero/internal/web/local"
)

// liveReporter traduce lo que pasa en una búsqueda (pedidos, esperas,
// páginas, fichas) a mensajes para la web local: los contadores, la línea
// "ahora" y el registro de actividad.
type liveReporter struct {
	sink local.Sink
	src  ports.Source // la fuente de la búsqueda (reconoce sus fichas y su tope)

	mu sync.Mutex
	p  local.Progress
}

func newLiveReporter(sink local.Sink, src ports.Source, key string) *liveReporter {
	return &liveReporter{sink: sink, src: src, p: local.Progress{Key: key, Now: "Pidiendo la primera página para saber cuántos avisos hay…"}}
}

func (r *liveReporter) publish() { r.sink.Progress(r.p) }

// onFetch se llama al empezar y al terminar cada pedido a la fuente.
func (r *liveReporter) onFetch(ev observe.FetchEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !ev.Done {
		if !r.p.InDetails() {
			// En la etapa de fichas, la línea la arma detailStart (con el título).
			r.p.Now = "Pidiendo " + r.describeURL(ev.URL) + "…"
		}
		r.publish()
		return
	}
	// En las fichas, el resultado lo cuenta detailDone (una línea por
	// ficha); acá solo el anti-bot, que corta la etapa.
	if ev.Err != nil && (!r.p.InDetails() || ports.IsChallenge(ev.Err)) {
		r.sink.Activity(local.Activity{Text: fetchProblem(ev, r.describeURL(ev.URL)), Warn: true})
	}
}

// onWait se llama antes de cada espera (cortesía entre pedidos o reintento).
func (r *liveReporter) onWait(d time.Duration, retry bool) {
	reason := "Pausa de cortesía con la fuente"
	if retry {
		reason = "Reintento"
	}
	r.sink.Wait(d, reason)
}

// crawl se llama después de cada página del listado.
func (r *liveReporter) crawl(p usecase.CrawlProgress) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.p.Pages, r.p.Listings, r.p.Total = p.Pages, p.Listings, p.Total
	if text := describeStep(p.Last, r.maxPages()); text != "" {
		r.sink.Activity(local.Activity{Text: text})
		r.p.Now = text
	}
	r.publish()
}

// listingDone cierra la etapa del listado.
func (r *liveReporter) listingDone() {
	r.mu.Lock()
	defer r.mu.Unlock()
	text := fmt.Sprintf("Listado completo: %s en %s.", plural(r.p.Listings, "aviso", "avisos"), plural(r.p.Pages, "página", "páginas"))
	if r.p.Total > r.p.Listings {
		text += fmt.Sprintf(" La fuente dice %s: la diferencia son avisos repetidos entre páginas o que cuenta pero no muestra.", num(r.p.Total))
	}
	r.sink.Activity(local.Activity{Text: text})
}

// detailsStart abre la etapa de fichas.
func (r *liveReporter) detailsStart(total int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.p.Details, r.p.DetailsTotal = 0, total
	r.sink.Activity(local.Activity{Text: fmt.Sprintf("Empiezan las fichas: %s pendientes (primero las de avisos nuevos).", num(total))})
	r.publish()
}

// detailStart avisa qué ficha se va a pedir.
func (r *liveReporter) detailStart(i int, l domain.Listing) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.p.Now = fmt.Sprintf("Ficha %s de %s · %s", num(i+1), num(r.p.DetailsTotal), listingName(l))
	r.publish()
}

// detailDone cuenta cómo salió una ficha (merged vale si se guardó).
func (r *liveReporter) detailDone(i int, l domain.Listing, merged *domain.Listing, problem string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.p.Details = i + 1
	switch {
	case merged != nil:
		r.sink.Activity(local.Activity{Text: listingName(l) + detailFacts(*merged)})
	case problem != "":
		r.sink.Activity(local.Activity{Text: listingName(l) + ": " + problem, Warn: true})
	}
	r.publish()
}

func (r *liveReporter) progress() local.Progress {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.p
}

// --- textos -----------------------------------------------------------------

// describeURL dice qué es una URL de la fuente: "la ficha del aviso", "la
// primera página" o "una página del listado" (el detalle, página y rango,
// llega con el paso del crawl).
func (r *liveReporter) describeURL(u string) string {
	if r.src != nil {
		if _, ok := r.src.ListingID(u); ok {
			return "la ficha del aviso"
		}
	}
	if r.p.Pages == 0 {
		return "la primera página"
	}
	return "una página del listado"
}

// maxPages es el tope de páginas por búsqueda de la fuente (0 = sin tope).
func (r *liveReporter) maxPages() int {
	if r.src == nil {
		return 0
	}
	return r.src.Policy().MaxPagesPerSearch
}

// describeStep es la línea de actividad de una página del listado (maxPages
// es el tope de páginas por búsqueda de la fuente).
func describeStep(s usecase.CrawlStep, maxPages int) string {
	if s.Page == 0 {
		return ""
	}
	where := ""
	if s.Range != nil {
		where = " · " + rangeText(*s.Range)
	}
	if s.Split && len(s.Ranges) == 2 {
		limit := "más de las que deja ver la fuente"
		if maxPages > 0 {
			limit = fmt.Sprintf("más de las %d que deja ver la fuente", maxPages)
		}
		return fmt.Sprintf("Página 1%s: %d páginas, %s. La parto por precio en %s y %s.",
			where, s.TotalPages, limit, rangeText(s.Ranges[0]), rangeText(s.Ranges[1]))
	}
	text := fmt.Sprintf("Página %d de %d%s: %s", s.Page, max(s.TotalPages, s.Page), where, plural(s.Found, "aviso", "avisos"))
	switch {
	case s.Found == 0:
		return text
	case s.New == s.Found:
		return text + ", todos nuevos"
	case s.New == 0:
		return text + ", ya vistos"
	}
	return fmt.Sprintf("%s, %s", text, plural(s.New, "nuevo", "nuevos"))
}

func rangeText(r domain.PriceRange) string {
	if r.Max >= 999_999_999 {
		return "desde " + domain.FormatMoney(float64(r.Min), r.Currency)
	}
	return domain.FormatMoney(float64(r.Min), r.Currency) + " a " + domain.FormatMoney(float64(r.Max), r.Currency)
}

func fetchProblem(ev observe.FetchEvent, what string) string {
	var ce *ports.ChallengeError
	switch {
	case errors.As(ev.Err, &ce):
		return fmt.Sprintf("El anti-bot de la fuente frenó %s (HTTP %d).", what, ce.StatusCode)
	case ev.Status != 0:
		return fmt.Sprintf("La fuente respondió HTTP %d a %s.", ev.Status, what)
	}
	return fmt.Sprintf("Falló el pedido de %s: %v", what, ev.Err)
}

func listingName(l domain.Listing) string {
	name := l.Title
	if name == "" {
		name = "Aviso " + l.ID
	}
	return truncate(name, 70)
}

func detailFacts(l domain.Listing) string {
	var s string
	if l.Views != nil {
		s += " · " + num(*l.Views) + " vistas"
	}
	if l.DaysOnline != nil {
		s += fmt.Sprintf(" · %d días publicado", *l.DaysOnline)
	}
	if s == "" {
		s = " · ficha leída"
	}
	return s
}

func num(n int) string { return thousands(int64(n)) }

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return num(n) + " " + many
}

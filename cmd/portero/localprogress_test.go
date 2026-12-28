package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/observe"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
	"github.com/pabloalaniz/portero/internal/web/local"
)

func TestDescribeURL(t *testing.T) {
	src := testCatalog(t).Default()
	q := domain.SearchQuery{Operation: domain.OperationRent, PropertyType: "departamentos", Location: "retiro"}
	detail, _ := src.DetailURL("48845214")
	p1, _ := src.SearchURL(q, 1)
	p2, _ := src.SearchURL(q, 2)
	r := newLiveReporter(&recSink{}, src, "k")
	if got := r.describeURL(detail); got != "la ficha del aviso" {
		t.Errorf("ficha: %q", got)
	}
	if got := r.describeURL(p1); got != "la primera página" {
		t.Errorf("primera: %q", got)
	}
	r.p.Pages = 1
	if got := r.describeURL(p2); got != "una página del listado" {
		t.Errorf("siguiente: %q", got)
	}
}

func TestDescribeStep(t *testing.T) {
	r := &domain.PriceRange{Min: 1, Max: 31622, Currency: domain.CurrencyARS}
	cases := []struct {
		step usecase.CrawlStep
		want string
	}{
		{usecase.CrawlStep{}, ""},
		{usecase.CrawlStep{Page: 2, TotalPages: 5, Range: r, Found: 30, New: 30}, "Página 2 de 5 · ARS 1 a ARS 31.622: 30 avisos, todos nuevos"},
		{usecase.CrawlStep{Page: 1, TotalPages: 1, Found: 4, New: 1}, "Página 1 de 1: 4 avisos, 1 nuevo"},
		{usecase.CrawlStep{Page: 1, TotalPages: 1, Found: 4}, "Página 1 de 1: 4 avisos, ya vistos"},
		{usecase.CrawlStep{Page: 1, TotalPages: 14, Found: 30, Split: true, Ranges: []domain.PriceRange{
			{Min: 1, Max: 31622, Currency: domain.CurrencyARS}, {Min: 31623, Max: 999_999_999, Currency: domain.CurrencyARS},
		}}, "Página 1: 14 páginas, más de las 5 que deja ver la fuente. La parto por precio en ARS 1 a ARS 31.622 y desde ARS 31.623."},
	}
	for _, c := range cases {
		if got := describeStep(c.step, 5); got != c.want {
			t.Errorf("%+v:\n got %q\nwant %q", c.step, got, c.want)
		}
	}
}

type recSink struct {
	progress []local.Progress
	acts     []local.Activity
	waits    []string
}

func (s *recSink) Progress(p local.Progress)        { s.progress = append(s.progress, p) }
func (s *recSink) Activity(a local.Activity)        { s.acts = append(s.acts, a) }
func (s *recSink) Wait(_ time.Duration, why string) { s.waits = append(s.waits, why) }

func TestLiveReporter(t *testing.T) {
	sink := &recSink{}
	r := newLiveReporter(sink, nil, "k")
	r.onFetch(observe.FetchEvent{URL: "https://x/departamentos-alquiler-retiro.html"})
	if now := sink.progress[len(sink.progress)-1].Now; now != "Pidiendo la primera página…" {
		t.Errorf("ahora: %q", now)
	}
	r.onFetch(observe.FetchEvent{URL: "https://x/a.html", Done: true, Err: &ports.ChallengeError{StatusCode: 403}})
	r.onFetch(observe.FetchEvent{URL: "https://x/a.html", Done: true, Status: 500, Err: errors.New("x")})
	r.onWait(time.Second, false)
	r.onWait(time.Second, true)
	r.crawl(usecase.CrawlProgress{Pages: 1, Listings: 25, Total: 30, Last: usecase.CrawlStep{Page: 1, TotalPages: 1, Found: 25, New: 25}})
	r.listingDone()
	r.detailsStart(2)
	l := domain.Listing{Source: "zonaprop", ID: "1", Title: "Depto"}
	r.detailStart(0, l)
	if now := sink.progress[len(sink.progress)-1].Now; now != "Ficha 1 de 2 · Depto" {
		t.Errorf("ahora: %q", now)
	}
	// En las fichas, el pedido no pisa la línea con el título.
	r.onFetch(observe.FetchEvent{URL: "https://x/propiedades/x-1.html"})
	if now := sink.progress[len(sink.progress)-1].Now; now != "Ficha 1 de 2 · Depto" {
		t.Errorf("ahora: %q", now)
	}
	views, days := 208, 12
	r.detailDone(0, l, &domain.Listing{Source: "zonaprop", Views: &views, DaysOnline: &days}, "")
	r.detailDone(1, domain.Listing{Source: "zonaprop", ID: "2"}, nil, "no se pudo")
	if p := r.progress(); p.Details != 2 || p.DetailsTotal != 2 || p.Listings != 25 {
		t.Errorf("avance: %+v", p)
	}
	var texts []string
	for _, a := range sink.acts {
		texts = append(texts, a.Text)
	}
	all := strings.Join(texts, "\n")
	for _, want := range []string{"anti-bot", "HTTP 500", "Listado completo: 25 avisos en 1 página. La fuente dice 30", "Empiezan las fichas: 2", "Depto · 208 vistas · 12 días publicado", "Aviso 2: no se pudo"} {
		if !strings.Contains(all, want) {
			t.Errorf("falta %q en:\n%s", want, all)
		}
	}
	if strings.Join(sink.waits, ",") != "Pausa de cortesía con la fuente,Reintento" {
		t.Errorf("esperas: %v", sink.waits)
	}
}

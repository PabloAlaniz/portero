package contribute

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Options configuran el exportador de aportes.
type Options struct {
	Uploader *Uploader
	Recorder *Recorder
	// Source es la fuente de la corrida: va en la meta y solo se aportan
	// avisos de esa fuente (el servidor verifica cada aporte con ella).
	// Vacía: la del primer aviso escrito.
	Source domain.SourceID
	// Excluded (opcional) indica las fuentes que no se aportan.
	Excluded func(domain.SourceID) bool
	// Command y ClientVersion van en la meta del aporte.
	Command       string
	ClientVersion string
	Logger        *slog.Logger
	// SampleEvery: además de las primeras páginas, adjunta el HTML de una de
	// cada N (el resto va solo con su hash).
	SampleEvery int
	// FirstBodies: páginas iniciales que siempre llevan HTML.
	FirstBodies int
	// MaxBodies por parte (el servidor acepta hasta 60).
	MaxBodies int
	// MaxListings por parte: una corrida más grande se sube en varias, y
	// cada parte sale apenas se cierra, sin esperar al final de la corrida.
	MaxListings int
	Now         func() time.Time
}

func (o Options) withDefaults() Options {
	if o.SampleEvery <= 0 {
		o.SampleEvery = 10
	}
	if o.FirstBodies <= 0 {
		o.FirstBodies = 2
	}
	if o.MaxBodies <= 0 {
		o.MaxBodies = 50
	}
	if o.MaxListings <= 0 {
		o.MaxListings = DefaultPartListings
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return o
}

// DefaultPartListings es el tamaño de cada parte de una corrida: unas quince
// páginas de resultados. Con partes chicas una corrida larga aparece en la
// web a medida que avanza, y un corte de luz pierde a lo sumo una parte.
const DefaultPartListings = 500

// Exporter escribe la corrida en disco y la sube por partes: cada parte
// cerrada sale en segundo plano mientras la corrida sigue, y la última al
// terminar. Implementa
// ports.ListingExporter y ports.RunRecorder.
type Exporter struct {
	o  Options
	mu sync.Mutex

	meta     domain.ContributionMeta
	part     *partWriter
	started  bool
	total    int // avisos de toda la corrida
	pages    int // páginas vistas (para el muestreo)
	bodyURLs map[string]bool
}

var (
	_ ports.ListingExporter = (*Exporter)(nil)
	_ ports.RunRecorder     = (*Exporter)(nil)
)

// NewExporter crea el exportador de una corrida.
func NewExporter(o Options) *Exporter {
	return &Exporter{o: o.withDefaults()}
}

// StartRun implementa ports.RunRecorder.
func (e *Exporter) StartRun(ctx context.Context, searchKey string, at time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.start(ctx, searchKey, at)
}

func (e *Exporter) start(ctx context.Context, searchKey string, at time.Time) error {
	if e.started {
		return errors.New("ya hay una corrida en curso")
	}
	e.meta = domain.ContributionMeta{
		Source: e.o.Source, SearchKey: searchKey, Command: e.o.Command, ClientVersion: e.o.ClientVersion, StartedAt: at.UTC(),
	}
	e.started, e.total, e.pages, e.bodyURLs = true, 0, 0, map[string]bool{}
	// Lo que quedó pendiente de corridas anteriores sale ahora, no al final.
	e.o.Uploader.FlushAsync(ctx)
	return e.openPart()
}

func (e *Exporter) openPart() error {
	p, err := newPart(e.o.Uploader.dir)
	if err != nil {
		return err
	}
	e.part = p
	return p.line(domain.ContributionLine{Type: domain.LineMeta, Meta: &e.meta})
}

// Write implementa ports.ListingExporter. Si no se llamó a StartRun (p. ej.
// `portero detail`), la corrida arranca sola con el nombre del comando.
func (e *Exporter) Write(ctx context.Context, ls ...domain.Listing) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.o.Excluded != nil {
		ls = slices.DeleteFunc(slices.Clone(ls), func(l domain.Listing) bool { return e.o.Excluded(l.Source) })
		if len(ls) == 0 {
			return nil
		}
	}
	if !e.started {
		// Sin StartRun (p. ej. `detail`), la fuente sale del primer aviso.
		if e.o.Source == "" && len(ls) > 0 {
			e.o.Source = ls[0].Source
		}
		if err := e.start(ctx, e.o.Command, e.o.Now()); err != nil {
			return err
		}
	}
	wanted := map[string]bool{}
	for _, l := range ls {
		if l.SearchURL != "" {
			wanted[l.SearchURL] = true
		}
	}
	if err := e.writeEvidence(wanted); err != nil {
		return err
	}
	for i := range ls {
		if ls[i].Validate() != nil || (e.o.Source != "" && ls[i].Source != e.o.Source) {
			continue
		}
		if e.part.listings >= e.o.MaxListings {
			if err := e.rotate(ctx); err != nil {
				return err
			}
		}
		if err := e.part.line(domain.ContributionLine{Type: domain.LineListing, Listing: &ls[i]}); err != nil {
			return err
		}
		e.part.listings++
		e.total++
	}
	return nil
}

// writeEvidence vuelca las páginas bajadas desde la última escritura. Llevan
// HTML las primeras, una de cada SampleEvery y las fichas, siempre que de
// esa página salgan avisos de esta escritura (las demás no se pueden
// verificar) y sin pasar MaxBodies por parte.
func (e *Exporter) writeEvidence(wanted map[string]bool) error {
	for _, ev := range e.o.Recorder.drain() {
		e.pages++
		useful := wanted[ev.URL] || ev.Kind == domain.EvidenceDetail
		sample := e.part.bodies < e.o.FirstBodies || e.pages%e.o.SampleEvery == 0
		if !useful || !sample || e.part.bodies >= e.o.MaxBodies || e.bodyURLs[ev.URL] {
			ev.Body = nil
		} else {
			e.part.bodies++
			e.bodyURLs[ev.URL] = true
		}
		if err := e.part.line(domain.ContributionLine{Type: domain.LineEvidence, Evidence: &ev}); err != nil {
			return err
		}
		e.part.evidence++
	}
	return nil
}

// rotate cierra la parte actual (incompleta), la manda a subir sin frenar la
// corrida y abre otra con la misma meta.
func (e *Exporter) rotate(ctx context.Context) error {
	if err := e.part.finish(domain.ContributionEnd{Complete: false, FinishedAt: e.o.Now().UTC()}); err != nil {
		return err
	}
	e.o.Uploader.FlushAsync(ctx)
	e.bodyURLs = map[string]bool{}
	return e.openPart()
}

// FinishRun implementa ports.RunRecorder: cierra el aporte y lo sube. Una
// falla de subida no es un error de la corrida: queda pendiente.
func (e *Exporter) FinishRun(ctx context.Context, complete bool, at time.Time) (ports.RunSummary, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.started {
		return ports.RunSummary{}, errors.New("no hay una corrida en curso")
	}
	if err := e.writeEvidence(nil); err != nil {
		return ports.RunSummary{}, err
	}
	e.started = false
	if err := e.part.finish(domain.ContributionEnd{Complete: complete, FinishedAt: at.UTC()}); err != nil {
		return ports.RunSummary{}, err
	}
	e.part = nil
	// Las partes anteriores pueden estar subiendo: se espera a que terminen
	// y se sube lo que quede, en orden.
	e.o.Uploader.Wait()
	e.o.Uploader.Flush(context.WithoutCancel(ctx))
	return ports.RunSummary{Seen: e.total}, nil
}

// Close implementa ports.ListingExporter: una corrida abierta se cierra como
// incompleta y se sube.
func (e *Exporter) Close() error {
	e.mu.Lock()
	started := e.started
	e.mu.Unlock()
	if !started {
		return nil
	}
	_, err := e.FinishRun(context.Background(), false, e.o.Now())
	return err
}

var partSeq atomic.Int64

// partWriter escribe una parte del aporte en un archivo .part; al cerrarla
// la renombra a .jsonl.gz para que quede pendiente de subir.
type partWriter struct {
	path     string
	f        *os.File
	zw       *gzip.Writer
	enc      *json.Encoder
	listings int
	evidence int
	bodies   int
}

func newPart(dir string) (*partWriter, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	// fecha + secuencia: las partes de una corrida se suben en orden aunque
	// se creen en el mismo milisegundo; el sufijo evita choques entre procesos.
	name := fmt.Sprintf("%s-%06d-%s", time.Now().UTC().Format("20060102T150405.000"),
		partSeq.Add(1), hex.EncodeToString(b))
	path := filepath.Join(dir, name+".part")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // G304: ruta armada acá dentro del spool del usuario
	if err != nil {
		return nil, err
	}
	zw := gzip.NewWriter(f)
	return &partWriter{path: path, f: f, zw: zw, enc: json.NewEncoder(zw)}, nil
}

func (p *partWriter) line(l domain.ContributionLine) error { return p.enc.Encode(l) }

func (p *partWriter) finish(end domain.ContributionEnd) error {
	end.Listings, end.Evidence = p.listings, p.evidence
	err := errors.Join(p.line(domain.ContributionLine{Type: domain.LineEnd, End: &end}), p.zw.Close(), p.f.Close())
	if err != nil {
		return err
	}
	return os.Rename(p.path, p.path[:len(p.path)-len(".part")]+pendingExt)
}

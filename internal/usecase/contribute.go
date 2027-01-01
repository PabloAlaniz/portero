package usecase

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// ContributorKeyPrefix distingue las claves de aportante de otros secretos.
const ContributorKeyPrefix = "ptc_"

// ContributionLimits acota lo que acepta el servidor por aporte.
type ContributionLimits struct {
	MaxListings     int     // avisos por aporte
	MaxEvidenceBody int     // páginas con HTML por aporte
	MaxBodyBytes    int     // tamaño de cada HTML
	MaxMismatch     float64 // fracción tolerada de avisos que no coinciden con la evidencia
	MaxListingBytes int     // tamaño de la línea JSON de cada aviso
	MaxListingsSize int     // suma de las líneas de avisos de un aporte
	// SpotChecks es cuántos avisos del aporte, elegidos al azar por el
	// servidor, se verifican bajando su ficha del sitio real (0 = no se
	// verifica contra el sitio). Ver spotCheck.
	SpotChecks int
	// SpotCheckBudget es el tiempo máximo de esa verificación. Corre dentro
	// del pedido de subida, así que tiene que entrar con margen en lo que
	// espera un proxy delante del servidor.
	SpotCheckBudget time.Duration
}

// DefaultContributionLimits son los límites por defecto.
var DefaultContributionLimits = ContributionLimits{
	MaxListings: 10000, MaxEvidenceBody: 60, MaxBodyBytes: 4 << 20, MaxMismatch: 0.05,
	MaxListingBytes: 256 << 10, MaxListingsSize: 96 << 20,
	SpotChecks: 3, SpotCheckBudget: 45 * time.Second,
}

// Contributions recibe aportes de la comunidad: registra claves anónimas,
// valida cada aporte re-parseando su evidencia con la fuente declarada (la
// misma implementación que usa el cliente) y guarda los avisos aceptados.
type Contributions struct {
	contributors ports.ContributorRepo
	repo         ports.ContributionRepo
	sources      ports.SourceCatalog
	clock        ports.Clock
	limits       ContributionLimits
	// loader baja fichas del sitio real para el spot-check, con el ritmo de
	// siempre pero un solo intento por ficha: quien sube está esperando la
	// respuesta. Sin Fetcher no hay spot-check.
	loader pageLoader
	// pick elige un índice al azar en [0, n); los tests lo fijan.
	pick func(n int) int
}

// NewContributions construye el caso de uso con las fuentes de d.
func NewContributions(contributors ports.ContributorRepo, repo ports.ContributionRepo, d Deps, limits ContributionLimits) (*Contributions, error) {
	if d.Sources == nil {
		return nil, errors.New("aportes: no hay fuentes configuradas")
	}
	if limits == (ContributionLimits{}) {
		limits = DefaultContributionLimits
	}
	d.Retry.MaxAttempts = 1
	return &Contributions{
		contributors: contributors, repo: repo, sources: d.Sources, clock: d.Clock, limits: limits,
		loader: pageLoader{d: d}, pick: mrand.IntN,
	}, nil
}

// HashContributorKey es el hash con el que se guarda una clave.
func HashContributorKey(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}

// Register crea una clave de aportante nueva. La clave se devuelve una sola
// vez: el servidor guarda solo su hash.
func (c *Contributions) Register(ctx context.Context) (string, domain.Contributor, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", domain.Contributor{}, err
	}
	key := ContributorKeyPrefix + base64.RawURLEncoding.EncodeToString(b)
	ct, err := c.contributors.CreateContributor(ctx, HashContributorKey(key), c.clock.Now())
	return key, ct, err
}

// Authenticate devuelve el aportante de una clave habilitada.
func (c *Contributions) Authenticate(ctx context.Context, key string) (domain.Contributor, error) {
	if !strings.HasPrefix(key, ContributorKeyPrefix) {
		return domain.Contributor{}, domain.ErrContributorUnknown
	}
	ct, ok, err := c.contributors.ContributorByKey(ctx, HashContributorKey(key))
	if err != nil {
		return domain.Contributor{}, err
	}
	if !ok || ct.Disabled {
		return domain.Contributor{}, domain.ErrContributorUnknown
	}
	return ct, nil
}

// Ingest lee un aporte (JSONL ya descomprimido), lo valida y lo guarda.
// Un aporte que no pasa la verificación se registra en cuarentena y sus
// avisos no se escriben.
func (c *Contributions) Ingest(ctx context.Context, ct domain.Contributor, r io.Reader) (domain.ContributionReceipt, error) {
	in, err := c.read(r)
	if err != nil {
		return domain.ContributionReceipt{}, err
	}
	check := domain.CompareEvidence(in.pages, in.listings)
	status, reason := domain.ContributionAccepted, ""
	if ok, why := domain.AcceptEvidence(check, c.limits.MaxMismatch); !ok {
		status, reason = domain.ContributionQuarantined, why
	}
	var spot spotResult
	if status == domain.ContributionAccepted {
		spot = c.spotCheck(ctx, in)
		switch {
		case spot.failed():
			status, reason = domain.ContributionQuarantined, "los avisos no coinciden con el sitio"
		case spot.wanted > 0 && spot.checked == 0:
			// No se pudo leer ninguna ficha (challenge, red, HTML que cambió).
			// Sin verificar no se acepta ni se castiga: el cliente lo deja
			// pendiente y lo reintenta.
			if err := ctx.Err(); err != nil {
				return domain.ContributionReceipt{}, err
			}
			return domain.ContributionReceipt{}, domain.ErrContributionUnverified
		}
	}
	rec := ports.ContributionRecord{
		ContributorID: ct.ID, Meta: in.meta, End: in.end, Status: status, Reason: reason,
		Checked: check.Checked, Mismatched: check.Mismatched, ReceivedAt: c.clock.Now(),
	}
	write := in.listings
	if status != domain.ContributionAccepted {
		write = nil
	}
	id, err := c.repo.SaveContribution(ctx, rec, write)
	if err != nil {
		return domain.ContributionReceipt{}, err
	}
	return domain.ContributionReceipt{
		ID: id, Status: status, Listings: len(in.listings), Checked: check.Checked,
		Mismatched: check.Mismatched, Reason: reason,
		SpotChecked: spot.checked, SpotMismatched: spot.mismatched,
	}, nil
}

// spotResult es el resultado de verificar una muestra del aporte contra el
// sitio real.
type spotResult struct {
	wanted     int // fichas que se quisieron verificar (0 = spot-check apagado)
	checked    int // fichas que se pudieron comparar
	mismatched int // de esas, cuántas no coinciden (o ya no existen)
}

// failed: alguna de las fichas comparadas no coincide. Con una muestra tan
// chica, tolerar una diferencia dejaba pasar de forma segura un aviso
// inventado entre dos o tres reales. El costo es que un aporte honesto cae en
// cuarentena si justo cambió el precio de un aviso sorteado: se pierde ese
// aporte, no la clave.
func (r spotResult) failed() bool { return r.mismatched > 0 }

// spotCheck elige al azar hasta SpotChecks avisos del aporte (de todos, no
// solo de los que traen evidencia: la evidencia la elige el aportante) y baja
// su ficha del sitio real. Un aviso inventado no tiene ficha o tiene otro
// precio. Las fichas que no se pueden leer (challenge, red, HTML que cambió)
// no cuentan para ningún lado, pero si no se pudo leer ninguna el aporte no
// se acepta (ver Ingest). La verificación termina antes si el sitio frena al
// servidor (las fichas que siguen correrían la misma suerte) o si se acaba
// SpotCheckBudget; vale lo que se haya comparado hasta ahí. La URL de cada aviso ya se validó en readListing:
// tiene la forma exacta de una ficha de la fuente, así que el aportante no
// elige qué otra ruta del sitio pide el servidor, y una ficha ilegible es una
// falla del servidor o del sitio.
func (c *Contributions) spotCheck(ctx context.Context, in contributionInput) spotResult {
	var r spotResult
	if c.limits.SpotChecks <= 0 || c.loader.d.Fetcher == nil || len(in.listings) == 0 {
		return r
	}
	log := c.loader.d.logger()
	idx := make([]int, len(in.listings))
	for i := range idx {
		idx[i] = i
	}
	r.wanted = min(c.limits.SpotChecks, len(idx))
	sctx := ctx
	if c.limits.SpotCheckBudget > 0 {
		var cancel context.CancelFunc
		sctx, cancel = context.WithTimeout(ctx, c.limits.SpotCheckBudget)
		defer cancel()
	}
loop:
	for n := range r.wanted {
		if sctx.Err() != nil {
			break
		}
		j := n + c.pick(len(idx)-n) // Fisher-Yates parcial
		idx[n], idx[j] = idx[j], idx[n]
		l := in.listings[idx[n]]
		live, err := c.loader.loadDetail(sctx, in.src, l.URL)
		switch {
		case err == nil:
			cmp := domain.CompareEvidence(domain.VerifiedPages{Details: map[string]domain.Listing{l.ID: live}},
				[]domain.Listing{{ID: l.ID, Prices: l.Prices}})
			r.checked++
			r.mismatched += cmp.Mismatched
		// Una ficha que ya no existe cuenta en contra aunque el aporte diga
		// ser viejo: la fecha la pone el cliente. Un aporte honesto que quedó
		// días pendiente y cuyos avisos se dieron de baja se pierde, pero
		// eran datos viejos.
		case gone(err):
			r.checked++
			r.mismatched++
		case ctx.Err() != nil:
			return r
		case sctx.Err() != nil:
			break loop
		case ports.IsChallenge(err):
			log.Warn("aportes: el sitio frenó la verificación", "url", l.URL, "error", err)
			return r
		default:
			log.Warn("aportes: no se pudo verificar una ficha contra el sitio", "url", l.URL, "error", err)
		}
	}
	if r.checked < r.wanted && ctx.Err() == nil && sctx.Err() != nil {
		log.Warn("aportes: se acabó el tiempo de verificación", "comparadas", r.checked, "de", r.wanted)
	}
	return r
}

// gone indica que la ficha ya no existe en el sitio: 404/410 o una
// redirección a otra página.
func gone(err error) bool {
	var se *ports.StatusError
	if errors.As(err, &se) {
		return se.StatusCode == http.StatusNotFound || se.StatusCode == http.StatusGone
	}
	return errors.Is(err, ErrRedirected)
}

type contributionInput struct {
	src      ports.Source // la fuente que declara la meta
	meta     domain.ContributionMeta
	end      domain.ContributionEnd
	listings []domain.Listing
	pages    domain.VerifiedPages // páginas re-parseadas por el servidor
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", domain.ErrContributionInvalid, fmt.Sprintf(format, args...))
}

func (c *Contributions) read(r io.Reader) (contributionInput, error) {
	in := contributionInput{pages: domain.VerifiedPages{
		Listings: map[string][]domain.Listing{}, Details: map[string]domain.Listing{},
	}}
	lines := lineReader{br: bufio.NewReaderSize(r, 64<<10), limits: c.limits}
	var gotMeta, gotEnd bool
	evidence, bodies := 0, 0
	for {
		line, err := lines.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return in, err
		}
		if gotEnd {
			return in, invalid("hay datos después de la línea end")
		}
		if !gotMeta && line.Type != domain.LineMeta {
			return in, invalid("la primera línea tiene que ser meta")
		}
		switch line.Type {
		case domain.LineMeta:
			if gotMeta {
				return in, invalid("meta repetida")
			}
			if err := c.readMeta(line.Meta, &in); err != nil {
				return in, err
			}
			gotMeta = true
		case domain.LineListing:
			if err := c.readListing(line.Listing, &in); err != nil {
				return in, err
			}
		case domain.LineEvidence:
			if line.Evidence == nil {
				return in, invalid("evidence vacía")
			}
			evidence++
			if len(line.Evidence.Body) == 0 {
				continue
			}
			if bodies++; bodies > c.limits.MaxEvidenceBody {
				return in, invalid("más de %d páginas con HTML", c.limits.MaxEvidenceBody)
			}
			if err := c.reparse(in.src, *line.Evidence, &in.pages); err != nil {
				return in, err
			}
		case domain.LineEnd:
			if line.End == nil {
				return in, invalid("end vacío")
			}
			in.end, gotEnd = *line.End, true
		default:
			return in, invalid("tipo de línea %q desconocido", line.Type)
		}
	}
	if !gotEnd {
		return in, invalid("aporte truncado (falta la línea end)")
	}
	if in.end.Listings != len(in.listings) || in.end.Evidence != evidence {
		return in, invalid("end dice %d avisos y %d páginas, llegaron %d y %d",
			in.end.Listings, in.end.Evidence, len(in.listings), evidence)
	}
	return in, nil
}

// readMeta toma la meta del aporte y la fuente que declara.
func (c *Contributions) readMeta(m *domain.ContributionMeta, in *contributionInput) error {
	if m == nil || strings.TrimSpace(m.SearchKey) == "" {
		return invalid("meta sin search_key")
	}
	src, err := c.sources.Get(m.Source)
	if err != nil {
		return invalid("%v", err)
	}
	if src.Policy().Private {
		return invalid("los avisos de %s no se aportan", src.Info().Name)
	}
	in.src, in.meta = src, *m
	in.meta.Source = src.Info().ID
	return nil
}

// readListing suma un aviso, que tiene que ser de la fuente de la meta.
func (c *Contributions) readListing(p *domain.Listing, in *contributionInput) error {
	if p == nil {
		return invalid("listing vacío")
	}
	l := *p
	if l.Source == "" {
		l.Source = in.meta.Source
	}
	if err := l.Validate(); err != nil || l.Source != in.meta.Source || !ownListingURL(in.src, l) {
		return invalid("aviso %q inválido o de otra fuente", l.ID)
	}
	if field, ok := domain.OversizedField(l); ok {
		return invalid("aviso %q: %s demasiado grande", l.ID, field)
	}
	if len(in.listings) >= c.limits.MaxListings {
		return invalid("más de %d avisos en un aporte", c.limits.MaxListings)
	}
	l.Photos = ownPhotos(in.src.Info(), l.Photos)
	in.listings = append(in.listings, l)
	return nil
}

// ownPhotos deja solo las fotos que sirve la fuente. La web pública las
// muestra con <img>: una foto de otro host le permitiría a quien aporta
// registrar a los visitantes o mostrar cualquier imagen. Se descartan en vez
// de rechazar el aporte para que un host nuevo del CDN no deje afuera a los
// aportes honestos.
func ownPhotos(info ports.SourceInfo, photos []string) []string {
	var out []string
	for _, p := range photos {
		if info.OwnsPhoto(p) {
			out = append(out, p)
		}
	}
	return out
}

// ownListingURL exige que la URL del aviso sea la de su ficha en la fuente:
// absoluta, http(s), del sitio, sin query ni fragmento y con el mismo id
// (src.ListingID solo reconoce rutas con forma de ficha). Es la URL que el
// servidor baja en el spot-check y el enlace «Ver en la fuente» de la web.
func ownListingURL(src ports.Source, l domain.Listing) bool {
	u, err := url.Parse(l.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return false
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return false
	}
	id, ok := src.ListingID(l.URL)
	return ok && id == l.ID
}

// lineReader lee las líneas de un aporte con tope de tamaño: un json.Decoder
// cargaría en memoria una línea de cualquier largo antes de poder rechazarla.
type lineReader struct {
	br           *bufio.Reader
	limits       ContributionLimits
	n            int // líneas leídas
	listingBytes int // suma de las líneas de avisos
}

// next devuelve la próxima línea no vacía, o io.EOF.
func (lr *lineReader) next() (domain.ContributionLine, error) {
	var line domain.ContributionLine
	maxLine := base64.StdEncoding.EncodedLen(lr.limits.MaxBodyBytes) + 1<<20
	for {
		raw, err := readLine(lr.br, maxLine)
		if errors.Is(err, io.EOF) {
			return line, io.EOF
		}
		if lr.n++; err != nil {
			return line, lineError(lr.n, err)
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		if err := json.Unmarshal(raw, &line); err != nil {
			return line, invalid("línea %d: %v", lr.n, err)
		}
		if line.Type != domain.LineListing {
			return line, nil
		}
		if len(raw) > lr.limits.MaxListingBytes {
			return line, invalid("línea %d: aviso de %d bytes", lr.n, len(raw))
		}
		if lr.listingBytes += len(raw); lr.listingBytes > lr.limits.MaxListingsSize {
			return line, invalid("los avisos del aporte superan %d MB", lr.limits.MaxListingsSize>>20)
		}
		return line, nil
	}
}

// readLine devuelve la próxima línea sin el salto final. Una línea de más de
// max bytes es un error sin haberla cargado entera.
func readLine(br *bufio.Reader, max int) ([]byte, error) {
	var line []byte
	for {
		part, err := br.ReadSlice('\n')
		if len(line)+len(part) > max {
			return nil, errLineTooLong
		}
		line = append(line, part...)
		switch {
		case err == nil:
			return line, nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF) && len(line) > 0:
			return line, nil
		default:
			return nil, err
		}
	}
}

var errLineTooLong = errors.New("línea demasiado larga")

// lineError distingue una línea inválida del aporte (400) de una falla al
// leer el cuerpo (cuerpo demasiado grande, conexión cortada), que sigue su
// camino sin envolver.
func lineError(n int, err error) error {
	if errors.Is(err, errLineTooLong) {
		return invalid("línea %d: %v", n, err)
	}
	return err
}

// reparse vuelve a leer una página con la fuente del aporte y la suma a v.
// Una página que no se puede parsear no aporta comparación (puede ser un
// challenge), pero un hash que no coincide invalida el aporte.
func (c *Contributions) reparse(src ports.Source, ev domain.Evidence, v *domain.VerifiedPages) error {
	if !src.Owns(ev.URL) || strings.HasPrefix(ev.URL, "/") {
		return invalid("evidencia de otra fuente: %s", ev.URL)
	}
	if len(ev.Body) > c.limits.MaxBodyBytes {
		return invalid("página de %d bytes", len(ev.Body))
	}
	if domain.HashBody(ev.Body) != ev.SHA256 {
		return invalid("el hash no coincide con la página %s", ev.URL)
	}
	if _, isDetail := src.ListingID(ev.URL); isDetail {
		if l, err := src.ParseDetail(ev.Body, ev.URL); err == nil && l.ID != "" {
			v.Details[l.ID] = l
		}
		return nil
	}
	if p, err := src.ParseListingPage(ev.Body, ev.URL); err == nil {
		v.Listings[ev.URL] = p.Listings
	}
	return nil
}

// EvidenceKind decide el tipo de página por su URL: las fichas tienen id en
// su fuente. Lo usa el cliente al capturar la evidencia.
func EvidenceKind(cat ports.SourceCatalog, rawURL string) string {
	if src, ok := cat.ByURL(rawURL); ok {
		if _, ok := src.ListingID(rawURL); ok {
			return domain.EvidenceDetail
		}
	}
	return domain.EvidenceListingPage
}

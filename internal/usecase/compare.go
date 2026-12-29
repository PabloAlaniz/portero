package usecase

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// CompareStore es lo que la comparación necesita de la base.
type CompareStore interface {
	ports.ComparisonRepo
	ports.DetailQueue
	ports.ListingWriter
}

// Prioridades de la cola de fichas: el aviso comparado va primero.
const (
	detailPriorityTarget = 10
	detailPriorityMember = 0
	// detailFresh: una ficha leída hace menos que esto no se vuelve a pedir.
	detailFresh = 20 * time.Hour
	// compareHistory: ventana de cambios de precio y vistas que se muestran.
	compareHistory = 365 * 24 * time.Hour
)

// Compare compara un aviso con los similares de su zona y sigue al grupo en
// el tiempo (precio, vistas, bajas).
type Compare struct {
	d      Deps
	detail *GetListingDetail
	store  CompareStore
}

// NewCompare construye el caso de uso. Sin fetcher en d, no lee fichas: usa
// lo que ya está en la base.
func NewCompare(d Deps, store CompareStore) *Compare {
	c := &Compare{d: d, store: store}
	if d.Fetcher != nil && d.Sources != nil {
		c.detail = NewGetListingDetail(d)
	}
	return c
}

// CompareRequest pide una comparación nueva.
type CompareRequest struct {
	// Listing es la URL o el id del aviso.
	Listing  string
	Criteria domain.CompareCriteria
	UserID   int64
	// SkipFetch usa el aviso tal como está en la base, sin leer su ficha.
	SkipFetch bool
	// QueueDetails pide las fichas de los competidores sin vistas recientes.
	QueueDetails bool
}

// ErrListingNotStored: el aviso no está en la base y no se pudo leer su ficha.
var ErrListingNotStored = errors.New("el aviso no está en la base")

// CompareResult es la comparación creada.
type CompareResult struct {
	Comparison domain.Comparison
	// Queued: fichas de competidores pedidas.
	Queued int
	// FetchErr: no se pudo leer la ficha del aviso (se usó lo guardado).
	FetchErr error
}

// Create lee la ficha del aviso (precio y vistas al día), busca su
// competencia y guarda la comparación con su grupo.
func (c *Compare) Create(ctx context.Context, req CompareRequest) (CompareResult, error) {
	var res CompareResult
	target, fetchErr, err := c.prepare(ctx, req)
	res.FetchErr = fetchErr
	if err != nil {
		return res, err
	}
	id := target.Row.ID
	now := c.d.Clock.Now()
	cmp := domain.Comparison{
		UserID: req.UserID, TargetID: id, TargetTitle: target.Row.Title, Criteria: req.Criteria,
		CreatedAt: now, RefreshEvery: domain.DefaultCompareRefresh, Enabled: true,
	}
	if cmp.ID, err = c.store.CreateComparison(ctx, cmp); err != nil {
		return res, err
	}
	ids, err := c.addNearby(ctx, cmp.ID, target, req.Criteria, now)
	if err != nil {
		return res, err
	}
	cmp.Members = len(ids)
	if req.QueueDetails {
		if res.Queued, err = c.store.EnqueueDetails(ctx, ids, detailPriorityMember, now.Add(-detailFresh), now); err != nil {
			return res, err
		}
	}
	res.Comparison = cmp
	c.d.logger().Info("comparación creada", "id", cmp.ID, "aviso", id, "competidores", len(ids), "fichas_pedidas", res.Queued)
	return res, nil
}

// prepare valida el pedido, lee la ficha del aviso (si se puede) y lo trae
// de la base. fetchErr es el error al leer la ficha cuando igual se pudo
// seguir con lo guardado.
func (c *Compare) prepare(ctx context.Context, req CompareRequest) (t domain.CompareTarget, fetchErr, err error) {
	if err := req.Criteria.Validate(); err != nil {
		return t, nil, err
	}
	id, err := c.resolveID(req.Listing)
	if err != nil {
		return t, nil, err
	}
	if !req.SkipFetch && c.detail != nil {
		fetchedID, err := c.fetch(ctx, req.Listing)
		switch {
		case err == nil:
			id = fetchedID
		case id == "":
			return t, nil, fmt.Errorf("leyendo la ficha: %w", err)
		default:
			fetchErr = err
			c.d.logger().Warn("no se pudo leer la ficha del aviso; se usa lo guardado", "id", id, "error", err)
		}
	}
	if id == "" {
		return t, nil, fmt.Errorf("no se reconoce el aviso %q: pegá la URL de la ficha o su id", req.Listing)
	}
	t, err = c.target(ctx, id)
	if err != nil && fetchErr != nil {
		err = errors.Join(err, fetchErr)
	}
	return t, fetchErr, err
}

// resolveID devuelve la clave del aviso ("fuente/id", ver domain.ListingRef)
// a partir de una URL de ficha, de "fuente/id" o de un id suelto de la
// fuente por defecto. "" si no se reconoce (puede ser una URL que hay que
// leer para saber el id).
func (c *Compare) resolveID(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("falta la URL o el id del aviso")
	}
	if ref, err := domain.ParseListingRef(s); err == nil {
		return ref.String(), nil
	}
	if c.d.Sources == nil {
		return "", nil
	}
	if strings.Contains(s, "://") || strings.HasPrefix(s, "/") {
		if src, ok := c.d.Sources.ByURL(s); ok {
			if id, ok := src.ListingID(s); ok {
				return domain.ListingRef{Source: src.Info().ID, ID: id}.String(), nil
			}
		}
		return "", nil
	}
	if strings.ContainsAny(s, " /") {
		return "", nil
	}
	return domain.ListingRef{Source: c.d.Sources.Default().Info().ID, ID: s}.String(), nil
}

// fetch lee la ficha y la guarda. Devuelve la clave del aviso.
func (c *Compare) fetch(ctx context.Context, idOrURL string) (string, error) {
	li, err := c.detail.Execute(ctx, idOrURL)
	if err != nil {
		return "", err
	}
	if err := c.store.SaveListing(ctx, li); err != nil {
		return "", fmt.Errorf("guardando el aviso %s: %w", li.Ref(), err)
	}
	return li.Ref().String(), nil
}

func (c *Compare) target(ctx context.Context, id string) (domain.CompareTarget, error) {
	l, row, _, ok, err := c.store.ListingDetail(ctx, id)
	if err != nil {
		return domain.CompareTarget{}, err
	}
	if !ok {
		return domain.CompareTarget{}, fmt.Errorf("%w (%s)", ErrListingNotStored, id)
	}
	return domain.NewCompareTarget(l, row)
}

// addNearby suma al grupo los avisos que hoy cumplen los criterios y
// devuelve los ids encontrados.
func (c *Compare) addNearby(ctx context.Context, id int64, t domain.CompareTarget, cr domain.CompareCriteria, now time.Time) ([]string, error) {
	near, err := c.store.Nearby(ctx, t, cr, domain.CompareMaxMembers)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(near))
	for i, n := range near {
		ids[i] = n.Row.ID
	}
	_, err = c.store.AddMembers(ctx, id, ids, now)
	return ids, err
}

// Refresh vuelve a buscar la competencia (suma los avisos nuevos de la zona)
// y pide las fichas del aviso y del grupo para medir vistas y precio.
func (c *Compare) Refresh(ctx context.Context, cmp domain.Comparison) (added, queued int, err error) {
	now := c.d.Clock.Now()
	// Pase lo que pase, la próxima vez es en un intervalo (no se reintenta
	// cada minuto una comparación cuyo aviso se borró).
	defer func() {
		if mErr := c.store.MarkRefreshed(context.WithoutCancel(ctx), cmp.ID, now); mErr != nil {
			err = errors.Join(err, mErr)
		}
	}()
	target, err := c.target(ctx, cmp.TargetID)
	if err != nil {
		return 0, 0, err
	}
	before := cmp.Members
	if _, err = c.addNearby(ctx, cmp.ID, target, cmp.Criteria, now); err != nil {
		return 0, 0, err
	}
	members, err := c.store.MemberRows(ctx, cmp.ID, target.Geo)
	if err != nil {
		return 0, 0, err
	}
	fresh := now.Add(-detailFresh)
	q, err := c.store.EnqueueDetails(ctx, []string{cmp.TargetID}, detailPriorityTarget, fresh, now)
	if err != nil {
		return 0, 0, err
	}
	ids := make([]string, 0, len(members))
	for _, m := range members {
		if m.Row.DelistedAt == nil {
			ids = append(ids, m.Row.ID)
		}
	}
	n, err := c.store.EnqueueDetails(ctx, ids, detailPriorityMember, fresh, now)
	return max(len(members)-before, 0), q + n, err
}

// RefreshDue refresca las comparaciones vencidas. Devuelve cuántas.
func (c *Compare) RefreshDue(ctx context.Context) (int, error) {
	due, err := c.store.DueComparisons(ctx, c.d.Clock.Now())
	if err != nil {
		return 0, err
	}
	var errs []error
	for _, cmp := range due {
		added, queued, err := c.Refresh(ctx, cmp)
		if err != nil {
			errs = append(errs, fmt.Errorf("comparación %d: %w", cmp.ID, err))
			continue
		}
		c.d.logger().Info("comparación refrescada", "id", cmp.ID, "nuevos", added, "fichas_pedidas", queued)
	}
	return len(due), errors.Join(errs...)
}

// ComparisonView es una comparación con todo lo que se muestra.
type ComparisonView struct {
	Comparison domain.Comparison
	Target     domain.CompareTarget
	Listing    domain.Listing
	// TargetChanges: cambios de precio del aviso.
	TargetChanges []domain.PriceChange
	Members       []domain.Comparable
	Summary       domain.CompareSummary
	// Views: mediciones de vistas por aviso (incluido el comparado).
	Views map[string][]domain.ViewPoint
	// Pending: fichas del grupo que faltan leer.
	Pending int
}

// Get arma una comparación del usuario (userID 0 = de cualquiera).
func (c *Compare) Get(ctx context.Context, userID, id int64) (ComparisonView, error) {
	var v ComparisonView
	cmp, ok, err := c.store.Comparison(ctx, userID, id)
	if err != nil {
		return v, err
	}
	if !ok {
		return v, ErrNotFound
	}
	v.Comparison = cmp
	l, row, _, ok, err := c.store.ListingDetail(ctx, cmp.TargetID)
	if err != nil {
		return v, err
	}
	if !ok {
		return v, fmt.Errorf("%w (%s)", ErrListingNotStored, cmp.TargetID)
	}
	v.Listing = l
	if v.Target, err = domain.NewCompareTarget(l, row); err != nil {
		return v, err
	}
	if v.Members, err = c.store.MemberRows(ctx, id, v.Target.Geo); err != nil {
		return v, err
	}
	return v, c.fill(ctx, &v)
}

// fill suma a la vista los cambios de precio, las vistas, las fichas
// pendientes y el resumen.
func (c *Compare) fill(ctx context.Context, v *ComparisonView) error {
	ids := make([]string, 0, len(v.Members)+1)
	ids = append(ids, v.Target.Row.ID)
	for _, m := range v.Members {
		ids = append(ids, m.Row.ID)
	}
	now := c.d.Clock.Now()
	since := now.Add(-compareHistory)
	changes, err := c.store.PriceChangesOf(ctx, ids, since)
	if err != nil {
		return err
	}
	v.TargetChanges = changes[v.Target.Row.ID]
	for i := range v.Members {
		v.Members[i].Changes = changes[v.Members[i].Row.ID]
	}
	if v.Views, err = c.store.ViewsOf(ctx, ids, since); err != nil {
		return err
	}
	if v.Pending, err = c.store.PendingDetails(ctx, ids); err != nil {
		return err
	}
	v.Summary = domain.SummarizeComparison(v.Target, v.Members, v.TargetChanges, now)
	return nil
}

// PreviewOptions configura una comparación al vuelo (sin guardarla).
type PreviewOptions struct {
	// FetchDetails lee en el momento las fichas de los competidores sin
	// vistas recientes (una por una, con el ritmo del rate limit).
	FetchDetails bool
	// Progress se llama tras cada ficha leída (opcional).
	Progress func(done, total int, id string, err error)
}

// Preview compara el aviso con su zona sin guardar la comparación (la CLI).
// Las fichas leídas sí quedan en la base. Si el anti-bot frena las fichas
// de los competidores, se deja de pedirlas y se devuelve lo que haya, con
// el bloqueo en FetchErr.
func (c *Compare) Preview(ctx context.Context, req CompareRequest, opts PreviewOptions) (ComparisonView, CompareResult, error) {
	var v ComparisonView
	var res CompareResult
	target, fetchErr, err := c.prepare(ctx, req)
	res.FetchErr = fetchErr
	if err != nil {
		return v, res, err
	}
	v.Target = target
	v.Comparison = domain.Comparison{TargetID: target.Row.ID, TargetTitle: target.Row.Title, Criteria: req.Criteria}
	if v.Members, err = c.store.Nearby(ctx, target, req.Criteria, domain.CompareMaxMembers); err != nil {
		return v, res, err
	}
	if opts.FetchDetails && c.detail != nil {
		if err := c.fetchMembers(ctx, v.Members, opts.Progress); err != nil {
			if !ports.IsChallenge(err) {
				return v, res, err
			}
			res.FetchErr = errors.Join(res.FetchErr, err)
		}
		if v.Members, err = c.store.Nearby(ctx, target, req.Criteria, domain.CompareMaxMembers); err != nil {
			return v, res, err
		}
	}
	v.Comparison.Members = len(v.Members)
	return v, res, c.fill(ctx, &v)
}

// fetchMembers lee las fichas de los competidores activos que no se leyeron
// hace poco. Corta ante el anti-bot.
func (c *Compare) fetchMembers(ctx context.Context, members []domain.Comparable, progress func(int, int, string, error)) error {
	fresh := c.d.Clock.Now().Add(-detailFresh)
	var todo []domain.ListingRow
	for _, m := range members {
		if m.Row.DelistedAt == nil && (m.Row.DetailAt == nil || m.Row.DetailAt.Before(fresh)) {
			todo = append(todo, m.Row)
		}
	}
	for i, r := range todo {
		li, err := c.detail.Execute(ctx, r.URL)
		if err == nil {
			err = c.store.SaveListing(ctx, li)
		}
		if progress != nil {
			progress(i+1, len(todo), r.ID, err)
		}
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case ports.IsChallenge(err):
			return err
		case err != nil:
			c.d.logger().Warn("no se pudo leer la ficha", "id", r.ID, "error", err)
		}
	}
	return nil
}

// Pending cuenta las fichas del grupo que faltan leer.
func (c *Compare) Pending(ctx context.Context, userID, id int64) (int, error) {
	cmp, ok, err := c.store.Comparison(ctx, userID, id)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrNotFound
	}
	members, err := c.store.MemberRows(ctx, id, domain.GeoPoint{})
	if err != nil {
		return 0, err
	}
	ids := []string{cmp.TargetID}
	for _, m := range members {
		ids = append(ids, m.Row.ID)
	}
	return c.store.PendingDetails(ctx, ids)
}

// Share crea (o devuelve, si ya existe) el token del link de solo lectura
// de una comparación del usuario.
func (c *Compare) Share(ctx context.Context, userID, id int64) (string, error) {
	cmp, ok, err := c.store.Comparison(ctx, userID, id)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNotFound
	}
	if cmp.ShareToken != "" {
		return cmp.ShareToken, nil
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	return token, c.store.SetShareToken(ctx, userID, id, &token)
}

// Unshare revoca el link de solo lectura.
func (c *Compare) Unshare(ctx context.Context, userID, id int64) error {
	return c.store.SetShareToken(ctx, userID, id, nil)
}

// GetShared arma la comparación compartida con ese token (ErrNotFound si no
// existe o se revocó).
func (c *Compare) GetShared(ctx context.Context, token string) (ComparisonView, error) {
	cmp, ok, err := c.store.ComparisonByToken(ctx, token)
	if err != nil {
		return ComparisonView{}, err
	}
	if !ok {
		return ComparisonView{}, ErrNotFound
	}
	return c.Get(ctx, 0, cmp.ID)
}

// List devuelve las comparaciones del usuario.
func (c *Compare) List(ctx context.Context, userID int64) ([]domain.Comparison, error) {
	return c.store.UserComparisons(ctx, userID)
}

// Delete borra una comparación del usuario.
func (c *Compare) Delete(ctx context.Context, userID, id int64) error {
	return c.store.DeleteComparison(ctx, userID, id)
}

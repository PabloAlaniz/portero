package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/pabloalaniz/portero/internal/ports"
)

// detailRetryAfterChallenge: espera antes de reintentar una ficha bloqueada
// por el anti-bot.
const detailRetryAfterChallenge = 15 * time.Minute

// DetailRefresher lee las fichas pedidas en la cola (vistas, días publicado
// y precio de los avisos que se comparan) y las guarda.
type DetailRefresher struct {
	d      Deps
	detail *GetListingDetail
	queue  ports.DetailQueue
	store  ports.ListingWriter
	name   string
}

// NewDetailRefresher construye el caso de uso. name identifica al worker.
func NewDetailRefresher(d Deps, queue ports.DetailQueue, store ports.ListingWriter, name string) *DetailRefresher {
	return &DetailRefresher{d: d, detail: NewGetListingDetail(d), queue: queue, store: store, name: name}
}

// RunOnce lee una ficha de la cola. ran=false si no había ninguna. Ante el
// anti-bot la ficha vuelve a la cola con espera y se devuelve el error, para
// que el worker no siga pidiendo.
func (r *DetailRefresher) RunOnce(ctx context.Context) (ran bool, err error) {
	id, ok, err := r.queue.ClaimDetail(ctx, r.name, r.d.Clock.Now())
	if err != nil || !ok {
		return false, err
	}
	target := id
	if l, _, _, found, err := r.store.ListingDetail(ctx, id); err == nil && found && l.URL != "" {
		target = l.URL
	}
	li, err := r.detail.Execute(ctx, target)
	if err == nil {
		err = r.store.SaveListing(ctx, li)
	}
	now := r.d.Clock.Now()
	done := context.WithoutCancel(ctx)
	switch {
	case err == nil:
		return true, r.queue.FinishDetail(done, id, "", nil, now)
	case ctx.Err() != nil:
		// Apagado: vuelve a la cola sin contar como falla.
		at := now
		return true, errors.Join(err, r.queue.FinishDetail(done, id, "", &at, now))
	case ports.IsChallenge(err):
		at := now.Add(detailRetryAfterChallenge)
		return true, errors.Join(err, r.queue.FinishDetail(done, id, err.Error(), &at, now))
	}
	r.d.logger().Warn("no se pudo leer la ficha pedida", "id", id, "error", err)
	return true, r.queue.FinishDetail(done, id, err.Error(), nil, now)
}

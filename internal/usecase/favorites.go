package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Favorites gestiona las listas de avisos favoritos de cada usuario.
type Favorites struct {
	repo  ports.FavoritesRepo
	clock ports.Clock
	// details pide la ficha de un aviso recién guardado, para que sus
	// vistas aparezcan sin esperar a la revisión diaria (opcional).
	details DetailRequester
}

// DetailRequester pide leer fichas (lo implementa la cola de fichas).
type DetailRequester interface {
	EnqueueDetails(ctx context.Context, ids []string, priority int, freshAfter, now time.Time) (int, error)
}

// WithDetails hace que guardar un favorito pida su ficha.
func (f *Favorites) WithDetails(q DetailRequester) *Favorites {
	f.details = q
	return f
}

// NewFavorites construye el caso de uso.
func NewFavorites(repo ports.FavoritesRepo, clock ports.Clock) *Favorites {
	return &Favorites{repo: repo, clock: clock}
}

// Lists devuelve las listas del usuario.
func (f *Favorites) Lists(ctx context.Context, userID int64) ([]domain.FavoriteList, error) {
	return f.repo.FavoriteLists(ctx, userID)
}

// Create crea una lista.
func (f *Favorites) Create(ctx context.Context, userID int64, name string) (domain.FavoriteList, error) {
	name, err := domain.ValidateFavoriteListName(name)
	if err != nil {
		return domain.FavoriteList{}, err
	}
	return f.repo.CreateFavoriteList(ctx, userID, name, f.clock.Now())
}

// Rename cambia el nombre de una lista del usuario.
func (f *Favorites) Rename(ctx context.Context, userID, listID int64, name string) error {
	name, err := domain.ValidateFavoriteListName(name)
	if err != nil {
		return err
	}
	return f.repo.RenameFavoriteList(ctx, userID, listID, name)
}

// Delete borra una lista del usuario (y sus avisos guardados).
func (f *Favorites) Delete(ctx context.Context, userID, listID int64) error {
	return f.repo.DeleteFavoriteList(ctx, userID, listID)
}

// Get devuelve una lista del usuario con sus avisos.
func (f *Favorites) Get(ctx context.Context, userID, listID int64) (domain.FavoriteList, []domain.FavoriteItem, error) {
	l, ok, err := f.repo.FavoriteList(ctx, userID, listID)
	if err != nil {
		return l, nil, err
	}
	if !ok {
		return l, nil, ErrNotFound
	}
	items, err := f.repo.FavoriteItems(ctx, userID, listID)
	return l, items, err
}

// DefaultList devuelve la lista por defecto del usuario: la primera que
// tenga, o "Favoritos" recién creada.
func (f *Favorites) DefaultList(ctx context.Context, userID int64) (domain.FavoriteList, error) {
	lists, err := f.repo.FavoriteLists(ctx, userID)
	if err != nil {
		return domain.FavoriteList{}, err
	}
	if len(lists) > 0 {
		return lists[0], nil
	}
	l, err := f.repo.CreateFavoriteList(ctx, userID, domain.DefaultFavoriteList, f.clock.Now())
	if errors.Is(err, ports.ErrConflict) { // otro pedido la creó recién
		lists, err = f.repo.FavoriteLists(ctx, userID)
		if err == nil && len(lists) > 0 {
			return lists[0], nil
		}
	}
	return l, err
}

// Toggle agrega o quita un aviso de una lista (listID 0 = lista por
// defecto). Devuelve si quedó guardado.
func (f *Favorites) Toggle(ctx context.Context, userID, listID int64, listingID string) (bool, error) {
	if listID == 0 {
		l, err := f.DefaultList(ctx, userID)
		if err != nil {
			return false, err
		}
		listID = l.ID
	}
	in, err := f.repo.FavoriteListsWith(ctx, userID, []string{listingID})
	if err != nil {
		return false, err
	}
	for _, id := range in[listingID] {
		if id == listID {
			return false, f.repo.RemoveFavorite(ctx, userID, listID, listingID)
		}
	}
	if err := f.repo.AddFavorite(ctx, userID, listID, listingID, f.clock.Now()); err != nil {
		return false, err
	}
	return true, nil
}

// Add guarda un aviso en una lista (sin efecto si ya estaba).
func (f *Favorites) Add(ctx context.Context, userID, listID int64, listingID string) error {
	now := f.clock.Now()
	if err := f.repo.AddFavorite(ctx, userID, listID, listingID, now); err != nil {
		return err
	}
	if f.details != nil {
		// Guardar el favorito no depende de la cola: si falla el pedido, la
		// revisión diaria lo vuelve a intentar.
		_, _ = f.details.EnqueueDetails(ctx, []string{listingID}, detailPriorityTarget, now.Add(-detailFresh), now)
	}
	return nil
}

// Remove quita un aviso de una lista.
func (f *Favorites) Remove(ctx context.Context, userID, listID int64, listingID string) error {
	return f.repo.RemoveFavorite(ctx, userID, listID, listingID)
}

// Marked devuelve, para cada aviso, en qué listas del usuario está.
func (f *Favorites) Marked(ctx context.Context, userID int64, listingIDs []string) (map[string][]int64, error) {
	return f.repo.FavoriteListsWith(ctx, userID, listingIDs)
}

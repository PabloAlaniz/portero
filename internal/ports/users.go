package ports

import (
	"context"
	"errors"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// ErrConflict indica que el registro ya existe (p. ej. un email repetido).
var ErrConflict = errors.New("ya existe")

// ErrNotFound indica que el registro no existe o no es del usuario.
var ErrNotFound = errors.New("no encontrado")

// UserRepo guarda los usuarios.
type UserRepo interface {
	// CreateUser devuelve ErrConflict si el email ya existe.
	CreateUser(ctx context.Context, u domain.User, passwordHash string) (domain.User, error)
	// UserByEmail devuelve el usuario y su hash de contraseña.
	UserByEmail(ctx context.Context, email string) (domain.User, string, bool, error)
	Users(ctx context.Context) ([]domain.User, error)
	SetPassword(ctx context.Context, userID int64, passwordHash string) error
	SetDisabled(ctx context.Context, userID int64, disabled bool, at time.Time) error
	SetRole(ctx context.Context, userID int64, role domain.Role) error
}

// SessionRepo guarda las sesiones. Solo se guarda el hash del token.
type SessionRepo interface {
	CreateSession(ctx context.Context, tokenHash []byte, s domain.Session, userAgent string) error
	// SessionUser devuelve la sesión vigente y su usuario (activo).
	SessionUser(ctx context.Context, tokenHash []byte, now time.Time) (domain.Session, domain.User, bool, error)
	DeleteSession(ctx context.Context, tokenHash []byte) error
	DeleteUserSessions(ctx context.Context, userID int64) error
	PurgeSessions(ctx context.Context, now time.Time) (int, error)
}

// SavedSearchRepo guarda las búsquedas de cada usuario. Las lecturas y
// escrituras van siempre acotadas al usuario dueño.
type SavedSearchRepo interface {
	CreateSearch(ctx context.Context, s domain.SavedSearch) (int64, error)
	UpdateSearch(ctx context.Context, s domain.SavedSearch) error
	DeleteSearch(ctx context.Context, userID, id int64) error
	Search(ctx context.Context, userID, id int64) (domain.SavedSearch, bool, error)
	Searches(ctx context.Context, userID int64) ([]domain.SavedSearch, error)
}

// ListingQuery consulta los avisos guardados.
type ListingQuery interface {
	// FindListings devuelve una página de avisos y el total que cumple el filtro.
	FindListings(ctx context.Context, f domain.ListingFilter, p domain.ListingPage) ([]domain.ListingRow, int, error)
	// FilterChanges: nuevos, bajas y cambios de precio desde since entre los
	// avisos del filtro. Los avisos de la primera vuelta de cada unidad no
	// cuentan como nuevos (línea de base).
	FilterChanges(ctx context.Context, f domain.ListingFilter, since time.Time) (domain.Changes, error)
	// ListingDetail devuelve el aviso completo, su fila y su historial.
	ListingDetail(ctx context.Context, id string) (domain.Listing, domain.ListingRow, []domain.PricePoint, bool, error)
	// FilterStats resume precio y precio/m² de los avisos del filtro, por
	// moneda (la más frecuente primero).
	FilterStats(ctx context.Context, f domain.ListingFilter) ([]domain.FilterStats, error)
	// Series devuelve la evolución semanal del filtro en las últimas weeks
	// semanas, en la moneda cur, con el precio vigente al cierre de cada
	// semana. Los atributos del filtro se evalúan con los datos actuales.
	Series(ctx context.Context, f domain.ListingFilter, cur domain.Currency, weeks int, now time.Time) (domain.Series, error)
	// CurrencyShare devuelve, por semana, los avisos activos del filtro en
	// pesos y en dólares (precio vigente al cierre de cada semana).
	CurrencyShare(ctx context.Context, f domain.ListingFilter, weeks int, now time.Time) ([]domain.CurrencySharePoint, error)
	// CountSeries devuelve los conteos de una fuente, ubicación y tipo desde
	// since, por operación. Los totales de fuentes distintas no se mezclan.
	CountSeries(ctx context.Context, src domain.SourceID, location, propertyType string, since time.Time) (map[domain.Operation][]domain.CountPoint, error)
	// LatestCounts devuelve el último conteo de cada operación × tipo de una
	// fuente y ubicación, más los de hace 7 y 30 días para comparar.
	LatestCounts(ctx context.Context, src domain.SourceID, location string, now time.Time) ([]domain.CountSummary, error)
	// CoveredNeighborhoods cuenta los barrios con al menos una vuelta completa
	// de crawl para la operación (base de las estadísticas por aviso).
	CoveredNeighborhoods(ctx context.Context, op domain.Operation) (int, error)
	// ListingViews devuelve las mediciones de vistas de un aviso.
	ListingViews(ctx context.Context, id string) ([]domain.ViewPoint, error)
	// TopViewed devuelve los avisos del filtro que más vistas por día sumaron
	// entre sus dos últimas mediciones, y cuántos tienen dos mediciones.
	TopViewed(ctx context.Context, f domain.ListingFilter, limit int) ([]domain.ListingRow, int, error)
	// Facets devuelve los tipos y barrios presentes para una operación.
	Facets(ctx context.Context, op domain.Operation) (domain.Facets, error)
	// Neighborhoods cuenta los avisos activos (sin emprendimientos) por
	// ciudad y barrio: la base de las páginas públicas por barrio.
	Neighborhoods(ctx context.Context) ([]domain.NeighborhoodCount, error)
}

// PasswordHasher hashea y verifica contraseñas.
type PasswordHasher interface {
	Hash(password string) (string, error)
	// Verify devuelve nil si la contraseña corresponde al hash.
	Verify(hash, password string) error
}

// FavoritesRepo guarda las listas de avisos favoritos. Todo va acotado al
// usuario dueño: una lista de otro no existe.
type FavoritesRepo interface {
	FavoriteLists(ctx context.Context, userID int64) ([]domain.FavoriteList, error)
	// CreateFavoriteList devuelve ErrConflict si el usuario ya tiene una con ese nombre.
	CreateFavoriteList(ctx context.Context, userID int64, name string, at time.Time) (domain.FavoriteList, error)
	RenameFavoriteList(ctx context.Context, userID, listID int64, name string) error
	DeleteFavoriteList(ctx context.Context, userID, listID int64) error
	FavoriteList(ctx context.Context, userID, listID int64) (domain.FavoriteList, bool, error)
	FavoriteItems(ctx context.Context, userID, listID int64) ([]domain.FavoriteItem, error)
	// AddFavorite guarda el aviso con su precio actual; si ya estaba no hace nada.
	AddFavorite(ctx context.Context, userID, listID int64, listingID string, at time.Time) error
	RemoveFavorite(ctx context.Context, userID, listID int64, listingID string) error
	// FavoriteListsWith devuelve los ids de las listas del usuario que tienen
	// cada aviso (para pintar las estrellas).
	FavoriteListsWith(ctx context.Context, userID int64, listingIDs []string) (map[string][]int64, error)
	// FollowedListingIDs devuelve los avisos que algún usuario sigue: en
	// favoritos o en una comparación activa (se les miden las vistas en cada
	// vuelta).
	FollowedListingIDs(ctx context.Context) (map[string]bool, error)
}

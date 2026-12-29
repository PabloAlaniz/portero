package ports

import (
	"context"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// ComparisonRepo guarda las comparaciones de un aviso contra su zona y
// consulta los avisos cercanos. Las lecturas y escrituras por usuario van
// acotadas al dueño: una comparación de otro no existe.
type ComparisonRepo interface {
	// Nearby devuelve los avisos que cumplen los criterios alrededor del
	// aviso (sin él), los más cercanos primero, hasta limit.
	Nearby(ctx context.Context, t domain.CompareTarget, c domain.CompareCriteria, limit int) ([]domain.Comparable, error)
	CreateComparison(ctx context.Context, c domain.Comparison) (int64, error)
	// Comparison devuelve una comparación del usuario (userID 0 = de cualquiera).
	Comparison(ctx context.Context, userID, id int64) (domain.Comparison, bool, error)
	UserComparisons(ctx context.Context, userID int64) ([]domain.Comparison, error)
	DeleteComparison(ctx context.Context, userID, id int64) error
	// AddMembers suma avisos al grupo (los que ya estaban se ignoran) y
	// devuelve cuántos agregó.
	AddMembers(ctx context.Context, id int64, listingIDs []string, at time.Time) (int, error)
	// MemberRows devuelve el grupo con la distancia de cada aviso a from.
	MemberRows(ctx context.Context, id int64, from domain.GeoPoint) ([]domain.Comparable, error)
	// SetShareToken guarda el token del link de solo lectura de una
	// comparación del usuario (nil lo revoca). ErrNotFound si no es suya.
	SetShareToken(ctx context.Context, userID, id int64, token *string) error
	// ComparisonByToken devuelve la comparación compartida con ese token.
	ComparisonByToken(ctx context.Context, token string) (domain.Comparison, bool, error)
	// DueComparisons devuelve las comparaciones activas a refrescar.
	DueComparisons(ctx context.Context, now time.Time) ([]domain.Comparison, error)
	// MarkRefreshed agenda el próximo refresco.
	MarkRefreshed(ctx context.Context, id int64, at time.Time) error
	// PriceChangesOf devuelve los cambios de precio de los avisos desde
	// since, por aviso y del más viejo al más nuevo.
	PriceChangesOf(ctx context.Context, ids []string, since time.Time) (map[string][]domain.PriceChange, error)
	// ViewsOf devuelve las mediciones de vistas de los avisos desde since.
	ViewsOf(ctx context.Context, ids []string, since time.Time) (map[string][]domain.ViewPoint, error)
}

// DetailQueue es la cola de fichas a leer. Varios workers pueden tomar a la
// vez: ClaimDetail nunca entrega la misma ficha dos veces.
type DetailQueue interface {
	// EnqueueDetails pide leer las fichas. Una que ya está en cola solo sube
	// de prioridad; una leída después de freshAfter, o que falló después de
	// esa fecha, no se vuelve a pedir.
	EnqueueDetails(ctx context.Context, ids []string, priority int, freshAfter, now time.Time) (int, error)
	// ClaimDetail toma la próxima ficha (ok=false si no hay).
	ClaimDetail(ctx context.Context, worker string, now time.Time) (listingID string, ok bool, err error)
	// FinishDetail cierra el pedido. Con retryAt no nulo vuelve a la cola
	// para esa hora (anti-bot); si no, queda hecho o fallido según err.
	FinishDetail(ctx context.Context, listingID, errMsg string, retryAt *time.Time, now time.Time) error
	// RequeueStaleDetails devuelve a la cola las fichas en curso sin
	// heartbeat desde before (un worker que murió).
	RequeueStaleDetails(ctx context.Context, before time.Time) (int, error)
	// PendingDetails cuenta las fichas en cola o en curso entre ids.
	PendingDetails(ctx context.Context, ids []string) (int, error)
}

// ListingWriter guarda avisos sueltos (fuera de una corrida de cobertura):
// la ficha de un aviso leída a pedido.
type ListingWriter interface {
	// SaveListing combina el aviso con lo guardado (los datos del listado que
	// la ficha no trae) y lo escribe con su historial de precio y vistas.
	SaveListing(ctx context.Context, l domain.Listing) error
	// ListingDetail devuelve el aviso guardado, su fila y su historial.
	ListingDetail(ctx context.Context, id string) (domain.Listing, domain.ListingRow, []domain.PricePoint, bool, error)
}

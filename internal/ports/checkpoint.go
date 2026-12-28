package ports

import (
	"context"

	"github.com/pabloalaniz/portero/internal/domain"
)

// CheckpointStore guarda y recupera el estado de un crawl para reanudarlo.
type CheckpointStore interface {
	Load(ctx context.Context, key string) (domain.CrawlState, bool, error)
	Save(ctx context.Context, key string, state domain.CrawlState) error
}

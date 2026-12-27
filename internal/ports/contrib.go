package ports

import (
	"context"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// ContributorRepo guarda las claves de aportante (solo su hash).
type ContributorRepo interface {
	CreateContributor(ctx context.Context, keyHash string, at time.Time) (domain.Contributor, error)
	// ContributorByKey busca por hash de clave; ok=false si no existe.
	ContributorByKey(ctx context.Context, keyHash string) (c domain.Contributor, ok bool, err error)
}

// ContributionRecord es lo que el servidor registra de cada aporte.
type ContributionRecord struct {
	ContributorID int64
	Meta          domain.ContributionMeta
	End           domain.ContributionEnd
	Status        string // domain.ContributionAccepted | domain.ContributionQuarantined
	Reason        string
	Checked       int
	Mismatched    int
	ReceivedAt    time.Time
}

// ContributionRepo persiste aportes.
type ContributionRepo interface {
	// SaveContribution registra el aporte y, si fue aceptado, escribe sus
	// avisos (upsert + historial) como una corrida de la búsqueda, anotando
	// de qué aporte vino cada uno. Devuelve el id del aporte.
	SaveContribution(ctx context.Context, rec ContributionRecord, listings []domain.Listing) (int64, error)
}

// SitemapRepo guarda los avisos vistos en el sitemap.
type SitemapRepo interface {
	// SaveSitemap hace upsert de las entradas y registra la pasada; devuelve
	// cuántos avisos eran nuevos.
	SaveSitemap(ctx context.Context, entries []domain.SitemapEntry, res domain.SitemapResult) (newCount int, err error)
}

// FreshnessQuery arma el informe público de cobertura.
type FreshnessQuery interface {
	Freshness(ctx context.Context, now time.Time) (domain.FreshnessReport, error)
}

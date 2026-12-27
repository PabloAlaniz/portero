package usecase

import (
	"context"

	"github.com/pabloalaniz/portero/internal/domain"
)

// GetListingDetail obtiene la ficha completa de un aviso por URL, por
// "fuente/id" o por id en la fuente por defecto.
type GetListingDetail struct{ loader pageLoader }

// NewGetListingDetail construye el caso de uso.
func NewGetListingDetail(d Deps) *GetListingDetail {
	return &GetListingDetail{loader: pageLoader{d: d}}
}

// Execute devuelve el aviso de la ficha indicada.
func (uc *GetListingDetail) Execute(ctx context.Context, idOrURL string) (domain.Listing, error) {
	src, u, err := resolveListing(uc.loader.d.Sources, idOrURL)
	if err != nil {
		return domain.Listing{}, err
	}
	li, err := uc.loader.loadDetail(ctx, src, u)
	if err != nil {
		return domain.Listing{}, err
	}
	li.DetailLoaded = true
	return li, li.Validate()
}

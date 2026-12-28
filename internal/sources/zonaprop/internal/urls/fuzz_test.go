package urls

import (
	"testing"

	"github.com/pabloalaniz/portero/internal/domain"
)

// FuzzSearchURLRoundTrip: una URL armada por el builder, pegada de vuelta con
// --url, reconstruye exactamente la misma URL (para cualquier página).
func FuzzSearchURLRoundTrip(f *testing.F) {
	f.Add(uint8(0), "departamentos", "Palermo", uint8(2), uint8(3), int64(100000), int64(200000), uint8(0), 1)
	f.Add(uint8(1), "casas", "San Isidro", uint8(4), uint8(0), int64(0), int64(0), uint8(3), 3)
	f.Add(uint8(2), "ph", "", uint8(0), uint8(0), int64(1), int64(2), uint8(1), 7)
	f.Add(uint8(1), "departamentos", "pagina 3", uint8(0), uint8(0), int64(0), int64(0), uint8(3), 1)
	ops := []domain.Operation{domain.OperationSale, domain.OperationRent, domain.OperationTempRent}
	sorts := []domain.SortOrder{domain.SortPriceAsc, domain.SortPriceDesc, domain.SortNewest, domain.SortRelevance}
	b := New("https://www.portal.test")
	f.Fuzz(func(t *testing.T, op uint8, ptype, loc string, rmin, rmax uint8, pmin, pmax int64, sort uint8, page int) {
		q := domain.SearchQuery{
			Operation:    ops[int(op)%len(ops)],
			PropertyType: domain.NormalizePropertyType(domain.Slugify(ptype)),
			Location:     domain.Slugify(loc),
			Sort:         sorts[int(sort)%len(sorts)],
		}
		if rmin > 0 {
			q.Rooms = &domain.RoomsRange{Min: int(rmin), Max: int(rmax)}
		}
		if pmin > 0 || pmax > 0 {
			q.Price = &domain.PriceRange{Min: pmin, Max: pmax, Currency: q.Operation.DefaultCurrency()}
		}
		u1, err := b.SearchURL(q, page)
		if err != nil {
			return // query inválida: la rechaza Validate
		}
		slug, err := ParseSearchURL(u1)
		if err != nil {
			t.Fatalf("ParseSearchURL(%q): %v", u1, err)
		}
		u2, err := b.SearchURL(domain.SearchQuery{Native: slug, Operation: q.Operation, Sort: q.Sort}, page)
		if err != nil {
			t.Fatalf("SearchURL(raw %q): %v", slug, err)
		}
		if u1 != u2 {
			t.Fatalf("round-trip distinto:\n  %s\n  %s", u1, u2)
		}
	})
}

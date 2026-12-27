package local

import (
	"slices"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

func TestDashboardMeta(t *testing.T) {
	usd := func(n int) []domain.ResultItem {
		out := make([]domain.ResultItem, n)
		for i := range out {
			out[i].Currency = domain.CurrencyUSD
		}
		return out
	}
	cases := []struct {
		key   string
		items []domain.ResultItem
		title string
		op    domain.Operation
		cur   domain.Currency
	}{
		{"departamentos-alquiler-retiro-orden-precio-ascendente", nil, "Departamentos · Alquiler", domain.OperationRent, domain.CurrencyARS},
		{"casas-venta-nordelta", nil, "Casas · Venta", domain.OperationSale, domain.CurrencyUSD},
		{"departamentos-alquiler-temporal-palermo", nil, "Departamentos · Alquiler temporal", domain.OperationTempRent, domain.CurrencyARS},
		// Sin operación en la clave: la moneda mayoritaria.
		{"algo-raro", usd(2), "Algo", domain.OperationUnknown, domain.CurrencyUSD},
	}
	for _, c := range cases {
		d, err := buildDashboard(c.key, c.items, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if d.Title != c.title || d.Meta.Operation != string(c.op) || d.Meta.Currency != string(c.cur) || d.Meta.FXRate != domain.DefaultFXRate {
			t.Errorf("%s: %q %q %q %v", c.key, d.Title, d.Meta.Operation, d.Meta.Currency, d.Meta.FXRate)
		}
	}

	hoods := []domain.ResultItem{
		{ListingRow: domain.ListingRow{Neighborhood: "Retiro"}},
		{ListingRow: domain.ListingRow{Neighborhood: "Recoleta"}},
		{ListingRow: domain.ListingRow{Neighborhood: "Retiro"}},
	}
	started := time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)
	d, _ := buildDashboard("departamentos-venta-x", hoods, &domain.LocalSearch{Runs: 2, StartedAt: started}, 1200)
	if d.Title != "Departamentos · Venta · Retiro, Recoleta" || d.Meta.FXRate != 1200 || d.Meta.Runs != 2 || d.Meta.LastRunAt != started.Unix() {
		t.Errorf("con barrios y corrida: %q %+v", d.Title, d.Meta)
	}
	many := append(slices.Clone(hoods), domain.ResultItem{ListingRow: domain.ListingRow{Neighborhood: "Palermo"}},
		domain.ResultItem{ListingRow: domain.ListingRow{Neighborhood: "Belgrano"}})
	if d, _ := buildDashboard("departamentos-venta-x", many, nil, 0); d.Title != "Departamentos · Venta · 4 barrios" {
		t.Errorf("muchos barrios: %q", d.Title)
	}
	// Un barrio vecino con pocos avisos no entra en el título.
	mostly := make([]domain.ResultItem, 40)
	for i := range mostly {
		mostly[i].Neighborhood = "Retiro"
	}
	mostly = append(mostly, domain.ResultItem{ListingRow: domain.ListingRow{Neighborhood: "Recoleta"}})
	if d, _ := buildDashboard("departamentos-venta-retiro", mostly, nil, 0); d.Title != "Departamentos · Venta · Retiro" || len(d.Meta.Hoods) != 2 {
		t.Errorf("barrio vecino: %q %v", d.Title, d.Meta.Hoods)
	}
}

package domain

import (
	"errors"
	"testing"
)

func TestListingValidate(t *testing.T) {
	if err := (Listing{Source: "zonaprop", ID: " "}).Validate(); !errors.Is(err, ErrInvalidListing) {
		t.Errorf("id vacío: %v", err)
	}
	for _, bad := range []Listing{{ID: "1"}, {ID: "1", Source: "F1"}, {ID: "a/1", Source: "zonaprop"}} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalidListing) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if err := (Listing{Source: "zonaprop", ID: "1"}).Validate(); err != nil {
		t.Error(err)
	}
}

func TestPriceString(t *testing.T) {
	if s := (Price{}).String(); s != "consultar" {
		t.Errorf("cero: %q", s)
	}
	if s := (Price{Amount: 1500, Currency: CurrencyUSD}).String(); s != "USD 1500" {
		t.Errorf("%q", s)
	}
}

func TestParseSortOrder(t *testing.T) {
	cases := []struct {
		in   string
		want SortOrder
	}{
		{"precio", SortPriceAsc},
		{" PRICE-ASC ", SortPriceAsc}, // trim + minúsculas
		{"precio-descendente", SortPriceDesc},
		{"price-desc", SortPriceDesc},
		{"recientes", SortNewest},
		{"newest", SortNewest},
		{"relevantes", SortRelevance},
		{"none", SortRelevance},
	}
	for _, c := range cases {
		if got, err := ParseSortOrder(c.in); err != nil || got != c.want {
			t.Errorf("ParseSortOrder(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	if _, err := ParseSortOrder("al-azar"); err == nil {
		t.Error("debería fallar")
	}
}

func TestQueryPriceHelpers(t *testing.T) {
	q := SearchQuery{Operation: OperationSale}
	if r := q.EffectivePriceRange(""); r.Min != 1 || r.Currency != CurrencyUSD {
		t.Errorf("rango por defecto: %+v", r)
	}
	if !q.Splittable() {
		t.Error("sin precio se puede partir")
	}
	q2 := q.WithPrice(PriceRange{Min: 10, Max: 10, Currency: CurrencyUSD})
	if q.Price != nil {
		t.Error("WithPrice no debe modificar el original")
	}
	if q2.Splittable() || q2.EffectivePriceRange("").Max != 10 {
		t.Errorf("rango de un valor: %+v", q2.Price)
	}
	if (SearchQuery{Native: "x"}).Splittable() {
		t.Error("un slug crudo no se parte")
	}
}

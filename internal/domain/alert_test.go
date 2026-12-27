package domain

import "testing"

func TestAlertRulesApply(t *testing.T) {
	pc := func(kind string, prev, cur float64) PriceChange {
		return PriceChange{Kind: kind, Previous: prev, Current: cur}
	}
	c := Changes{
		RunID:    3,
		New:      []ListingSummary{{ID: "1"}},
		Delisted: []ListingSummary{{ID: "2"}},
		PriceChanges: []PriceChange{
			pc("price", 100, 90),    // -10 %
			pc("price", 100, 98),    // -2 %
			pc("price", 100, 120),   // +20 %
			pc("expenses", 100, 50), // expensas -50 %
			pc("price", 100, 100),   // sin cambio
		},
	}
	cases := []struct {
		name               string
		r                  AlertRules
		nNew, nDel, nPrice int
	}{
		{"default", DefaultAlertRules(), 1, 1, 2},
		{"umbral 5 %", AlertRules{PriceDrops: true, MinChangePct: 5}, 0, 0, 1},
		{"solo subas", AlertRules{PriceRises: true}, 0, 0, 1},
		{"con expensas", AlertRules{PriceDrops: true, Expenses: true}, 0, 0, 3},
		{"nada", AlertRules{}, 0, 0, 0},
	}
	for _, tc := range cases {
		got := tc.r.Apply(c)
		if len(got.New) != tc.nNew || len(got.Delisted) != tc.nDel || len(got.PriceChanges) != tc.nPrice || got.RunID != 3 {
			t.Errorf("%s: %d/%d/%d", tc.name, len(got.New), len(got.Delisted), len(got.PriceChanges))
		}
	}
}

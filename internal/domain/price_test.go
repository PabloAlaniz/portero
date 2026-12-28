package domain

import "testing"

func TestPriceIsSymbolic(t *testing.T) {
	cases := []struct {
		p    Price
		want bool
	}{
		{Price{Amount: 0, Currency: CurrencyUSD}, false}, // sin precio, no simbólico
		{Price{Amount: 1, Currency: CurrencyUSD}, true},
		{Price{Amount: 10, Currency: CurrencyUSD}, true},
		{Price{Amount: 11, Currency: CurrencyUSD}, false},
		{Price{Amount: 1, Currency: CurrencyARS}, true},
		{Price{Amount: 1000, Currency: CurrencyARS}, true},
		{Price{Amount: 1001, Currency: CurrencyARS}, false},
		{Price{Amount: 5, Currency: CurrencyUnknown}, true},
	}
	for _, c := range cases {
		if got := c.p.IsSymbolic(); got != c.want {
			t.Errorf("%v: IsSymbolic=%v, quiero %v", c.p, got, c.want)
		}
	}
}

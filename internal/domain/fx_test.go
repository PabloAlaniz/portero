package domain

import "testing"

func TestExchangeRateLabel(t *testing.T) {
	for in, want := range map[float64]string{1630.5: "1.630,50", 980: "980,00", 1629.996: "1.630,00"} {
		if got := (ExchangeRate{ARSPerUSD: in}).Label(); got != want {
			t.Errorf("Label(%v)=%q, want %q", in, got, want)
		}
	}
}

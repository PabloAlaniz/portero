package domain

import "testing"

func TestCompareEvidence(t *testing.T) {
	usd := func(a float64) []Price { return []Price{{Amount: a, Currency: CurrencyUSD, Operation: OperationSale}} }
	const p1, p2 = "https://x/p1.html", "https://x/p2.html"
	v := VerifiedPages{
		Listings: map[string][]Listing{p1: {
			{ID: "1", Prices: usd(100)},
			{ID: "2", Prices: usd(200)},
			{ID: "3", Prices: usd(300)}, // no se subió: no cuenta
		}},
		Details: map[string]Listing{"9": {ID: "9", Prices: usd(900)}},
	}
	submitted := []Listing{
		{ID: "1", SearchURL: p1, Prices: usd(100)},
		{ID: "2", SearchURL: p1, Prices: usd(250)}, // precio cambiado
		{ID: "4", SearchURL: p1, Prices: usd(400)}, // inventado: no está en la página
		{ID: "5", SearchURL: p2, Prices: usd(500)}, // página sin evidencia: no se verifica
		{ID: "9", SearchURL: p2, Prices: usd(900)}, // verificado por su ficha
	}
	got := CompareEvidence(v, submitted)
	if got.Checked != 4 || got.Mismatched != 2 {
		t.Fatalf("checked=%d mismatched=%d", got.Checked, got.Mismatched)
	}
}

func TestCompareEvidenceDetailWins(t *testing.T) {
	usd := func(a float64) []Price { return []Price{{Amount: a, Currency: CurrencyUSD}} }
	const p1 = "https://x/p1.html"
	v := VerifiedPages{
		Listings: map[string][]Listing{p1: {{ID: "1", Prices: usd(100)}}},
		Details:  map[string]Listing{"1": {ID: "1", Prices: usd(95)}},
	}
	// El aviso se completó con la ficha (precio nuevo): coincide con la ficha.
	got := CompareEvidence(v, []Listing{{ID: "1", SearchURL: p1, Prices: usd(95)}})
	if got.Checked != 1 || got.Mismatched != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestSamePricesIgnoresOrderAndZero(t *testing.T) {
	a := []Price{
		{Amount: 100, Currency: CurrencyUSD, Operation: OperationSale},
		{Amount: 500000, Currency: CurrencyARS, Operation: OperationRent},
		{Amount: 0, Currency: CurrencyARS}, // "consultar"
	}
	b := []Price{
		{Amount: 500000, Currency: CurrencyARS, Operation: OperationRent},
		{Amount: 100, Currency: CurrencyUSD, Operation: OperationSale},
	}
	if !samePrices(a, b) {
		t.Error("deberían coincidir")
	}
	if samePrices(a, b[:1]) {
		t.Error("falta un precio: no deberían coincidir")
	}
}

func TestAcceptEvidence(t *testing.T) {
	cases := []struct {
		c    EvidenceCheck
		want bool
	}{
		{EvidenceCheck{}, false}, // sin evidencia
		{EvidenceCheck{Checked: 30, Mismatched: 0}, true},
		{EvidenceCheck{Checked: 30, Mismatched: 1}, true},  // 3% tolerado
		{EvidenceCheck{Checked: 30, Mismatched: 5}, false}, // 17%
	}
	for _, c := range cases {
		if ok, reason := AcceptEvidence(c.c, 0.05); ok != c.want {
			t.Errorf("%+v: %v (%s), quería %v", c.c, ok, reason, c.want)
		}
	}
}

func TestHashBody(t *testing.T) {
	if got := HashBody([]byte("abc")); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Error(got)
	}
}

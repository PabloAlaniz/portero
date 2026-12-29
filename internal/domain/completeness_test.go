package domain

import (
	"testing"
	"time"
)

func TestDetailLevel(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	day := 24 * time.Hour
	cases := []struct {
		name               string
		policy             DetailPolicy
		detailAt, modified *time.Time
		want               DetailLevel
	}{
		{"sin ficha", DefaultDetailPolicy, nil, ago(day), DetailCard},
		{"ficha reciente", DefaultDetailPolicy, ago(day), nil, DetailFresh},
		{"ficha posterior al cambio", DefaultDetailPolicy, ago(day), ago(2 * day), DetailFresh},
		{"aviso modificado después", DefaultDetailPolicy, ago(2 * day), ago(day), DetailStale},
		{"ficha vieja sin fecha de cambio", DefaultDetailPolicy, ago(31 * day), nil, DetailStale},
		{"justo en el límite", DefaultDetailPolicy, ago(30 * day), nil, DetailFresh},
		{"sin vencimiento por tiempo", DetailPolicy{}, ago(400 * day), nil, DetailFresh},
		{"sin vencimiento, pero modificado", DetailPolicy{}, ago(400 * day), ago(day), DetailStale},
	}
	for _, c := range cases {
		if got := c.policy.Level(c.detailAt, c.modified, now); got != c.want {
			t.Errorf("%s: nivel %q, se esperaba %q", c.name, got, c.want)
		}
	}
}

func TestKeepDetail(t *testing.T) {
	views, days, rooms, baths := 120, 9, 2, 1
	published := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	prev := Listing{
		ID: "1", Source: "zonaprop", Title: "Viejo", Description: "Descripción de la ficha",
		Prices:   []Price{{Amount: 100, Currency: "USD", Operation: OperationRent}},
		Features: Features{Rooms: &rooms, Bathrooms: &baths, Extra: map[string]string{"orientacion": "norte"}},
		Photos:   []string{"a", "b", "c"}, Amenities: []string{"pileta"},
		PublishedAt: &published, DaysOnline: &days, Views: &views, DetailLoaded: true,
	}
	card := Listing{
		ID: "1", Source: "zonaprop", Title: "Nuevo",
		Prices:   []Price{{Amount: 90, Currency: "USD", Operation: OperationRent}},
		Features: Features{Rooms: &rooms}, Photos: []string{"a"},
	}
	got := card.KeepDetail(prev)
	if got.Title != "Nuevo" || got.Prices[0].Amount != 90 {
		t.Errorf("la tarjeta tiene que mandar en título y precio: %q %v", got.Title, got.Prices)
	}
	if got.Description != prev.Description || len(got.Photos) != 3 || len(got.Amenities) != 1 {
		t.Errorf("se perdió lo de la ficha: %q, %d fotos, %v", got.Description, len(got.Photos), got.Amenities)
	}
	if got.Features.Bathrooms == nil || got.Features.Extra["orientacion"] != "norte" {
		t.Errorf("se perdieron características de la ficha: %+v", got.Features)
	}
	if got.Views == nil || got.DaysOnline == nil || got.PublishedAt == nil || !got.DetailLoaded {
		t.Errorf("se perdieron vistas, días, publicación o la marca de ficha: %+v", got)
	}
	if card.KeepDetail(Listing{Description: "x"}).Description != "" {
		t.Error("sin ficha guardada no hay nada que conservar")
	}
	fresh := card
	fresh.DetailLoaded = true
	if fresh.KeepDetail(prev).Description != "" {
		t.Error("una ficha recién leída reemplaza a la guardada")
	}
}

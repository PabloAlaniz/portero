package domain

import (
	"testing"
	"time"
)

func TestFreshnessAt(t *testing.T) {
	now := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		ago  time.Duration
		want Freshness
	}{
		{time.Hour, FreshnessFresh},
		{47 * time.Hour, FreshnessFresh},
		{3 * 24 * time.Hour, FreshnessAging},
		{20 * 24 * time.Hour, FreshnessStale},
	}
	for _, c := range cases {
		if got := FreshnessAt(now.Add(-c.ago), now); got != c.want {
			t.Errorf("%v: %s, quería %s", c.ago, got, c.want)
		}
	}
}

func TestSlugifyZoneNames(t *testing.T) {
	cases := map[string]string{
		"Villa Crespo":         "villa-crespo",
		"Núñez":                "nunez",
		"  Palermo Hollywood ": "palermo-hollywood",
		"San Isidro (Pdo.)":    "san-isidro-pdo",
		"":                     "",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("%q: %q, quería %q", in, got, want)
		}
	}
}

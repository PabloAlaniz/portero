package domain

import "testing"

func TestCitySlug(t *testing.T) {
	for in, want := range map[string]string{
		"Capital Federal": "caba",
		"Tigre":           "tigre",
		"San Isidro":      "san-isidro",
		"Vicente López":   "vicente-lopez",
	} {
		if got := CitySlug(in); got != want {
			t.Errorf("CitySlug(%q) = %q, want %q", in, got, want)
		}
	}
	if CityLabel("Capital Federal") != "CABA" || CityLabel("Tigre") != "Tigre" {
		t.Error("CityLabel")
	}
}

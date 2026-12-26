package geo

import (
	"strings"
	"testing"
)

// These tests use the data that is inside the program: the borders of the countries and the cities, as they are made by
// cmd/geogen. The positions are well-known places, and the countries are what anybody would say they are in.
func TestTheDataInsideTheProgramKnowsTheWorld(t *testing.T) {
	l, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		lat, lon float64
		country  string
	}{
		{"Copenhagen", 55.6761, 12.5683, "DK"},
		{"Aarhus", 56.1629, 10.2039, "DK"},
		{"Skagen", 57.7209, 10.5839, "DK"},
		{"a harbour in Copenhagen", 55.69, 12.62, "DK"},
		{"Paris", 48.8566, 2.3522, "FR"},
		{"Nice", 43.7102, 7.2620, "FR"},
		{"Oslo", 59.9139, 10.7522, "NO"},
		{"Berlin", 52.5200, 13.4050, "DE"},
		{"Flensburg", 54.7937, 9.4469, "DE"},
		{"Malmo", 55.6050, 13.0038, "SE"},
		{"Rome", 41.9028, 12.4964, "IT"},
		{"Reykjavik", 64.1466, -21.9426, "IS"},
		{"New York", 40.7128, -74.0060, "US"},
		{"Tokyo", 35.6762, 139.6503, "JP"},
		{"Sydney", -33.8688, 151.2093, "AU"},
		{"Buenos Aires", -34.6037, -58.3816, "AR"},
		{"Cape Town", -33.9249, 18.4241, "ZA"},
		{"Maseru, which is inside South Africa", -29.3100, 27.4800, "LS"},
		{"Nuuk", 64.1814, -51.6941, "GL"},
		{"Singapore", 1.3521, 103.8198, "SG"},
		{"Hong Kong", 22.3193, 114.1694, "HK"},
		{"Honolulu", 21.3069, -157.8583, "US"},
		{"Auckland", -36.8485, 174.7633, "NZ"},
	} {
		if got := l.Find(tc.lat, tc.lon); got.Country != tc.country {
			t.Errorf("%s: %+v, want the country %s", tc.name, got, tc.country)
		}
	}
}

func TestTheCityIsTheBigCityAround(t *testing.T) {
	l, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		lat, lon float64
		city     string
	}{
		{"Paris", 48.8566, 2.3522, "Paris"},
		{"a suburb of Paris", 48.9, 2.45, "Paris"},
		{"Berlin", 52.5200, 13.4050, "Berlin"},
		{"Copenhagen", 55.6761, 12.5683, "Copenhagen"},
		{"Aarhus, which GeoNames spells in Danish", 56.1629, 10.2039, "Århus"},
	} {
		if got := l.Find(tc.lat, tc.lon); got.City != tc.city {
			t.Errorf("%s: %+v, want the city %s", tc.name, got, tc.city)
		}
	}
	// In the sea far from every coast there is nothing.
	if got := l.Find(56, 3); got != (Place{}) {
		t.Errorf("the North Sea: %+v", got)
	}
}

func TestTheDataIsComplete(t *testing.T) {
	l, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	if n := len(l.Countries()); n < 230 {
		t.Errorf("only %d countries", n)
	}
	if n := len(l.cities); n < 50000 {
		t.Errorf("only %d cities", n)
	}
	for code, name := range map[string]string{"DK": "Denmark", "FR": "France", "NO": "Norway"} {
		if got := l.Name(code); got != name {
			t.Errorf("the name of %s is %q, want %q", code, got, name)
		}
	}
	// The licences of the two data sets ask to be told about.
	for _, who := range []string{"Natural Earth", "GeoNames"} {
		if !strings.Contains(l.Source(), who) {
			t.Errorf("the source does not name %s: %q", who, l.Source())
		}
	}
}

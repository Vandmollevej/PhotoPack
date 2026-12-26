package geo

import (
	"math"
	"testing"
)

func searchWorld() *Lookup {
	return New(Data{Cities: []City{
		city("DK", "Århus", 10.21, 56.16, 270000),
		city("DK", "København", 12.57, 55.68, 1300000),
		city("DK", "Skagen", 10.59, 57.72, 8000),
		city("FR", "Paris", 2.35, 48.85, 2100000),
		city("US", "Paris", -95.55, 33.66, 25000),
		city("FR", "Parisot", 1.9, 44.1, 6000),
		city("DE", "Düsseldorf", 6.77, 51.22, 620000),
		city("DE", "Frankfurt am Main", 8.68, 50.11, 760000),
	}})
}

func names(ms []CityMatch) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.Country+":"+m.Name)
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestACityIsFoundByItsNameWhateverTheMarksOnTheLetters(t *testing.T) {
	l := searchWorld()
	for q, want := range map[string][]string{
		"århus":        {"DK:Århus"},
		"Aarhus":       {"DK:Århus"},
		"arhus":        {"DK:Århus"},
		"AARHUS ":      {"DK:Århus"},
		"københavn":    {"DK:København"},
		"kobenhavn":    {"DK:København"},
		"koebenhavn":   {"DK:København"},
		"dusseldorf":   {"DE:Düsseldorf"},
		"duesseldorf":  {"DE:Düsseldorf"},
		"skag":         {"DK:Skagen"},
		"frankfurt  a": {"DE:Frankfurt am Main"},
		"main":         {"DE:Frankfurt am Main"}, // a part of the name, not its beginning
		"nowhere":      nil,
	} {
		if got := names(l.SearchCities(q, 20)); !equal(got, want) {
			t.Errorf("%q: %v, want %v", q, got, want)
		}
	}
}

func TestTheBeginningOfANameComesFirstAndThenTheBiggestCity(t *testing.T) {
	l := searchWorld()
	if got, want := names(l.SearchCities("paris", 20)), []string{"FR:Paris", "US:Paris", "FR:Parisot"}; !equal(got, want) {
		t.Errorf("paris: %v, want %v", got, want)
	}
	// A name that has the text in the middle comes after the names that start with it, however big it is.
	l = New(Data{Cities: []City{city("AA", "Big Parisburg", 1, 1, 9000000), city("AA", "Parisville", 2, 2, 1000)}})
	if got, want := names(l.SearchCities("paris", 20)), []string{"AA:Parisville", "AA:Big Parisburg"}; !equal(got, want) {
		t.Errorf("order: %v, want %v", got, want)
	}
	if got := l.SearchCities("paris", 1); len(got) != 1 || got[0].Name != "Parisville" {
		t.Errorf("limit: %+v", got)
	}
}

func TestAShortTextFindsNothingAndAFoundCityHasItsPosition(t *testing.T) {
	l := searchWorld()
	for _, q := range []string{"", " ", "a", "   a   "} {
		if got := l.SearchCities(q, 20); got != nil {
			t.Errorf("%q found %v", q, got)
		}
	}
	got := l.SearchCities("skagen", 0)
	if len(got) != 1 || math.Abs(got[0].Latitude-57.72) > 1e-6 || math.Abs(got[0].Longitude-10.59) > 1e-6 || got[0].Population != 8000 || got[0].Country != "DK" {
		t.Fatalf("%+v", got)
	}
}

func TestTheRealDataFindsTheCitiesOfTheWorld(t *testing.T) {
	l, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	if got := l.SearchCities("paris", 5); len(got) == 0 || got[0].Country != "FR" || got[0].Name != "Paris" {
		t.Errorf("paris: %+v", got)
	}
	for _, q := range []string{"skagen", "aarhus", "arhus"} {
		found := false
		for _, m := range l.SearchCities(q, 20) {
			if m.Country == "DK" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s is not found in Denmark", q)
		}
	}
	// A city found by name is in the country that the borders say it is in.
	for _, m := range l.SearchCities("copenhagen", 5) {
		if m.Country == "DK" {
			if got := l.Find(m.Latitude, m.Longitude); got.Country != "DK" {
				t.Errorf("%+v is in %+v", m, got)
			}
		}
	}
}

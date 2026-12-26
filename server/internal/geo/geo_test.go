package geo

import (
	"bytes"
	"compress/gzip"
	"io"
	"reflect"
	"testing"
)

// square is a ring that goes round the corners of a box, in degrees.
func square(lon0, lat0, lon1, lat1 float64) []Point {
	p := func(lon, lat float64) Point { return toPoint(lat, lon) }
	return []Point{p(lon0, lat0), p(lon1, lat0), p(lon1, lat1), p(lon0, lat1)}
}

func city(country, name string, lon, lat float64, population uint32) City {
	p := toPoint(lat, lon)
	return City{Country: country, Name: name, Lon: p.Lon, Lat: p.Lat, Population: population}
}

// A made-up world: AA has a hole with an enclave BB in it, and CC lies east of AA.
func smallWorld() Data {
	return Data{
		Source: "made up for a test",
		Countries: []Country{
			{Code: "AA", Name: "Aland", Rings: [][]Point{square(10, 50, 20, 60), square(14, 54, 16, 56)}}, // the second ring is the hole
			{Code: "BB", Name: "Bland", Rings: [][]Point{square(14, 54, 16, 56)}},
			{Code: "CC", Name: "Cland", Rings: [][]Point{square(20, 50, 30, 60)}},
		},
		Cities: []City{
			city("AA", "Bigtown", 15, 52, 500000),
			city("AA", "Smalltown", 15.05, 52, 6000),
			city("AA", "Farville", 19, 59, 9000),
			city("CC", "Borderburg", 20.05, 52, 100000),
			city("AA", "Portville", 9.7, 57, 20000),
		},
	}
}

func TestAPositionIsInTheCountryWhoseBorderHasItInside(t *testing.T) {
	l := New(smallWorld())
	for name, tc := range map[string]struct {
		lat, lon float64
		want     Place
	}{
		"inside AA":                                    {55, 12, Place{Country: "AA"}},
		"in the hole of AA, which is BB":               {55, 15, Place{Country: "BB"}},
		"inside CC":                                    {55, 25, Place{Country: "CC"}},
		"the biggest city is taken, not the nearest":   {52.001, 15.04, Place{Country: "AA", City: "Bigtown"}},
		"a village far from the big city":              {59.01, 19.01, Place{Country: "AA", City: "Farville"}},
		"a city on the other side of the border":       {52, 19.98, Place{Country: "AA"}},
		"on the other side, the city is the other one": {52, 20.02, Place{Country: "CC", City: "Borderburg"}},
		"just off the coast, in a harbour":             {55, 9.99, Place{Country: "AA"}},
		"some kilometres off the coast":                {55, 9.9, Place{Country: "AA"}},
		"at sea, near a city on the coast":             {57, 9.75, Place{Country: "AA", City: "Portville"}},
		"far out at sea":                               {55, 5, Place{}},
		"nowhere":                                      {0, 0, Place{}},
		"the pole":                                     {90, 0, Place{}},
		"beyond the poles":                             {91, 0, Place{}},
		"beyond the date line":                         {0, 181, Place{}},
	} {
		if got := l.Find(tc.lat, tc.lon); got != tc.want {
			t.Errorf("%s (%v, %v): %+v, want %+v", name, tc.lat, tc.lon, got, tc.want)
		}
	}
}

func TestNotANumberIsNowhere(t *testing.T) {
	l := New(smallWorld())
	nan := 0.0
	nan /= nan
	if got := l.Find(nan, 12); got != (Place{}) {
		t.Fatalf("%+v", got)
	}
	if got := l.Find(55, nan); got != (Place{}) {
		t.Fatalf("%+v", got)
	}
}

func TestCountriesAreListedByName(t *testing.T) {
	l := New(smallWorld())
	got := l.Countries()
	want := []Named{{"AA", "Aland"}, {"BB", "Bland"}, {"CC", "Cland"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	if l.Name("bb") != "Bland" || l.Name("ZZ") != "" {
		t.Fatalf("names: %q %q", l.Name("bb"), l.Name("ZZ"))
	}
	if l.Source() != "made up for a test" {
		t.Fatalf("source: %q", l.Source())
	}
}

func TestTheDataIsWrittenAndReadBackAsItWas(t *testing.T) {
	d := smallWorld()
	file, err := Encode(d)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d, back) {
		t.Fatalf("what was read is not what was written:\n%+v\n%+v", d, back)
	}
}

func TestDataThatCannotBeWrittenIsRefused(t *testing.T) {
	if _, err := Encode(Data{Countries: []Country{{Code: "A", Name: "x"}}}); err == nil {
		t.Error("a country without a two-letter code was written")
	}
	if _, err := Encode(Data{Cities: []City{{Country: "ABC", Name: "x"}}}); err == nil {
		t.Error("a city without a two-letter country was written")
	}
}

func gunzip(t *testing.T, file []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// Damaged data is an error and never a crash or a huge allocation: a program that reads it starts the server.
func TestDamagedDataIsAnErrorAndNeverACrash(t *testing.T) {
	file, err := Encode(smallWorld())
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"empty":       nil,
		"not gzip":    []byte("hello"),
		"wrong magic": gzipBytes(t, []byte("NOTGEO and then something")),
		"only magic":  gzipBytes(t, []byte(magic)),
	} {
		if _, err := Decode(data); err == nil {
			t.Errorf("%s was read", name)
		}
	}
	raw := gunzip(t, file)
	for n := 0; n < len(raw); n++ { // cut off at every length: never read as whole
		if _, err := Decode(gzipBytes(t, raw[:n])); err == nil {
			t.Errorf("data cut off after %d of %d bytes was read", n, len(raw))
		}
	}
	for i := len(magic); i < len(raw); i++ { // and with every byte spoiled: an answer, whatever it is
		for _, b := range []byte{0x00, 0x7F, 0xFF} {
			spoiled := append([]byte(nil), raw...)
			spoiled[i] = b
			Decode(gzipBytes(t, spoiled))
		}
	}
}

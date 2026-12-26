// Command geogen makes the data file of package geo (internal/geo/world.bin.gz) from two public data sets:
//
//   - Natural Earth, "Admin 0 - Countries", scale 1:10m, as GeoJSON (naturalearthdata.com, public domain)
//   - GeoNames, the cities with 5000 or more inhabitants, cities5000.txt (geonames.org, Creative Commons Attribution 4.0)
//
// It simplifies the borders to about 500 metres, so that the file stays small, and checks the result. It is run by hand
// when the data changes, and never when the server is built: the file it makes is part of the repository, and the
// two data sets are not.
//
//	go run ./cmd/geogen -countries ne_10m_admin_0_countries.geojson -cities cities5000.txt -out internal/geo/world.bin.gz
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/Vandmollevej/PhotoPack/server/internal/geo"
)

const source = "Country borders: Natural Earth (naturalearthdata.com, public domain), simplified. " +
	"Cities: GeoNames (geonames.org), cities with 5000 or more inhabitants, licensed under Creative Commons Attribution 4.0."

// noCode are the areas that Natural Earth gives no ISO code, with the code of the country they are put in.
var noCode = map[string]string{
	"CYN": "CY", // Northern Cyprus
	"SOL": "SO", // Somaliland
}

func main() {
	countriesPath := flag.String("countries", "", "Natural Earth ne_10m_admin_0_countries.geojson")
	citiesPath := flag.String("cities", "", "GeoNames cities5000.txt")
	outPath := flag.String("out", "", "the data file to write")
	tolerance := flag.Float64("tolerance", 0.005, "how far, in degrees, a simplified border may be from the real one")
	flag.Parse()
	if *countriesPath == "" || *citiesPath == "" || *outPath == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*countriesPath, *citiesPath, *outPath, *tolerance); err != nil {
		fmt.Fprintln(os.Stderr, "geogen:", err)
		os.Exit(1)
	}
}

func run(countriesPath, citiesPath, outPath string, tolerance float64) error {
	countries, err := readCountries(countriesPath, tolerance)
	if err != nil {
		return err
	}
	cities, err := readCities(citiesPath)
	if err != nil {
		return err
	}
	if len(countries) < 200 || len(cities) < 50000 {
		return fmt.Errorf("that is too little: %d countries and %d cities", len(countries), len(cities))
	}
	file, err := geo.Encode(geo.Data{Source: source, Countries: countries, Cities: cities})
	if err != nil {
		return err
	}
	// What was made must be what is read.
	back, err := geo.Decode(file)
	if err != nil || len(back.Countries) != len(countries) || len(back.Cities) != len(cities) {
		return fmt.Errorf("the file that was made cannot be read back: %v", err)
	}
	if err := os.WriteFile(outPath, file, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "wrote %s: %d bytes, %d countries, %d cities\n", outPath, len(file), len(countries), len(cities))
	return nil
}

type collection struct {
	Features []struct {
		Properties map[string]any `json:"properties"`
		Geometry   *struct {
			Type        string          `json:"type"`
			Coordinates json.RawMessage `json:"coordinates"`
		} `json:"geometry"`
	} `json:"features"`
}

type pt struct{ x, y float64 }

func readCountries(path string, tolerance float64) ([]geo.Country, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var c collection
	if err := json.NewDecoder(bufio.NewReader(f)).Decode(&c); err != nil {
		return nil, fmt.Errorf("%s is not GeoJSON: %w", path, err)
	}

	byCode := map[string]*geo.Country{}
	var dropped []string
	before, after := 0, 0
	for _, ft := range c.Features {
		name := text(ft.Properties, "NAME_EN", "NAME", "ADMIN")
		code := countryCode(ft.Properties)
		if code == "" || ft.Geometry == nil {
			dropped = append(dropped, fmt.Sprintf("%s (%s)", name, text(ft.Properties, "ADM0_A3")))
			continue
		}
		polygons, err := polygons(ft.Geometry.Type, ft.Geometry.Coordinates)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		country := byCode[code]
		if country == nil {
			country = &geo.Country{Code: code, Name: name}
			byCode[code] = country
		}
		for _, polygon := range polygons {
			for _, ring := range polygon {
				before += len(ring)
				if simple := simplify(ring, tolerance); simple != nil {
					after += len(simple)
					country.Rings = append(country.Rings, simple)
				}
			}
		}
	}
	out := make([]geo.Country, 0, len(byCode))
	for _, c := range byCode {
		if len(c.Rings) > 0 {
			out = append(out, *c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	fmt.Fprintf(os.Stderr, "countries: %d, border points %d -> %d\n", len(out), before, after)
	if len(dropped) > 0 {
		fmt.Fprintf(os.Stderr, "left out, for want of an ISO code: %s\n", strings.Join(dropped, "; "))
	}
	return out, nil
}

// text is the first of the properties that is a text that is not empty.
func text(props map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := props[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// countryCode is the ISO 3166-1 alpha-2 code of a feature, or "" when it has none.
func countryCode(props map[string]any) string {
	for _, k := range []string{"ISO_A2_EH", "ISO_A2", "WB_A2"} {
		if s := text(props, k); len(s) == 2 && s == strings.ToUpper(s) && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z' {
			return s
		}
	}
	return noCode[text(props, "ADM0_A3")]
}

// polygons reads the coordinates of a GeoJSON Polygon or MultiPolygon into polygons of rings of points.
func polygons(kind string, raw json.RawMessage) ([][][]pt, error) {
	convert := func(rings [][][]float64) [][]pt {
		out := make([][]pt, 0, len(rings))
		for _, ring := range rings {
			r := make([]pt, 0, len(ring))
			for _, p := range ring {
				if len(p) >= 2 {
					r = append(r, pt{p[0], p[1]})
				}
			}
			out = append(out, r)
		}
		return out
	}
	switch kind {
	case "Polygon":
		var rings [][][]float64
		if err := json.Unmarshal(raw, &rings); err != nil {
			return nil, err
		}
		return [][][]pt{convert(rings)}, nil
	case "MultiPolygon":
		var many [][][][]float64
		if err := json.Unmarshal(raw, &many); err != nil {
			return nil, err
		}
		out := make([][][]pt, 0, len(many))
		for _, rings := range many {
			out = append(out, convert(rings))
		}
		return out, nil
	}
	return nil, fmt.Errorf("a border that is a %s", kind)
}

// simplify makes a ring of fewer points that is nowhere further from the real one than the tolerance (Douglas and
// Peucker), as whole numbers. A small ring gets a smaller tolerance, so that a tiny country is still there. It returns
// nil for a ring that is smaller than 50 metres.
func simplify(ring []pt, tolerance float64) []geo.Point {
	if len(ring) < 4 {
		return nil
	}
	minX, maxX, minY, maxY := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for _, p := range ring {
		minX, maxX = math.Min(minX, p.x), math.Max(maxX, p.x)
		minY, maxY = math.Min(minY, p.y), math.Max(maxY, p.y)
	}
	size := math.Max(maxX-minX, maxY-minY)
	if size < 0.0005 {
		return nil
	}
	tolerance = math.Min(tolerance, size*0.01)

	n := len(ring)
	keep := make([]bool, n)
	keep[0], keep[n-1] = true, true
	type span struct{ a, b int }
	stack := []span{{0, n - 1}}
	for len(stack) > 0 {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		far, at := 0.0, -1
		for i := s.a + 1; i < s.b; i++ {
			if d := distance(ring[i], ring[s.a], ring[s.b]); d > far {
				far, at = d, i
			}
		}
		if at >= 0 && far > tolerance {
			keep[at] = true
			stack = append(stack, span{s.a, at}, span{at, s.b})
		}
	}
	var out []geo.Point
	for i, k := range keep {
		if !k {
			continue
		}
		p := geo.Point{Lon: int32(math.Round(ring[i].x * geo.Unit)), Lat: int32(math.Round(ring[i].y * geo.Unit))}
		if len(out) == 0 || out[len(out)-1] != p {
			out = append(out, p)
		}
	}
	if len(out) > 1 && out[0] == out[len(out)-1] { // the ring closes by itself
		out = out[:len(out)-1]
	}
	if len(out) < 3 {
		return nil
	}
	return out
}

// distance is how far p is from the line segment from a to b.
func distance(p, a, b pt) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	length2 := dx*dx + dy*dy
	if length2 == 0 {
		return math.Hypot(p.x-a.x, p.y-a.y)
	}
	t := math.Max(0, math.Min(1, ((p.x-a.x)*dx+(p.y-a.y)*dy)/length2))
	return math.Hypot(p.x-(a.x+t*dx), p.y-(a.y+t*dy))
}

func readCities(path string) ([]geo.City, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []geo.City
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<22)
	for sc.Scan() {
		fields := strings.Split(sc.Text(), "\t")
		if len(fields) < 15 { // the columns of GeoNames: the name is the second, the position the fifth and sixth, the country the ninth, the population the fifteenth
			continue
		}
		lat, errLat := strconv.ParseFloat(fields[4], 64)
		lon, errLon := strconv.ParseFloat(fields[5], 64)
		pop, errPop := strconv.ParseUint(fields[14], 10, 32)
		name, code := strings.TrimSpace(fields[1]), fields[8]
		if errLat != nil || errLon != nil || errPop != nil || name == "" || len(code) != 2 || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
			continue
		}
		out = append(out, geo.City{
			Country: code, Name: name,
			Lon: int32(math.Round(lon * geo.Unit)), Lat: int32(math.Round(lat * geo.Unit)), Population: uint32(pop),
		})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Country != b.Country {
			return a.Country < b.Country
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Lat != b.Lat {
			return a.Lat < b.Lat
		}
		return a.Lon < b.Lon
	})
	return out, nil
}

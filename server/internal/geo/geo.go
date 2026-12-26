// Package geo tells which country and which city a position on the earth is in, without asking anyone: the borders of the
// countries and the list of cities are inside the program (see format.go and docs/OPEN-DECISIONS.md). A position never
// leaves the NAS.
package geo

import (
	_ "embed" // the data file is part of the program
	"math"
	"sort"
	"strings"
	"sync"
)

// Version says which data and which rules made a place. It goes up whenever either changes, so that the places of all
// photos are made again from their positions (which takes seconds, and reads no file).
const Version = 1

//go:embed world.bin.gz
var worldFile []byte

// Place is what the lookup says about a position.
type Place struct {
	// Country is the ISO 3166-1 alpha-2 code in upper case, or empty when the position is in no country (at sea, far
	// from any coast).
	Country string
	// City is the name of the city the position belongs to, or empty when there is none near.
	City string
}

// Named is a country with its name, as the apps list countries.
type Named struct {
	Code string
	Name string
}

const (
	borderCell = Unit     // the grid of the borders is made of cells of one degree
	cityCell   = Unit / 2 // and the grid of the cities of cells of half a degree

	// cityRadiusKm is how far from a position a city may be to be its city. Among the cities within that distance the
	// largest one is taken: a photo from a suburb is from the big city next to it, and a photo from a fishing village is
	// from that village only when there is no bigger city around it.
	cityRadiusKm = 20.0

	kmPerDegree = 111.195
)

// nearKm are the distances at which a position that is in no country (a boat in a harbour, a beach on a coast that the
// borders do not quite follow) is looked for again, in eight directions each.
var nearKm = []float64{1, 3, 8}

type ring struct {
	pts                            []Point
	minLon, maxLon, minLat, maxLat int32
}

type ringRef struct{ country, ring int32 }

// Lookup finds the country and the city of a position. It can be used from many goroutines at once.
type Lookup struct {
	source    string
	countries []Country
	rings     [][]ring // by country
	grid      map[int64][]ringRef
	names     map[string]string
	cities    []City
	cityGrid  map[int64][]int32
	folded    [][2]string // the names of the cities as they are searched for (see search.go)
}

func floorDiv(a, b int32) int32 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// cellKey is the key of the grid cell with the given numbers. Any two cells get two keys.
func cellKey(cx, cy int32) int64 { return int64(cy)<<32 | int64(uint32(cx)) }

func toPoint(lat, lon float64) Point {
	return Point{Lon: int32(math.Round(lon * Unit)), Lat: int32(math.Round(lat * Unit))}
}

// New makes a lookup from data.
func New(d Data) *Lookup {
	l := &Lookup{
		source: d.Source, countries: d.Countries, rings: make([][]ring, len(d.Countries)),
		grid: map[int64][]ringRef{}, names: map[string]string{}, cities: d.Cities, cityGrid: map[int64][]int32{},
	}
	for ci, c := range d.Countries {
		l.names[c.Code] = c.Name
		for _, pts := range c.Rings {
			if len(pts) < 3 {
				continue
			}
			r := ring{pts: pts, minLon: math.MaxInt32, minLat: math.MaxInt32, maxLon: math.MinInt32, maxLat: math.MinInt32}
			for _, p := range pts {
				r.minLon, r.maxLon = min(r.minLon, p.Lon), max(r.maxLon, p.Lon)
				r.minLat, r.maxLat = min(r.minLat, p.Lat), max(r.maxLat, p.Lat)
			}
			l.rings[ci] = append(l.rings[ci], r)
			ref := ringRef{country: int32(ci), ring: int32(len(l.rings[ci]) - 1)}
			for cy := floorDiv(r.minLat, borderCell); cy <= floorDiv(r.maxLat, borderCell); cy++ {
				for cx := floorDiv(r.minLon, borderCell); cx <= floorDiv(r.maxLon, borderCell); cx++ {
					l.grid[cellKey(cx, cy)] = append(l.grid[cellKey(cx, cy)], ref)
				}
			}
		}
	}
	for i, c := range d.Cities {
		k := cellKey(floorDiv(c.Lon, cityCell), floorDiv(c.Lat, cityCell))
		l.cityGrid[k] = append(l.cityGrid[k], int32(i))
	}
	l.indexNames()
	return l
}

// contains tells whether the point is inside the ring (the even-odd rule: a line from the point to the east crosses the
// ring an odd number of times).
func (r *ring) contains(p Point) bool {
	if p.Lon < r.minLon || p.Lon > r.maxLon || p.Lat < r.minLat || p.Lat > r.maxLat {
		return false
	}
	x, y := int64(p.Lon), int64(p.Lat)
	inside := false
	j := len(r.pts) - 1
	for i := range r.pts {
		xi, yi := int64(r.pts[i].Lon), int64(r.pts[i].Lat)
		xj, yj := int64(r.pts[j].Lon), int64(r.pts[j].Lat)
		if (yi > y) != (yj > y) {
			// the point is to the west of the edge when x < xi + (y-yi)*(xj-xi)/(yj-yi), multiplied by (yj-yi)
			left := (x - xi) * (yj - yi)
			right := (y - yi) * (xj - xi)
			if (yj > yi) == (left < right) {
				inside = !inside
			}
		}
		j = i
	}
	return inside
}

type vote struct {
	country int32
	odd     bool
}

// countryAt finds the country whose border has the point inside it, or "". A country is a number of rings, outer borders
// and holes (Lesotho is a hole in South Africa), and the point is in it when it is inside an odd number of them.
func (l *Lookup) countryAt(p Point) string {
	refs := l.grid[cellKey(floorDiv(p.Lon, borderCell), floorDiv(p.Lat, borderCell))]
	votes := make([]vote, 0, 4)
	for _, ref := range refs {
		if !l.rings[ref.country][ref.ring].contains(p) {
			continue
		}
		found := false
		for i := range votes {
			if votes[i].country == ref.country {
				votes[i].odd = !votes[i].odd
				found = true
				break
			}
		}
		if !found {
			votes = append(votes, vote{country: ref.country, odd: true})
		}
	}
	for _, v := range votes {
		if v.odd {
			return l.countries[v.country].Code
		}
	}
	return ""
}

var directions = [8][2]float64{
	{1, 0}, {-1, 0}, {0, 1}, {0, -1},
	{math.Sqrt2 / 2, math.Sqrt2 / 2}, {math.Sqrt2 / 2, -math.Sqrt2 / 2}, {-math.Sqrt2 / 2, math.Sqrt2 / 2}, {-math.Sqrt2 / 2, -math.Sqrt2 / 2},
}

// countryNear looks for the country around a position that is in none: the borders are drawn with some distance to the
// real coast, so a boat in a harbour is just outside them.
func (l *Lookup) countryNear(lat, lon float64) string {
	cos := math.Max(math.Cos(lat*math.Pi/180), 0.01)
	for _, km := range nearKm {
		for _, d := range directions {
			la := lat + d[0]*km/kmPerDegree
			lo := lon + d[1]*km/(kmPerDegree*cos)
			if la < -90 || la > 90 {
				continue
			}
			if lo > 180 {
				lo -= 360
			} else if lo < -180 {
				lo += 360
			}
			if code := l.countryAt(toPoint(la, lo)); code != "" {
				return code
			}
		}
	}
	return ""
}

// cityNear finds the city of a position: the largest city within cityRadiusKm, in the given country when it is known.
func (l *Lookup) cityNear(lat, lon float64, country string) (City, bool) {
	cos := math.Max(math.Cos(lat*math.Pi/180), 0.05)
	dLat := cityRadiusKm / kmPerDegree
	dLon := cityRadiusKm / (kmPerDegree * cos)
	cx0, cx1 := floorDiv(int32(math.Floor((lon-dLon)*Unit)), cityCell), floorDiv(int32(math.Ceil((lon+dLon)*Unit)), cityCell)
	cy0, cy1 := floorDiv(int32(math.Floor((lat-dLat)*Unit)), cityCell), floorDiv(int32(math.Ceil((lat+dLat)*Unit)), cityCell)
	var best City
	found := false
	for cy := cy0; cy <= cy1; cy++ {
		for cx := cx0; cx <= cx1; cx++ {
			for _, i := range l.cityGrid[cellKey(cx, cy)] {
				c := l.cities[i]
				if country != "" && c.Country != country {
					continue
				}
				dx := (float64(c.Lon)/Unit - lon) * cos * kmPerDegree
				dy := (float64(c.Lat)/Unit - lat) * kmPerDegree
				if math.Hypot(dx, dy) > cityRadiusKm {
					continue
				}
				if !found || c.Population > best.Population || (c.Population == best.Population && c.Name < best.Name) {
					best, found = c, true
				}
			}
		}
	}
	return best, found
}

// Find says which country and which city a position is in. The latitude and the longitude are in degrees (north and east
// are positive). A position that does not exist gives an empty Place.
func (l *Lookup) Find(lat, lon float64) Place {
	if math.IsNaN(lat) || math.IsNaN(lon) || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return Place{}
	}
	code := l.countryAt(toPoint(lat, lon))
	if code == "" {
		code = l.countryNear(lat, lon)
	}
	var place Place
	if city, ok := l.cityNear(lat, lon, code); ok {
		place.City = city.Name
		if code == "" { // at sea, near a city: the country of the city
			code = city.Country
		}
	}
	place.Country = code
	return place
}

// Name is the name of the country with the code, or "" when there is no such country.
func (l *Lookup) Name(code string) string { return l.names[strings.ToUpper(code)] }

// Countries lists the countries by name, as a person picks one.
func (l *Lookup) Countries() []Named {
	out := make([]Named, 0, len(l.countries))
	for _, c := range l.countries {
		out = append(out, Named{Code: c.Code, Name: c.Name})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].Code < out[j].Code
	})
	return out
}

// Source says where the data comes from, as the licences of the data sets ask it to be said.
func (l *Lookup) Source() string { return l.source }

// Load makes a lookup from the data that is inside the program.
func Load() (*Lookup, error) {
	d, err := Decode(worldFile)
	if err != nil {
		return nil, err
	}
	return New(d), nil
}

var (
	defaultOnce   sync.Once
	defaultLookup *Lookup
	defaultErr    error
)

// Default is the lookup of the data inside the program. It is made the first time it is asked for, and then kept.
func Default() (*Lookup, error) {
	defaultOnce.Do(func() { defaultLookup, defaultErr = Load() })
	return defaultLookup, defaultErr
}

package geo

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// CityMatch is a city that was found by its name.
type CityMatch struct {
	Name       string
	Country    string // the code of the country
	Latitude   float64
	Longitude  float64
	Population uint32
}

// letters that are written with others, or without their marks, when a name is typed on a keyboard that has not got them
var plain = map[rune]string{
	'à': "a", 'á': "a", 'â': "a", 'ã': "a", 'ä': "a", 'å': "a", 'ā': "a", 'ă': "a", 'ą': "a",
	'ç': "c", 'ć': "c", 'ĉ': "c", 'ċ': "c", 'č': "c", 'ď': "d", 'đ': "d", 'ð': "d",
	'è': "e", 'é': "e", 'ê': "e", 'ë': "e", 'ē': "e", 'ĕ': "e", 'ė': "e", 'ę': "e", 'ě': "e",
	'ĝ': "g", 'ğ': "g", 'ġ': "g", 'ģ': "g", 'ĥ': "h", 'ħ': "h",
	'ì': "i", 'í': "i", 'î': "i", 'ï': "i", 'ĩ': "i", 'ī': "i", 'ĭ': "i", 'į': "i", 'ı': "i", 'ĵ': "j", 'ķ': "k",
	'ĺ': "l", 'ļ': "l", 'ľ': "l", 'ŀ': "l", 'ł': "l",
	'ñ': "n", 'ń': "n", 'ņ': "n", 'ň': "n", 'ŉ': "n",
	'ò': "o", 'ó': "o", 'ô': "o", 'õ': "o", 'ö': "o", 'ø': "o", 'ō': "o", 'ŏ': "o", 'ő': "o",
	'ŕ': "r", 'ŗ': "r", 'ř': "r", 'ś': "s", 'ŝ': "s", 'ş': "s", 'š': "s", 'ţ': "t", 'ť': "t", 'ŧ': "t",
	'ù': "u", 'ú': "u", 'û': "u", 'ü': "u", 'ũ': "u", 'ū': "u", 'ŭ': "u", 'ů': "u", 'ű': "u", 'ų': "u",
	'ŵ': "w", 'ý': "y", 'ÿ': "y", 'ŷ': "y", 'ź': "z", 'ż': "z", 'ž': "z",
	'æ': "ae", 'œ': "oe", 'ß': "ss", 'þ': "th",
}

// spelled are the letters that the Nordic and German languages write with two, which is how they are typed without them.
var spelled = map[rune]string{'å': "aa", 'ä': "ae", 'ö': "oe", 'ø': "oe", 'ü': "ue"}

// fold writes a name in lower case without marks on the letters; with spell the Nordic and German letters are spelled out
// (Århus is aarhus, København is koebenhavn) and without it they only lose their marks (arhus, kobenhavn).
func fold(s string, spell bool) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if spell {
			if t, ok := spelled[r]; ok {
				b.WriteString(t)
				continue
			}
		}
		if t, ok := plain[r]; ok {
			b.WriteString(t)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (l *Lookup) indexNames() {
	l.folded = make([][2]string, len(l.cities))
	for i, c := range l.cities {
		l.folded[i] = [2]string{fold(c.Name, false), fold(c.Name, true)}
	}
}

// SearchCities finds cities by the beginning of their name, or by a part of it, as it is typed: marks on letters do not
// matter (Aarhus finds Århus, and Kobenhavn finds København). The cities that start with the text come first, the biggest
// first, then the others. A text of less than two letters finds nothing.
func (l *Lookup) SearchCities(q string, limit int) []CityMatch {
	q = strings.Join(strings.Fields(q), " ")
	if utf8.RuneCountInString(q) < 2 {
		return nil
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	queries := [2]string{fold(q, false), fold(q, true)}
	type hit struct {
		at     int
		prefix bool
	}
	var hits []hit
	for i, names := range l.folded {
		found, prefix := false, false
		for _, name := range names {
			for _, query := range queries {
				if strings.HasPrefix(name, query) {
					found, prefix = true, true
				} else if strings.Contains(name, query) {
					found = true
				}
			}
		}
		if found {
			hits = append(hits, hit{i, prefix})
		}
	}
	sort.Slice(hits, func(a, b int) bool {
		x, y := hits[a], hits[b]
		if x.prefix != y.prefix {
			return x.prefix
		}
		cx, cy := l.cities[x.at], l.cities[y.at]
		if cx.Population != cy.Population {
			return cx.Population > cy.Population
		}
		if cx.Name != cy.Name {
			return cx.Name < cy.Name
		}
		return cx.Country < cy.Country
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]CityMatch, 0, len(hits))
	for _, h := range hits {
		c := l.cities[h.at]
		out = append(out, CityMatch{
			Name: c.Name, Country: c.Country, Population: c.Population,
			Latitude: float64(c.Lat) / Unit, Longitude: float64(c.Lon) / Unit,
		})
	}
	return out
}

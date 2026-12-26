package httpapi

import (
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/geo"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

func validCountry(s string) bool {
	if len(s) != 2 {
		return false
	}
	for _, c := range s {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

// placeFilter reads country, place and no_place from the query of a request into a photo query. It returns what is wrong
// with them, or "".
func placeFilter(q url.Values, query *store.Query) string {
	switch q.Get("no_place") {
	case "", "false":
	case "true":
		query.NoPlace = true
	default:
		return "no_place must be true or false"
	}
	if country := q.Get("country"); country != "" {
		if !validCountry(country) {
			return "country must be a two-letter code"
		}
		query.Country = strings.ToUpper(country)
	}
	if place := q.Get("place"); place != "" {
		if !validName(place) {
			return "place must be 1 to 100 characters without control characters"
		}
		if query.Country == "" {
			return "place needs a country"
		}
		query.Place = place
	}
	if query.NoPlace && query.Country != "" {
		return "no_place cannot be used with country"
	}
	return ""
}

type placeJSON struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type countryJSON struct {
	Code   string      `json:"code"`
	Name   string      `json:"name"`
	Count  int         `json:"count"`
	First  string      `json:"first"`
	Last   string      `json:"last"`
	Places []placeJSON `json:"places"`
}

type noPlaceJSON struct {
	Count int    `json:"count"`
	First string `json:"first"`
	Last  string `json:"last"`
}

type placesJSON struct {
	Countries []countryJSON `json:"countries"`
	NoPlace   *noPlaceJSON  `json:"no_place,omitempty"`
}

// places tells in which countries and places the photos of the user are, how many in each, and from when to when. It is
// what a view of the photos by place starts from (requirement R61). It counts only the photos in folders that the user
// may read, in a period if one is asked for.
func (s *Server) places(w http.ResponseWriter, r *http.Request, u access.User) {
	visible, err := s.visibleFolders(r, u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list folders")
		return
	}
	q := r.URL.Query()
	var ids []string
	if want := q.Get("folder_id"); want != "" {
		for _, f := range visible {
			if f.ID == want {
				ids = []string{want}
			}
		}
		if ids == nil {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
	} else {
		for _, f := range visible {
			ids = append(ids, f.ID)
		}
	}
	var from, to time.Time
	for name, dst := range map[string]*time.Time{"from": &from, "to": &to} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				writeError(w, http.StatusBadRequest, name+" must be an RFC 3339 time")
				return
			}
			*dst = t
		}
	}

	groups, err := s.deps.Store.PlaceGroups(r.Context(), ids, from, to)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not count the photos by place")
		return
	}
	lookup, _ := geo.Default() // without the data the countries are named by their codes

	stamp := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	out := placesJSON{Countries: []countryJSON{}}
	byCode := map[string]*countryJSON{}
	var none *noPlaceJSON
	var noneFirst, noneLast time.Time
	firstOf := map[string]time.Time{}
	lastOf := map[string]time.Time{}
	for _, g := range groups {
		if g.Country == "" {
			if none == nil {
				none = &noPlaceJSON{}
				noneFirst, noneLast = g.First, g.Last
			}
			none.Count += g.Count
			noneFirst, noneLast = earlier(noneFirst, g.First), later(noneLast, g.Last)
			continue
		}
		c := byCode[g.Country]
		if c == nil {
			name := g.Country
			if lookup != nil {
				if n := lookup.Name(g.Country); n != "" {
					name = n
				}
			}
			c = &countryJSON{Code: g.Country, Name: name, Places: []placeJSON{}}
			byCode[g.Country] = c
			firstOf[g.Country], lastOf[g.Country] = g.First, g.Last
		}
		c.Count += g.Count
		firstOf[g.Country], lastOf[g.Country] = earlier(firstOf[g.Country], g.First), later(lastOf[g.Country], g.Last)
		if g.Place != "" {
			c.Places = append(c.Places, placeJSON{Name: g.Place, Count: g.Count})
		}
	}
	for code, c := range byCode {
		c.First, c.Last = stamp(firstOf[code]), stamp(lastOf[code])
		sort.Slice(c.Places, func(i, j int) bool {
			if c.Places[i].Count != c.Places[j].Count {
				return c.Places[i].Count > c.Places[j].Count
			}
			return c.Places[i].Name < c.Places[j].Name
		})
		out.Countries = append(out.Countries, *c)
	}
	sort.Slice(out.Countries, func(i, j int) bool {
		a, b := strings.ToLower(out.Countries[i].Name), strings.ToLower(out.Countries[j].Name)
		if a != b {
			return a < b
		}
		return out.Countries[i].Code < out.Countries[j].Code
	})
	if none != nil {
		none.First, none.Last = stamp(noneFirst), stamp(noneLast)
		out.NoPlace = none
	}
	writeJSON(w, http.StatusOK, out)
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

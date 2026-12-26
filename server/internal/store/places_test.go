package store

import (
	"context"
	"strings"
	"testing"
)

func listIDs(ps []Photo) string {
	var out []string
	for _, p := range ps {
		out = append(out, p.ID)
	}
	return strings.Join(out, ",")
}

// A library of two folders: a, b and c have a position, and d has none.
func placesLibrary(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	s := open(t)
	for _, f := range []Folder{{ID: "f1", Name: "One", RootPath: "/x/one"}, {ID: "f2", Name: "Two", RootPath: "/x/two"}} {
		if err := s.AddFolder(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	a, b, c, d := photo("a", "f1", day(1), "photo"), photo("b", "f1", day(2), "photo"), photo("c", "f1", day(3), "photo"), photo("d", "f2", day(4), "photo")
	if err := s.ReplaceFolderPhotos(ctx, "f1", []Photo{a, b, c}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceFolderPhotos(ctx, "f2", []Photo{d}); err != nil {
		t.Fatal(err)
	}
	if err := s.SavePositions(ctx, []Photo{withPosition(a, 55.6, 12.5), withPosition(b, 56.1, 10.2), withPosition(c, 56, 3), d}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPlacesAreMadeFromPositionsAndSaved(t *testing.T) {
	ctx := context.Background()
	s := placesLibrary(t)

	todo, err := s.PositionsToLookUp(ctx, 1, 10)
	if err != nil || len(todo) != 3 {
		t.Fatalf("three positions have no place yet: %+v %v", todo, err)
	}
	if got, _ := s.PositionsToLookUp(ctx, 1, 2); len(got) != 2 {
		t.Fatalf("only as many as asked for: %+v", got)
	}
	// c is in no country: it is saved all the same, so it is not looked up again.
	found := []Located{{"a", "DK", "Copenhagen"}, {"b", "DK", ""}, {"c", "", ""}}
	if err := s.SavePlaces(ctx, 1, found); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.PositionsToLookUp(ctx, 1, 10); len(got) != 0 {
		t.Fatalf("nothing is left to look up: %+v", got)
	}
	if got, _ := s.PositionsToLookUp(ctx, 2, 10); len(got) != 3 {
		t.Fatalf("another version of the data looks everything up again: %+v", got)
	}
	if err := s.SavePlaces(ctx, 1, nil); err != nil {
		t.Fatalf("nothing to save is not an error: %v", err)
	}

	places, err := s.PlacesOf(ctx, []string{"a", "b", "c", "d", "nope"})
	if err != nil {
		t.Fatal(err)
	}
	if a := places["a"]; a.Country != "DK" || a.Place != "Copenhagen" || !a.HasPosition || a.Latitude != 55.6 || a.Longitude != 12.5 {
		t.Errorf("a: %+v", a)
	}
	if b := places["b"]; b.Country != "DK" || b.Place != "" || !b.HasPosition {
		t.Errorf("b: %+v", b)
	}
	if c := places["c"]; c.Country != "" || !c.HasPosition {
		t.Errorf("c is in no country but has a position: %+v", c)
	}
	if _, ok := places["d"]; ok {
		t.Errorf("d has no position and no place: %+v", places["d"])
	}
	if _, ok := places["nope"]; ok {
		t.Error("a photo that is not there has a place")
	}
}

func TestPhotosAreListedByPlace(t *testing.T) {
	ctx := context.Background()
	s := placesLibrary(t)
	if err := s.SavePlaces(ctx, 1, []Located{{"a", "DK", "Copenhagen"}, {"b", "DK", "Aarhus"}, {"c", "", ""}}); err != nil {
		t.Fatal(err)
	}
	both := []string{"f1", "f2"}
	for name, tc := range map[string]struct {
		q    Query
		want string
	}{
		"a country":                    {Query{FolderIDs: both, Country: "DK"}, "b,a"},
		"a place in a country":         {Query{FolderIDs: both, Country: "DK", Place: "Copenhagen"}, "a"},
		"a place in another country":   {Query{FolderIDs: both, Country: "FR", Place: "Copenhagen"}, ""},
		"no place at all":              {Query{FolderIDs: both, NoPlace: true}, "d,c"},
		"no place, in one folder":      {Query{FolderIDs: []string{"f1"}, NoPlace: true}, "c"},
		"a country, in the other one":  {Query{FolderIDs: []string{"f2"}, Country: "DK"}, ""},
		"a country in a period":        {Query{FolderIDs: both, Country: "DK", From: day(2)}, "b"},
		"no filter lists everything":   {Query{FolderIDs: both}, "d,c,b,a"},
		"another country is empty":     {Query{FolderIDs: both, Country: "SE"}, ""},
		"the folders decide, not more": {Query{Country: "DK"}, ""},
	} {
		got, _, err := s.ListPhotos(ctx, tc.q)
		if err != nil || listIDs(got) != tc.want {
			t.Errorf("%s: %q, want %q (%v)", name, listIDs(got), tc.want, err)
		}
	}

	// A page of photos by place continues where the page before ended.
	page1, next, err := s.ListPhotos(ctx, Query{FolderIDs: both, Country: "DK", Limit: 1})
	if err != nil || listIDs(page1) != "b" || next == "" {
		t.Fatalf("page 1: %q %q %v", listIDs(page1), next, err)
	}
	page2, next, err := s.ListPhotos(ctx, Query{FolderIDs: both, Country: "DK", Limit: 1, Cursor: next})
	if err != nil || listIDs(page2) != "a" || next != "" {
		t.Fatalf("page 2: %q %q %v", listIDs(page2), next, err)
	}
}

func TestPhotosAreCountedByPlace(t *testing.T) {
	ctx := context.Background()
	s := placesLibrary(t)
	if err := s.SavePlaces(ctx, 1, []Located{{"a", "DK", "Copenhagen"}, {"b", "DK", ""}, {"c", "", ""}}); err != nil {
		t.Fatal(err)
	}
	count := func(from, to int, folders ...string) map[string]int {
		var f, t2 = day(1).AddDate(0, 0, -1), day(1).AddDate(0, 0, 100)
		if from > 0 {
			f = day(from)
		}
		if to > 0 {
			t2 = day(to)
		}
		groups, err := s.PlaceGroups(ctx, folders, f, t2)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, g := range groups {
			out[g.Country+"/"+g.Place] += g.Count
		}
		return out
	}
	all := count(0, 0, "f1", "f2")
	if all["DK/Copenhagen"] != 1 || all["DK/"] != 1 || all["/"] != 2 || len(all) != 3 {
		t.Fatalf("all: %+v", all)
	}
	if got := count(0, 0, "f1"); got["/"] != 1 {
		t.Fatalf("one folder: %+v", got)
	}
	if got := count(2, 4, "f1", "f2"); got["DK/Copenhagen"] != 0 || got["DK/"] != 1 || got["/"] != 1 {
		t.Fatalf("a period (the end is not in it): %+v", got)
	}
	if groups, err := s.PlaceGroups(ctx, nil, day(1), day(9)); err != nil || len(groups) != 0 {
		t.Fatalf("no folder, no photos: %+v %v", groups, err)
	}

	// The dates are the oldest and the newest of the photos in a group.
	groups, _ := s.PlaceGroups(ctx, []string{"f1", "f2"}, day(1).AddDate(0, 0, -1), day(1).AddDate(0, 0, 100))
	for _, g := range groups {
		if g.Country == "" && (!g.First.Equal(day(3)) || !g.Last.Equal(day(4))) {
			t.Errorf("the photos without a place: %+v", g)
		}
	}
}

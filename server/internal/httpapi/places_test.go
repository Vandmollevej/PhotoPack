package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/config"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// placesLibrary is a private family folder and a public one. Where the photos are:
//
//	family: fam-dk (Copenhagen, 1 Jan), fam-fr (Paris, 1 Feb)
//	public: pub-dk (Copenhagen, 1 Mar), pub-dk2 (Aarhus, 2 Mar), pub-none (no position, 3 Mar), pub-sea (a position, in no country, 4 Mar)
func placesLibrary(t *testing.T) http.Handler {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, f := range []store.Folder{
		{ID: famID, Name: "private-family", RootPath: "/x/private-family"},
		{ID: pubID, Name: "public-photos", RootPath: "/x/public-photos"},
	} {
		if err := st.AddFolder(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(id, folder string, month, day int) store.Photo {
		return store.Photo{ID: id, FolderID: folder, RelPath: id + ".jpg", Media: "photo", Width: 4, Height: 3,
			TakenAt: time.Date(2025, time.Month(month), day, 12, 0, 0, 0, time.UTC)}
	}
	at := func(p store.Photo, lat, lon float64) store.Photo {
		p.HasPosition, p.Latitude, p.Longitude = true, lat, lon
		return p
	}
	famDK, famFR := at(mk("fam-dk", famID, 1, 1), 55.67, 12.56), at(mk("fam-fr", famID, 2, 1), 48.85, 2.35)
	pubDK, pubDK2 := at(mk("pub-dk", pubID, 3, 1), 55.68, 12.57), at(mk("pub-dk2", pubID, 3, 2), 56.16, 10.2)
	pubNone, pubSea := mk("pub-none", pubID, 3, 3), at(mk("pub-sea", pubID, 3, 4), 56, 3)
	if err := st.ReplaceFolderPhotos(ctx, famID, []store.Photo{famDK, famFR}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceFolderPhotos(ctx, pubID, []store.Photo{pubDK, pubDK2, pubNone, pubSea}); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePositions(ctx, []store.Photo{famDK, famFR, pubDK, pubDK2, pubNone, pubSea}); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePlaces(ctx, 1, []store.Located{
		{PhotoID: "fam-dk", Country: "DK", City: "Copenhagen"}, {PhotoID: "fam-fr", Country: "FR", City: "Paris"},
		{PhotoID: "pub-dk", Country: "DK", City: "Copenhagen"}, {PhotoID: "pub-dk2", Country: "DK", City: "Aarhus"},
		{PhotoID: "pub-sea"},
	}); err != nil {
		t.Fatal(err)
	}

	all := access.Rights{Read: true, Upload: true, Delete: true, Share: true}
	return New(config.Config{}, Deps{
		Store: st,
		Access: access.Fake{Grants: map[string]map[access.FolderID]access.Rights{
			"parent": {famID: all, pubID: all},
			"guest":  {pubID: {Read: true}},
		}},
		Auth: headerAuth{
			"parent": {ID: "parent", Name: "parent"},
			"guest":  {ID: "guest", Name: "guest"},
			"admin":  {ID: "admin", Name: "admin", Admin: true},
		},
	}).Handler()
}

func readPlaces(t *testing.T, h http.Handler, path, user string) (placesJSON, int) {
	t.Helper()
	rec := get(h, path, user)
	var out placesJSON
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %v: %s", path, err, rec.Body)
		}
	}
	return out, rec.Code
}

func countryOf(p placesJSON, code string) *countryJSON {
	for i := range p.Countries {
		if p.Countries[i].Code == code {
			return &p.Countries[i]
		}
	}
	return nil
}

func TestThePlacesTellHowManyPhotosAreWhere(t *testing.T) {
	h := placesLibrary(t)
	got, code := readPlaces(t, h, "/api/v1/places", "parent")
	if code != http.StatusOK || len(got.Countries) != 2 {
		t.Fatalf("%d %+v", code, got)
	}
	// By name: Denmark before France.
	if got.Countries[0].Code != "DK" || got.Countries[1].Code != "FR" {
		t.Fatalf("the countries are listed by name: %+v", got.Countries)
	}
	dk := countryOf(got, "DK")
	if dk.Count != 3 || dk.First != "2025-01-01T12:00:00Z" || dk.Last != "2025-03-02T12:00:00Z" {
		t.Errorf("DK: %+v", dk)
	}
	if len(dk.Places) != 2 || dk.Places[0].Name != "Copenhagen" || dk.Places[0].Count != 2 || dk.Places[1].Name != "Aarhus" || dk.Places[1].Count != 1 {
		t.Errorf("the places of DK, the most photos first: %+v", dk.Places)
	}
	if dk.Name == "" {
		t.Error("a country has a name")
	}
	if fr := countryOf(got, "FR"); fr.Count != 1 || len(fr.Places) != 1 || fr.Places[0].Name != "Paris" {
		t.Errorf("FR: %+v", fr)
	}
	// The photo without a position and the photo at sea are the ones with no place.
	if got.NoPlace == nil || got.NoPlace.Count != 2 || got.NoPlace.First != "2025-03-03T12:00:00Z" || got.NoPlace.Last != "2025-03-04T12:00:00Z" {
		t.Errorf("no place: %+v", got.NoPlace)
	}
}

func TestThePlacesNeverShowThePrivateFolderToAGuest(t *testing.T) {
	h := placesLibrary(t)
	got, code := readPlaces(t, h, "/api/v1/places", "guest")
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	if countryOf(got, "FR") != nil {
		t.Fatalf("the guest sees Paris, which is only in the private folder: %+v", got)
	}
	if dk := countryOf(got, "DK"); dk == nil || dk.Count != 2 || dk.First != "2025-03-01T12:00:00Z" {
		t.Fatalf("the guest sees only the public photos of DK: %+v", dk)
	}
	// Asking for the private folder looks like asking for nothing.
	if _, code := readPlaces(t, h, "/api/v1/places?folder_id="+famID, "guest"); code != http.StatusNotFound {
		t.Fatalf("the private folder answered %d", code)
	}
	// The administrator has been given no folder, so there is nothing to count.
	admin, code := readPlaces(t, h, "/api/v1/places", "admin")
	if code != http.StatusOK || len(admin.Countries) != 0 || admin.NoPlace != nil {
		t.Fatalf("the administrator sees %d %+v", code, admin)
	}
	if _, code := readPlaces(t, h, "/api/v1/places", ""); code != http.StatusUnauthorized {
		t.Fatalf("not logged in: %d", code)
	}
}

func TestThePlacesCanBeAskedForInAPeriodAndInOneFolder(t *testing.T) {
	h := placesLibrary(t)
	got, code := readPlaces(t, h, "/api/v1/places?from=2025-02-01T00:00:00Z&to=2025-03-02T00:00:00Z", "parent")
	if code != http.StatusOK || len(got.Countries) != 2 || countryOf(got, "DK").Count != 1 || countryOf(got, "FR").Count != 1 || got.NoPlace != nil {
		t.Fatalf("a period: %d %+v", code, got)
	}
	got, _ = readPlaces(t, h, "/api/v1/places?folder_id="+pubID, "parent")
	if countryOf(got, "FR") != nil || countryOf(got, "DK").Count != 2 {
		t.Fatalf("one folder: %+v", got)
	}
	for _, q := range []string{"from=yesterday", "to=tomorrow"} {
		if _, code := readPlaces(t, h, "/api/v1/places?"+q, "parent"); code != http.StatusBadRequest {
			t.Errorf("%s answered %d", q, code)
		}
	}
}

func TestPhotosAreListedByCountryAndPlace(t *testing.T) {
	h := placesLibrary(t)
	names := func(path, user string) string {
		got, code := list(t, h, path, user)
		if code != http.StatusOK {
			t.Fatalf("%s answered %d", path, code)
		}
		var out string
		for i, p := range got.Items {
			if i > 0 {
				out += ","
			}
			out += p.ID
		}
		return out
	}
	for path, want := range map[string]string{
		"/api/v1/photos?country=DK":                                   "pub-dk2,pub-dk,fam-dk",
		"/api/v1/photos?country=dk":                                   "pub-dk2,pub-dk,fam-dk",
		"/api/v1/photos?country=DK&place=Copenhagen":                  "pub-dk,fam-dk",
		"/api/v1/photos?country=DK&place=Aarhus":                      "pub-dk2",
		"/api/v1/photos?country=DK&from=2025-03-01T00:00:00Z":         "pub-dk2,pub-dk",
		"/api/v1/photos?country=FR":                                   "fam-fr",
		"/api/v1/photos?country=SE":                                   "",
		"/api/v1/photos?no_place=true":                                "pub-sea,pub-none",
		"/api/v1/photos?no_place=false":                               "pub-sea,pub-none,pub-dk2,pub-dk,fam-fr,fam-dk",
		"/api/v1/photos?country=DK&folder_id=" + pubID:                "pub-dk2,pub-dk",
		"/api/v1/photos?country=DK&place=Copenhagen&limit=1":          "pub-dk",
	} {
		if got := names(path, "parent"); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	// A guest asking for France gets nothing, and not the photo of the private folder.
	if got := names("/api/v1/photos?country=FR", "guest"); got != "" {
		t.Errorf("a guest got %q", got)
	}
	if got := names("/api/v1/photos?country=DK", "guest"); got != "pub-dk2,pub-dk" {
		t.Errorf("a guest got %q", got)
	}
	for _, q := range []string{"country=Denmark", "country=D", "country=1A", "place=Paris", "no_place=maybe", "no_place=true&country=DK", "country=DK&place=%01"} {
		if _, code := list(t, h, "/api/v1/photos?"+q, "parent"); code != http.StatusBadRequest {
			t.Errorf("%s answered %d", q, code)
		}
	}
}

func TestAPhotoSaysWhereItIs(t *testing.T) {
	h := placesLibrary(t)
	read := func(id string) photoJSON {
		rec := get(h, "/api/v1/photos/"+id, "parent")
		var p photoJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", id, rec.Code, rec.Body)
		}
		return p
	}
	if p := read("pub-dk2"); p.Country != "DK" || p.Place != "Aarhus" || p.Latitude == nil || p.Longitude == nil || *p.Latitude != 56.16 || *p.Longitude != 10.2 {
		t.Errorf("a photo with a place: %+v", p)
	}
	if p := read("pub-sea"); p.Country != "" || p.Place != "" || p.Latitude == nil || *p.Latitude != 56 {
		t.Errorf("a photo with a position in no country: %+v", p)
	}
	if p := read("pub-none"); p.Country != "" || p.Place != "" || p.Latitude != nil || p.Longitude != nil {
		t.Errorf("a photo with no position: %+v", p)
	}
	// The list says the same as the photo.
	got, _ := list(t, h, "/api/v1/photos?country=DK&place=Aarhus", "parent")
	if len(got.Items) != 1 || got.Items[0].Country != "DK" || got.Items[0].Place != "Aarhus" || got.Items[0].Latitude == nil {
		t.Errorf("the list: %+v", got.Items)
	}
	// A photo without a position has no fields for it in the answer.
	rec := get(h, "/api/v1/photos/pub-none", "parent")
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"country", "place", "latitude", "longitude"} {
		if _, there := raw[key]; there {
			t.Errorf("%s is in the answer for a photo that has none: %s", key, rec.Body)
		}
	}
}

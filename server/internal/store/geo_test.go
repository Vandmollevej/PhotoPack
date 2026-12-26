package store

import (
	"context"
	"fmt"
	"testing"
)

func withPosition(p Photo, lat, lon float64) Photo {
	p.HasPosition, p.Latitude, p.Longitude = true, lat, lon
	return p
}

// lookedUp is what the row of a photo says the lookup made of its position.
func lookedUp(t *testing.T, s *Store, id string) (country, place string, version int, found bool) {
	t.Helper()
	var c, p *string
	err := s.db.QueryRow(`SELECT country, place, geo_version FROM photo_geo WHERE photo_id = ?`, id).Scan(&c, &p, &version)
	if err != nil {
		return "", "", 0, false
	}
	if c != nil {
		country = *c
	}
	if p != nil {
		place = *p
	}
	return country, place, version, true
}

func TestSavingWhereThePhotosWereTaken(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if err := s.AddFolder(ctx, Folder{ID: "f", Name: "F", RootPath: "/x"}); err != nil {
		t.Fatal(err)
	}
	a, b, c := photo("a", "f", day(1), "photo"), photo("b", "f", day(2), "photo"), photo("c", "f", day(3), "photo")
	if err := s.ReplaceFolderPhotos(ctx, "f", []Photo{a, b, c}); err != nil {
		t.Fatal(err)
	}

	if err := s.SavePositions(ctx, []Photo{withPosition(a, 55.1, 12.2), withPosition(b, -33.5, 151.5), c}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Positions(ctx, []string{"a", "b", "c", "no-such-photo"})
	if err != nil || len(got) != 2 {
		t.Fatalf("positions: %+v %v", got, err)
	}
	if got["a"] != (Position{PhotoID: "a", Latitude: 55.1, Longitude: 12.2}) || got["b"].Latitude != -33.5 || got["b"].Longitude != 151.5 {
		t.Fatalf("positions: %+v", got)
	}

	// The lookup has run over a. The same position saved again keeps what it made of it ...
	if _, err := s.db.Exec(`UPDATE photo_geo SET country = 'DK', place = 'Copenhagen', geo_version = 3 WHERE photo_id = 'a'`); err != nil {
		t.Fatal(err)
	}
	if err := s.SavePositions(ctx, []Photo{withPosition(a, 55.1, 12.2)}); err != nil {
		t.Fatal(err)
	}
	if country, place, version, ok := lookedUp(t, s, "a"); !ok || country != "DK" || place != "Copenhagen" || version != 3 {
		t.Fatalf("the same position must keep its place: %q %q %d %v", country, place, version, ok)
	}
	// ... and a new position has no place until the lookup has run over it.
	if err := s.SavePositions(ctx, []Photo{withPosition(a, 59.9, 10.7)}); err != nil {
		t.Fatal(err)
	}
	if country, place, version, ok := lookedUp(t, s, "a"); !ok || country != "" || place != "" || version != 0 {
		t.Fatalf("a new position must not keep the old place: %q %q %d %v", country, place, version, ok)
	}
	if got, _ := s.Positions(ctx, []string{"a"}); got["a"].Latitude != 59.9 {
		t.Fatalf("the new position was not saved: %+v", got)
	}

	// A file that no longer has a position loses it.
	if err := s.SavePositions(ctx, []Photo{a}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Positions(ctx, []string{"a", "b"}); len(got) != 1 || got["b"].PhotoID != "b" {
		t.Fatalf("a photo without a position must lose it, and only that one: %+v", got)
	}
}

func TestAPositionCannotBeSavedForAPhotoThatIsNotInTheIndex(t *testing.T) {
	s := open(t)
	if err := s.SavePositions(context.Background(), []Photo{withPosition(photo("ghost", "f", day(1), "photo"), 1, 2)}); err == nil {
		t.Fatal("a position for a photo that is not in the index must be refused")
	}
}

func TestAPhotoThatLeavesTheIndexTakesItsPositionWithIt(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if err := s.AddFolder(ctx, Folder{ID: "f", Name: "F", RootPath: "/x"}); err != nil {
		t.Fatal(err)
	}
	a, b := photo("a", "f", day(1), "photo"), photo("b", "f", day(2), "photo")
	if err := s.ReplaceFolderPhotos(ctx, "f", []Photo{a, b}); err != nil {
		t.Fatal(err)
	}
	if err := s.SavePositions(ctx, []Photo{withPosition(a, 1, 2), withPosition(b, 3, 4)}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceFolderPhotos(ctx, "f", []Photo{b}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Positions(ctx, []string{"a", "b"}); len(got) != 1 || got["b"].Latitude != 3 {
		t.Fatalf("%+v", got)
	}
	// Reading the photos again (the scanner does it every few minutes) leaves the positions alone.
	if err := s.ReplaceFolderPhotos(ctx, "f", []Photo{b}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Positions(ctx, []string{"b"}); len(got) != 1 {
		t.Fatalf("replacing the photos must not touch the positions: %+v", got)
	}
}

func TestPositionsOfManyPhotosAreReadInPieces(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if err := s.AddFolder(ctx, Folder{ID: "f", Name: "F", RootPath: "/x"}); err != nil {
		t.Fatal(err)
	}
	var photos, withPositions []Photo
	var ids []string
	for i := 0; i < 1300; i++ {
		p := photo(fmt.Sprintf("p%04d", i), "f", day(1).Add(0), "photo")
		photos = append(photos, p)
		withPositions = append(withPositions, withPosition(p, float64(i%80), float64(i%170)))
		ids = append(ids, p.ID)
	}
	if err := s.ReplaceFolderPhotos(ctx, "f", photos); err != nil {
		t.Fatal(err)
	}
	if err := s.SavePositions(ctx, withPositions); err != nil {
		t.Fatal(err)
	}
	got, err := s.Positions(ctx, ids)
	if err != nil || len(got) != 1300 {
		t.Fatalf("%d positions, %v", len(got), err)
	}
	if got["p1299"].Latitude != float64(1299%80) {
		t.Fatalf("%+v", got["p1299"])
	}
	if got, err := s.Positions(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("no ids, no positions: %+v %v", got, err)
	}
}

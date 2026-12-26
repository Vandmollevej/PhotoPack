package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sort"
	"testing"
)

// editedLibrary is placesLibrary with the places of a (Copenhagen) and b (Aarhus) made; c is at sea and d has no position.
func editedLibrary(t *testing.T) *Store {
	t.Helper()
	s := placesLibrary(t)
	if err := s.SavePlaces(context.Background(), 1, []Located{{"a", "DK", "Copenhagen"}, {"b", "DK", "Aarhus"}, {"c", "", ""}}); err != nil {
		t.Fatal(err)
	}
	return s
}

func placeOf(t *testing.T, s *Store, id string) PhotoPlace {
	t.Helper()
	got, err := s.PlacesOf(context.Background(), []string{id})
	if err != nil {
		t.Fatal(err)
	}
	return got[id]
}

func edit(t *testing.T, s *Store, user, action, country, place string, photos ...string) string {
	t.Helper()
	batch, err := s.EditPlaces(context.Background(), PlaceEdit{UserID: user, Action: action, Country: country, Place: place, PhotoID: photos})
	if err != nil {
		t.Fatal(err)
	}
	return batch
}

func TestAPhotoCanBeGivenAPlace(t *testing.T) {
	ctx := context.Background()
	s := editedLibrary(t)
	edit(t, s, "u1", PlaceSet, "FR", "Paris", "c", "d")

	for _, id := range []string{"c", "d"} {
		if p := placeOf(t, s, id); p.Country != "FR" || p.Place != "Paris" || p.HasPosition {
			t.Errorf("%s: %+v", id, p)
		}
	}
	// A photo that has been given a place is in the lists of that place.
	got, _, _ := s.ListPhotos(ctx, Query{FolderIDs: []string{"f1", "f2"}, Country: "FR"})
	if listIDs(got) != "d,c" {
		t.Errorf("by country: %q", listIDs(got))
	}
	if got, _, _ := s.ListPhotos(ctx, Query{FolderIDs: []string{"f1", "f2"}, NoPlace: true}); len(got) != 0 {
		t.Errorf("no photo is left without a place: %q", listIDs(got))
	}
	groups, _ := s.PlaceGroups(ctx, []string{"f1", "f2"}, day(1).AddDate(0, 0, -1), day(1).AddDate(0, 0, 100))
	counts := map[string]int{}
	for _, g := range groups {
		counts[g.Country+"/"+g.Place] += g.Count
	}
	if counts["FR/Paris"] != 2 || counts["DK/Copenhagen"] != 1 || counts["DK/Aarhus"] != 1 || len(counts) != 3 {
		t.Errorf("counts: %+v", counts)
	}
	// A country without a place is a country.
	edit(t, s, "u1", PlaceSet, "SE", "", "c")
	if p := placeOf(t, s, "c"); p.Country != "SE" || p.Place != "" {
		t.Errorf("a country alone: %+v", p)
	}
}

func TestAPlaceCanBeTakenAwayAndTheFileGivenBackItsSay(t *testing.T) {
	ctx := context.Background()
	s := editedLibrary(t)
	edit(t, s, "u1", PlaceClear, "", "", "a")
	if p := placeOf(t, s, "a"); p.Country != "" || p.Place != "" || p.HasPosition {
		t.Errorf("a photo without a place has none, and says nothing about where its file says: %+v", p)
	}
	got, _, _ := s.ListPhotos(ctx, Query{FolderIDs: []string{"f1", "f2"}, NoPlace: true})
	if listIDs(got) != "d,c,a" {
		t.Errorf("no place: %q", listIDs(got))
	}

	edit(t, s, "u1", PlaceReset, "", "", "a", "b") // b was never changed: a reset does nothing to it
	if p := placeOf(t, s, "a"); p.Country != "DK" || p.Place != "Copenhagen" || !p.HasPosition || p.Latitude != 55.6 {
		t.Errorf("a is where its file says again: %+v", p)
	}
	if p := placeOf(t, s, "b"); p.Country != "DK" || p.Place != "Aarhus" {
		t.Errorf("b: %+v", p)
	}
}

func TestAChangeCanBeUndoneAsLongAsThePhotosAreAsItLeftThem(t *testing.T) {
	ctx := context.Background()
	s := editedLibrary(t)
	first := edit(t, s, "u1", PlaceSet, "FR", "Paris", "a")
	second := edit(t, s, "u1", PlaceSet, "SE", "Malmo", "a", "b")

	// The first change cannot be undone for a, which has been changed again since.
	if restored, skipped, err := s.UndoPlaces(ctx, "u1", first, nil); err != nil || len(restored) != 0 || skipped != 1 {
		t.Fatalf("undoing the first: %v %d %v", restored, skipped, err)
	}
	if p := placeOf(t, s, "a"); p.Country != "SE" {
		t.Fatalf("a was left as it was: %+v", p)
	}
	if _, _, err := s.UndoPlaces(ctx, "u1", first, nil); !errors.Is(err, ErrAlreadyUndone) {
		t.Fatalf("a change is undone once: %v", err)
	}

	// The second can: a gets back what the first gave it, and b what its file says.
	if restored, skipped, err := s.UndoPlaces(ctx, "u1", second, nil); err != nil || len(restored) != 2 || skipped != 0 {
		t.Fatalf("undoing the second: %v %d %v", restored, skipped, err)
	}
	if p := placeOf(t, s, "a"); p.Country != "FR" || p.Place != "Paris" {
		t.Errorf("a: %+v", p)
	}
	if p := placeOf(t, s, "b"); p.Country != "DK" || p.Place != "Aarhus" || !p.HasPosition {
		t.Errorf("b is where its file says: %+v", p)
	}
}

func TestOnlyWhoMadeAChangeCanUndoIt(t *testing.T) {
	ctx := context.Background()
	s := editedLibrary(t)
	batch := edit(t, s, "u1", PlaceSet, "FR", "Paris", "a")
	if _, _, err := s.UndoPlaces(ctx, "u2", batch, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("somebody else: %v", err)
	}
	if _, err := s.PlaceBatchPhotos(ctx, "u2", batch); !errors.Is(err, ErrNotFound) {
		t.Fatalf("somebody else sees nothing of it: %v", err)
	}
	if _, _, err := s.UndoPlaces(ctx, "u1", "no-such-change", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a change that does not exist: %v", err)
	}
	if p := placeOf(t, s, "a"); p.Country != "FR" {
		t.Fatalf("a was changed by somebody who may not: %+v", p)
	}
	photos, err := s.PlaceBatchPhotos(ctx, "u1", batch)
	if err != nil || len(photos) != 1 || photos[0] != "a" {
		t.Fatalf("the photos of the change: %v %v", photos, err)
	}
}

func TestAResetCanBeUndoneToo(t *testing.T) {
	ctx := context.Background()
	s := editedLibrary(t)
	edit(t, s, "u1", PlaceSet, "FR", "Paris", "a")
	reset := edit(t, s, "u1", PlaceReset, "", "", "a")
	if p := placeOf(t, s, "a"); p.Country != "DK" {
		t.Fatalf("reset: %+v", p)
	}
	if restored, skipped, err := s.UndoPlaces(ctx, "u1", reset, nil); err != nil || len(restored) != 1 || skipped != 0 {
		t.Fatalf("undo: %v %d %v", restored, skipped, err)
	}
	if p := placeOf(t, s, "a"); p.Country != "FR" || p.Place != "Paris" {
		t.Fatalf("the place given before the reset is back: %+v", p)
	}
}

func TestOnlyThePhotosTheUserMayChangeAreGivenTheirPlaceBack(t *testing.T) {
	ctx := context.Background()
	s := editedLibrary(t)
	batch := edit(t, s, "u1", PlaceSet, "FR", "Paris", "a", "b")
	restored, skipped, err := s.UndoPlaces(ctx, "u1", batch, map[string]bool{"a": true})
	if err != nil || len(restored) != 1 || skipped != 1 {
		t.Fatalf("%v %d %v", restored, skipped, err)
	}
	if p := placeOf(t, s, "a"); p.Country != "DK" {
		t.Errorf("a: %+v", p)
	}
	if p := placeOf(t, s, "b"); p.Country != "FR" {
		t.Errorf("b may not be changed by this user, so it keeps the place: %+v", p)
	}
	// An empty list of allowed photos is not "all".
	other := edit(t, s, "u1", PlaceSet, "SE", "", "a")
	if restored, _, err := s.UndoPlaces(ctx, "u1", other, map[string]bool{}); err != nil || len(restored) != 0 {
		t.Fatalf("nothing allowed, nothing restored: %v %v", restored, err)
	}
}

func TestAPlaceThatWasGivenSurvivesTheScannerReplacingThePhotos(t *testing.T) {
	ctx := context.Background()
	s := editedLibrary(t)
	edit(t, s, "u1", PlaceSet, "FR", "Paris", "c")
	a, b, c := photo("a", "f1", day(1), "photo"), photo("b", "f1", day(2), "photo"), photo("c", "f1", day(3), "photo")
	if err := s.ReplaceFolderPhotos(ctx, "f1", []Photo{a, b, c}); err != nil {
		t.Fatal(err)
	}
	// The folder could not be read for a while, so c is gone from the index, and then it is back.
	if err := s.ReplaceFolderPhotos(ctx, "f1", []Photo{a, b}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceFolderPhotos(ctx, "f1", []Photo{a, b, c}); err != nil {
		t.Fatal(err)
	}
	if p := placeOf(t, s, "c"); p.Country != "FR" || p.Place != "Paris" {
		t.Fatalf("the place that a person gave is not lost: %+v", p)
	}
}

func TestAChangeThatIsNotKnownIsRefused(t *testing.T) {
	s := editedLibrary(t)
	if _, err := s.EditPlaces(context.Background(), PlaceEdit{UserID: "u1", Action: "delete", PhotoID: []string{"a"}}); err == nil {
		t.Fatal("an unknown change was made")
	}
	// A change that fails leaves nothing behind.
	if _, err := s.EditPlaces(context.Background(), PlaceEdit{UserID: "u1", Action: PlaceSet, Country: "FR", PhotoID: []string{"a", "a"}}); err == nil {
		t.Fatal("the same photo twice in one change was accepted")
	}
	if p := placeOf(t, s, "a"); p.Country != "DK" {
		t.Fatalf("a failed change changed something: %+v", p)
	}
	var ids []string
	rows, _ := s.db.Query(`SELECT id FROM geotag_batch`)
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	sort.Strings(ids)
	if len(ids) != 0 {
		t.Fatalf("a failed change left a batch behind: %v", ids)
	}
}

func fl(v float64) *float64 { return &v }

func TestAPlaceWithAPositionGivesThePhotosThatPosition(t *testing.T) {
	ctx := context.Background()
	s := editedLibrary(t)
	batch, err := s.EditPlaces(ctx, PlaceEdit{UserID: "u1", Action: PlaceSet, Country: "FR", Place: "Paris", Latitude: fl(48.8566), Longitude: fl(2.3522), PhotoID: []string{"c", "d"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"c", "d"} {
		if p := placeOf(t, s, id); p.Country != "FR" || p.Place != "Paris" || !p.HasPosition || p.Latitude != 48.8566 || p.Longitude != 2.3522 {
			t.Errorf("%s: %+v", id, p)
		}
	}
	// Undone, the photos are as they were, with no position of the given place.
	if restored, _, err := s.UndoPlaces(ctx, "u1", batch, nil); err != nil || len(restored) != 2 {
		t.Fatalf("%v %v", restored, err)
	}
	if p := placeOf(t, s, "c"); p.Country != "" || p.Latitude == 48.8566 {
		t.Errorf("c: %+v", p)
	}
	// A place without a position has none, and a place cannot have half of one.
	edit(t, s, "u1", PlaceSet, "SE", "", "a")
	if p := placeOf(t, s, "a"); p.HasPosition {
		t.Errorf("a country alone has no position: %+v", p)
	}
	if _, err := s.EditPlaces(ctx, PlaceEdit{UserID: "u1", Action: PlaceSet, Country: "FR", Latitude: fl(1), PhotoID: []string{"a"}}); err == nil {
		t.Error("half a position was accepted")
	}
	if _, err := s.EditPlaces(ctx, PlaceEdit{UserID: "u1", Action: PlaceClear, Latitude: fl(1), Longitude: fl(2), PhotoID: []string{"a"}}); err == nil {
		t.Error("a position was accepted for taking a place away")
	}
}

func TestAPositionIsGivenBackWithThePlaceItBelongedTo(t *testing.T) {
	ctx := context.Background()
	s := editedLibrary(t)
	if _, err := s.EditPlaces(ctx, PlaceEdit{UserID: "u1", Action: PlaceSet, Country: "FR", Place: "Paris", Latitude: fl(48.8566), Longitude: fl(2.3522), PhotoID: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	second, err := s.EditPlaces(ctx, PlaceEdit{UserID: "u1", Action: PlaceSet, Country: "SE", Place: "Malmo", Latitude: fl(55.6), Longitude: fl(13), PhotoID: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.UndoPlaces(ctx, "u1", second, nil); err != nil {
		t.Fatal(err)
	}
	if p := placeOf(t, s, "a"); p.Country != "FR" || p.Latitude != 48.8566 || p.Longitude != 2.3522 {
		t.Fatalf("the place and the position of the change before are back: %+v", p)
	}
}

func TestWhatAFileHadIsKeptUntilTheFileIsGivenItBack(t *testing.T) {
	ctx := context.Background()
	s := editedLibrary(t)
	batch := edit(t, s, "u1", PlaceSet, "FR", "Paris", "a", "b")
	if err := s.SaveFileBackup(ctx, batch, FileBackup{PhotoID: "a", HadExif: true, Segment: []byte{0xFF, 0xE1, 0, 2}, Latitude: 1.5, Longitude: -2.5}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveFileBackup(ctx, batch, FileBackup{PhotoID: "b", HadExif: false, Latitude: 3, Longitude: 4}); err != nil {
		t.Fatal(err)
	}
	got, err := s.FileBackups(ctx, batch)
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if a := got["a"]; !a.HadExif || len(a.Segment) != 4 || a.Latitude != 1.5 || a.Longitude != -2.5 {
		t.Errorf("a: %+v", a)
	}
	if b := got["b"]; b.HadExif || len(b.Segment) != 0 || b.Latitude != 3 {
		t.Errorf("b: %+v", b)
	}
	if err := s.DeleteFileBackup(ctx, batch, "a"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.FileBackups(ctx, batch); len(got) != 1 || got["b"].PhotoID != "b" {
		t.Fatalf("%+v", got)
	}
	if other, _ := s.FileBackups(ctx, "another-batch"); len(other) != 0 {
		t.Fatalf("%+v", other)
	}
}

// An index that an earlier version made has the tables without the columns for the position, and must be opened all the same.
func TestAnIndexFromBeforeTheColumnsOfThePositionIsOpenedAndKeepsWhatItHas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.sqlite")
	old, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE geotag_override(photo_id TEXT PRIMARY KEY, kind TEXT NOT NULL, country TEXT, place TEXT, batch_id TEXT NOT NULL, user_id TEXT NOT NULL, set_at INTEGER NOT NULL)`,
		`CREATE TABLE geotag_batch_item(batch_id TEXT NOT NULL, photo_id TEXT NOT NULL, before_kind TEXT, before_country TEXT, before_place TEXT, before_batch_id TEXT, PRIMARY KEY(batch_id, photo_id))`,
		`INSERT INTO geotag_override VALUES('x', 'set', 'FR', 'Paris', 'b1', 'u1', 1)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if p := placeOf(t, s, "x"); p.Country != "FR" || p.Place != "Paris" || p.HasPosition {
		t.Fatalf("what the old index had: %+v", p)
	}
	// The new columns work.
	if _, err := s.EditPlaces(context.Background(), PlaceEdit{UserID: "u1", Action: PlaceSet, Country: "SE", Latitude: fl(1), Longitude: fl(2), PhotoID: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	if p := placeOf(t, s, "x"); p.Country != "SE" || !p.HasPosition {
		t.Fatalf("%+v", p)
	}
}

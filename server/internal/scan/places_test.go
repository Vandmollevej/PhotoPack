package scan

import (
	"testing"

	"github.com/Vandmollevej/PhotoPack/server/internal/exif/exiftest"
	"github.com/Vandmollevej/PhotoPack/server/internal/geo"
)

// fakePlaces says DK and North for every position north of 55 degrees, and DE for the others. It counts how often it is asked.
type fakePlaces struct {
	city  string
	asked int
}

func (f *fakePlaces) Find(lat, _ float64) geo.Place {
	f.asked++
	if lat > 55 {
		return geo.Place{Country: "DK", City: f.city}
	}
	return geo.Place{Country: "DE"}
}

func (f *fixture) placeOf(name string) (country, city string, has bool) {
	f.t.Helper()
	photos, err := f.st.FolderPhotos(f.ctx, "f1")
	if err != nil {
		f.t.Fatal(err)
	}
	p, ok := photos[name]
	if !ok {
		f.t.Fatalf("%s is not in the index", name)
	}
	got, err := f.st.PlacesOf(f.ctx, []string{p.ID})
	if err != nil {
		f.t.Fatal(err)
	}
	place, found := got[p.ID]
	return place.Country, place.Place, found
}

func TestThePlaceOfAPositionIsMadeWhileTheFolderIsRead(t *testing.T) {
	f := newFixture(t)
	fake := &fakePlaces{city: "North"}
	f.sc.SetPlaces(fake, 1)
	f.putWith("north.jpg", exiftest.Options{GPS: exiftest.Position(56.1, 10.2)}, mtime)
	f.putWith("south.jpg", exiftest.Options{GPS: exiftest.Position(50.1, 8.6)}, mtime)
	f.putWith("none.jpg", exiftest.Options{Date: "2024:05:06 07:08:09"}, mtime)
	f.scan()

	if country, city, ok := f.placeOf("north.jpg"); !ok || country != "DK" || city != "North" {
		t.Errorf("north: %q %q %v", country, city, ok)
	}
	if country, city, ok := f.placeOf("south.jpg"); !ok || country != "DE" || city != "" {
		t.Errorf("south: %q %q %v", country, city, ok)
	}
	if _, _, ok := f.placeOf("none.jpg"); ok {
		t.Error("a photo without a position got a place")
	}
	if fake.asked != 2 {
		t.Errorf("every position is looked up once, and only the positions: %d", fake.asked)
	}
}

func TestANewVersionOfTheDataMakesThePlacesAgainWithoutReadingAFile(t *testing.T) {
	f := newFixture(t)
	f.sc.SetPlaces(&fakePlaces{city: "North"}, 1)
	f.putWith("north.jpg", exiftest.Options{GPS: exiftest.Position(56.1, 10.2)}, mtime)
	f.scan()

	f.sc.SetPlaces(&fakePlaces{city: "Renamed"}, 2)
	f.scan()
	if st := onlyStatus(t, f.sc); st.Read != 0 || st.Reused != 1 {
		t.Fatalf("no file is read again: %+v", st)
	}
	if _, city, _ := f.placeOf("north.jpg"); city != "Renamed" {
		t.Fatalf("the place was made again: %q", city)
	}

	// The same version again leaves the places alone.
	fake := &fakePlaces{city: "Never"}
	f.sc.SetPlaces(fake, 2)
	f.scan()
	if _, city, _ := f.placeOf("north.jpg"); city != "Renamed" || fake.asked != 0 {
		t.Fatalf("places of this version are not made again: %q, asked %d times", city, fake.asked)
	}
}

func TestPositionsOfAnIndexMadeBeforePlacesExistedGetTheirPlaces(t *testing.T) {
	f := newFixture(t)
	f.putWith("north.jpg", exiftest.Options{GPS: exiftest.Position(56.1, 10.2)}, mtime)
	f.scan() // no places are made: the scanner has none to make them with
	if _, _, ok := f.placeOf("north.jpg"); !ok {
		t.Fatal("the photo has a position, so it is known to the places")
	}
	if country, _, _ := f.placeOf("north.jpg"); country != "" {
		t.Fatalf("a place was made without anything to make it with: %q", country)
	}

	f.sc.SetPlaces(&fakePlaces{city: "North"}, 1)
	f.scan() // nothing has changed in the folder, but the positions have no place
	if country, city, _ := f.placeOf("north.jpg"); country != "DK" || city != "North" {
		t.Fatalf("the position got its place: %q %q", country, city)
	}
}

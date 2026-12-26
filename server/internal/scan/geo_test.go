package scan

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/exif/exiftest"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// putWith writes a picture with the given EXIF data.
func (f *fixture) putWith(name string, o exiftest.Options, when time.Time) {
	f.t.Helper()
	p := filepath.Join(f.root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	data := exiftest.JPEG(o)
	if filepath.Ext(name) == ".heic" {
		data = exiftest.HEIC(o)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Chtimes(p, when, when); err != nil {
		f.t.Fatal(err)
	}
}

// positionOf says where the index has the photo, as the scanner saved it.
func (f *fixture) positionOf(name string) (lat, lon float64, ok bool) {
	f.t.Helper()
	photos, err := f.st.FolderPhotos(f.ctx, "f1")
	if err != nil {
		f.t.Fatal(err)
	}
	p, found := photos[name]
	if !found {
		f.t.Fatalf("%s is not in the index", name)
	}
	got, err := f.st.Positions(f.ctx, []string{p.ID})
	if err != nil {
		f.t.Fatal(err)
	}
	pos, ok := got[p.ID]
	return pos.Latitude, pos.Longitude, ok
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.0001 }

func TestWhereAPhotoWasTakenIsSavedWhenItIsRead(t *testing.T) {
	f := newFixture(t)
	f.putWith("copenhagen.jpg", exiftest.Options{Date: "2024:05:06 07:08:09", GPS: exiftest.Position(55.6761, 12.5683)}, mtime)
	f.putWith("sydney.heic", exiftest.Options{Date: "2024:05:07 07:08:09", GPS: exiftest.Position(-33.8688, 151.2093)}, mtime)
	f.putWith("nowhere.jpg", exiftest.Options{Date: "2024:05:08 07:08:09"}, mtime)
	f.scan()

	if lat, lon, ok := f.positionOf("copenhagen.jpg"); !ok || !near(lat, 55.6761) || !near(lon, 12.5683) {
		t.Errorf("copenhagen.jpg: %v %v %v", lat, lon, ok)
	}
	if lat, lon, ok := f.positionOf("sydney.heic"); !ok || !near(lat, -33.8688) || !near(lon, 151.2093) {
		t.Errorf("sydney.heic: %v %v %v", lat, lon, ok)
	}
	if _, _, ok := f.positionOf("nowhere.jpg"); ok {
		t.Error("a photo without a position got one")
	}
	// The date of a HEIC file is read too: it was the time of the file before.
	photos, _ := f.st.FolderPhotos(f.ctx, "f1")
	if photos["sydney.heic"].TakenAt.Day() != 7 {
		t.Errorf("the date of the HEIC file was not read: %+v", photos["sydney.heic"])
	}
}

func TestAPhotoThatIsNotReadAgainKeepsItsPosition(t *testing.T) {
	f := newFixture(t)
	f.putWith("a.jpg", exiftest.Options{GPS: exiftest.Position(48.8566, 2.3522)}, mtime)
	f.scan()
	f.scan()
	st := onlyStatus(t, f.sc)
	if st.Read != 0 || st.Reused != 1 {
		t.Fatalf("the second reading should read nothing: %+v", st)
	}
	if lat, lon, ok := f.positionOf("a.jpg"); !ok || !near(lat, 48.8566) || !near(lon, 2.3522) {
		t.Fatalf("the position was lost: %v %v %v", lat, lon, ok)
	}
}

func TestAChangedFileGetsItsNewPositionOrLosesIt(t *testing.T) {
	f := newFixture(t)
	f.putWith("a.jpg", exiftest.Options{GPS: exiftest.Position(48.8566, 2.3522)}, mtime)
	f.putWith("keep.jpg", exiftest.Options{GPS: exiftest.Position(59.9139, 10.7522)}, mtime) // the folder never looks empty
	f.scan()

	later := mtime.Add(time.Hour)
	f.putWith("a.jpg", exiftest.Options{GPS: exiftest.Position(41.9028, 12.4964)}, later)
	f.scan()
	if lat, lon, ok := f.positionOf("a.jpg"); !ok || !near(lat, 41.9028) || !near(lon, 12.4964) {
		t.Fatalf("a changed file has its new position: %v %v %v", lat, lon, ok)
	}

	f.putWith("a.jpg", exiftest.Options{Date: "2024:05:06 07:08:09"}, later.Add(time.Hour))
	f.scan()
	if _, _, ok := f.positionOf("a.jpg"); ok {
		t.Fatal("a file that no longer has a position must lose it")
	}
	if _, _, ok := f.positionOf("keep.jpg"); !ok {
		t.Fatal("the other photo lost its position")
	}
}

func TestAPhotoThatIsRemovedTakesItsPositionWithIt(t *testing.T) {
	f := newFixture(t)
	f.putWith("a.jpg", exiftest.Options{GPS: exiftest.Position(48.8566, 2.3522)}, mtime)
	f.putWith("b.jpg", exiftest.Options{GPS: exiftest.Position(59.9139, 10.7522)}, mtime)
	f.scan()
	photos, _ := f.st.FolderPhotos(f.ctx, "f1")
	gone := photos["a.jpg"].ID

	if err := os.Remove(filepath.Join(f.root, "a.jpg")); err != nil {
		t.Fatal(err)
	}
	f.scan()
	if got, err := f.st.Positions(f.ctx, []string{gone}); err != nil || len(got) != 0 {
		t.Fatalf("the position of a removed photo is gone with it: %v %v", got, err)
	}
}

func TestAnIndexMadeBeforePositionsWereReadIsReadAgain(t *testing.T) {
	f := newFixture(t)
	f.putWith("a.jpg", exiftest.Options{GPS: exiftest.Position(48.8566, 2.3522)}, mtime)
	f.scan()
	// What an index made by the first version of the scanner is like: it knows the photo, but not where it was taken.
	photos, _ := f.st.FolderPhotos(f.ctx, "f1")
	if err := f.st.SavePositions(f.ctx, listOf(photos)); err != nil { // the photos have no position in these values
		t.Fatal(err)
	}
	if _, _, ok := f.positionOf("a.jpg"); ok {
		t.Fatal("the test did not clear the position")
	}
	if err := f.st.SetMeta(f.ctx, versionKey("f1"), "1"); err != nil {
		t.Fatal(err)
	}
	f.scan()
	if lat, _, ok := f.positionOf("a.jpg"); !ok || !near(lat, 48.8566) {
		t.Fatalf("an index from the version before has its positions read when the folder is read again: %v %v", lat, ok)
	}
}

func listOf(m map[string]store.Photo) []store.Photo {
	out := make([]store.Photo, 0, len(m))
	for _, p := range m {
		out = append(out, p)
	}
	return out
}

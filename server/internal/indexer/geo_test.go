package indexer

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/exif/exiftest"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

func TestScanReadsWhereEachPictureWasTaken(t *testing.T) {
	root := filepath.Join(t.TempDir(), "library")
	mtime := time.Date(2023, 3, 4, 5, 6, 7, 0, time.UTC)
	paris := exiftest.Options{Date: "2024:05:06 07:08:09", GPS: exiftest.Position(48.8566, 2.3522)}
	sydney := exiftest.Options{Date: "2024:06:07 08:09:10", GPS: exiftest.Position(-33.8688, 151.2093), BigEndian: true}

	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}

	write(t, filepath.Join(root, "paris.jpg"), exiftest.JPEG(paris), mtime)
	write(t, filepath.Join(root, "sydney.JPEG"), exiftest.JPEG(sydney), mtime)
	write(t, filepath.Join(root, "iphone.heic"), exiftest.HEIC(paris), mtime)
	write(t, filepath.Join(root, "scan.tif"), exiftest.TIFF(sydney), mtime)
	write(t, filepath.Join(root, "raw.dng"), exiftest.TIFF(paris), mtime)
	write(t, filepath.Join(root, "no-position.jpg"), exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09"}), mtime)
	write(t, filepath.Join(root, "screenshot.png"), pngData.Bytes(), mtime)
	write(t, filepath.Join(root, "broken.heic"), []byte("this is not a HEIC file"), mtime)
	write(t, filepath.Join(root, "clip.mp4"), []byte("mp4"), mtime)

	got, err := Scan("f", root)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]store.Photo{}
	for _, p := range got {
		byName[p.RelPath] = p
	}
	want := map[string][2]float64{
		"paris.jpg":   {48.8566, 2.3522},
		"sydney.JPEG": {-33.8688, 151.2093},
		"iphone.heic": {48.8566, 2.3522},
		"scan.tif":    {-33.8688, 151.2093},
		"raw.dng":     {48.8566, 2.3522},
	}
	for name, at := range want {
		p, ok := byName[name]
		if !ok || !p.HasPosition || math.Abs(p.Latitude-at[0]) > 0.0001 || math.Abs(p.Longitude-at[1]) > 0.0001 {
			t.Errorf("%s: %+v", name, p)
		}
	}
	for _, name := range []string{"no-position.jpg", "screenshot.png", "broken.heic", "clip.mp4"} {
		if p, ok := byName[name]; !ok || p.HasPosition || p.Latitude != 0 || p.Longitude != 0 {
			t.Errorf("%s must have no position: %+v", name, p)
		}
	}
	// The date of a HEIC file comes from the file itself, and no longer from the time it was written.
	if p := byName["iphone.heic"]; !p.TakenAt.Equal(time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)) {
		t.Errorf("the date of the HEIC file: %v", p.TakenAt)
	}
}

// The version says what the scanner reads. An index made by a version that did not read positions must be read in full,
// so the number has to be above the one that read only dates and turns.
func TestTheVersionSaysThatPositionsAreRead(t *testing.T) {
	if Version < 2 {
		t.Fatalf("version %d does not read positions", Version)
	}
}

// A scan hands over only the photos it had to read from their files, and that is where the positions are saved from.
func TestOnlyWhatWasReadIsHandedOverWithItsPosition(t *testing.T) {
	root := filepath.Join(t.TempDir(), "library")
	mtime := time.Date(2023, 3, 4, 5, 6, 7, 0, time.UTC)
	write(t, filepath.Join(root, "a.jpg"), exiftest.JPEG(exiftest.Options{GPS: exiftest.Position(48.8566, 2.3522)}), mtime)
	write(t, filepath.Join(root, "b.jpg"), exiftest.JPEG(exiftest.Options{GPS: exiftest.Position(59.9139, 10.7522)}), mtime)

	first, err := ScanReport(context.Background(), "f", root, nil)
	if err != nil || first.Read != 2 || len(first.Items) != 2 {
		t.Fatalf("the first reading reads both: %+v %v", first, err)
	}
	known := map[string]store.Photo{}
	for _, p := range first.Items {
		known[p.RelPath] = p
	}

	// One file changes: only that one is read again, and only that one is handed over.
	write(t, filepath.Join(root, "b.jpg"), exiftest.JPEG(exiftest.Options{GPS: exiftest.Position(41.9028, 12.4964)}), mtime.Add(time.Hour))
	var handed []store.Photo
	found, err := ScanStream(context.Background(), "f", root, known, Options{}, func(batch []store.Photo, _ Progress) error {
		handed = append(handed, batch...)
		return nil
	})
	if err != nil || found.Read != 1 || found.Reused != 1 || len(handed) != 1 {
		t.Fatalf("only the changed file is read again and handed over: %+v %v %+v", found, err, handed)
	}
	if p := handed[0]; p.RelPath != "b.jpg" || !p.HasPosition || math.Abs(p.Latitude-41.9028) > 0.0001 {
		t.Fatalf("the photo that is handed over has its new position: %+v", p)
	}
}

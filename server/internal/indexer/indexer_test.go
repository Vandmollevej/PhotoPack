package indexer

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/exif/exiftest"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

func write(t *testing.T, p string, data []byte, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func jpegBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestScan(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "library")
	mtime := time.Date(2023, 3, 4, 5, 6, 7, 0, time.UTC)

	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}

	write(t, filepath.Join(root, "2024", "a.jpg"), exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09"}), mtime)
	write(t, filepath.Join(root, "2024", "b.png"), pngData.Bytes(), mtime)
	write(t, filepath.Join(root, "2024", "live.heic"), []byte("heic"), mtime)
	write(t, filepath.Join(root, "2024", "live.mov"), []byte("mov"), mtime)
	write(t, filepath.Join(root, "2024", "clip.mp4"), []byte("mp4"), mtime)
	write(t, filepath.Join(root, "2024", "notes.txt"), []byte("text"), mtime)
	write(t, filepath.Join(root, "@eaDir", "x.jpg"), []byte("system"), mtime)
	write(t, filepath.Join(root, "#recycle", "y.jpg"), []byte("bin"), mtime)
	write(t, filepath.Join(root, ".hidden", "z.jpg"), []byte("hidden"), mtime)
	write(t, filepath.Join(root, "2024", ".dotfile.jpg"), []byte("hidden"), mtime)
	write(t, filepath.Join(tmp, "outside", "secret.jpg"), []byte("secret"), mtime)
	if err := os.Symlink(filepath.Join(tmp, "outside", "secret.jpg"), filepath.Join(root, "link.jpg")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(tmp, "outside"), filepath.Join(root, "linkdir")); err != nil {
		t.Fatal(err)
	}

	got, err := Scan("folder1", root)
	if err != nil {
		t.Fatal(err)
	}
	byRel := map[string]int{}
	for i, p := range got {
		byRel[p.RelPath] = i
		if p.FolderID != "folder1" || p.ID == "" {
			t.Fatalf("bad photo %+v", p)
		}
	}
	if len(got) != 4 {
		t.Fatalf("want 4 items (a.jpg, b.png, live, clip.mp4), got %d: %+v", len(got), got)
	}

	a := got[byRel["2024/a.jpg"]]
	if a.Media != "photo" || !a.TakenAt.Equal(time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)) {
		t.Errorf("a.jpg: %+v", a)
	}
	b := got[byRel["2024/b.png"]]
	if b.Width != 4 || b.Height != 3 || !b.TakenAt.Equal(mtime) {
		t.Errorf("b.png should have its size and fall back to the file time: %+v", b)
	}
	live := got[byRel["2024/live.heic"]]
	if live.Media != "live" || live.VideoPath != "2024/live.mov" {
		t.Errorf("live photo: %+v", live)
	}
	clip := got[byRel["2024/clip.mp4"]]
	if clip.Media != "video" {
		t.Errorf("clip: %+v", clip)
	}

	// Scanning again gives the same ids, so the index can be refreshed in place.
	again, _ := Scan("folder1", root)
	for i := range got {
		if got[i].ID != again[i].ID {
			t.Fatalf("ids changed between scans")
		}
	}
	other, _ := Scan("folder2", root)
	if other[0].ID == got[0].ID {
		t.Fatal("the same path in another folder must get another id")
	}
}

// A picture that is stored on its side (EXIF orientation 5 to 8) is shown upright, so its size is swapped.
func TestScanSwapsTheSizeOfPicturesStoredOnTheirSide(t *testing.T) {
	root := filepath.Join(t.TempDir(), "library")
	mtime := time.Date(2023, 3, 4, 5, 6, 7, 0, time.UTC)
	upright := jpegBytes(t, 40, 20)
	write(t, filepath.Join(root, "normal.jpg"), exiftest.Insert(upright, exiftest.Options{Orientation: 1}), mtime)
	write(t, filepath.Join(root, "mirrored.jpg"), exiftest.Insert(upright, exiftest.Options{Orientation: 2}), mtime)
	write(t, filepath.Join(root, "turned.jpg"), exiftest.Insert(upright, exiftest.Options{Orientation: 6}), mtime)
	write(t, filepath.Join(root, "other-way.jpg"), exiftest.Insert(upright, exiftest.Options{Orientation: 8}), mtime)

	got, err := Scan("f", root)
	if err != nil {
		t.Fatal(err)
	}
	size := map[string][2]int{}
	for _, p := range got {
		size[p.RelPath] = [2]int{p.Width, p.Height}
	}
	want := map[string][2]int{
		"normal.jpg":    {40, 20},
		"mirrored.jpg":  {40, 20},
		"turned.jpg":    {20, 40},
		"other-way.jpg": {20, 40},
	}
	for name, w := range want {
		if size[name] != w {
			t.Errorf("%s: size %v, want %v", name, size[name], w)
		}
	}
}

func TestScanWithDoesNotReadUnchangedFilesAgain(t *testing.T) {
	root := filepath.Join(t.TempDir(), "library")
	mtime := time.Date(2023, 3, 4, 5, 6, 7, 0, time.UTC)
	file := filepath.Join(root, "a.jpg")
	write(t, file, exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09"}), mtime)

	first, err := ScanWith(context.Background(), "f", root, nil)
	if err != nil || len(first) != 1 || first[0].TakenAt.Year() != 2024 {
		t.Fatalf("first scan: %+v %v", first, err)
	}
	known := map[string]store.Photo{first[0].RelPath: first[0]}

	// The same size and the same time: the file is not opened, so a file that now holds another date still
	// has the date from the earlier scan. That is how a scan of a big library stays quick.
	other := exiftest.JPEG(exiftest.Options{Date: "2020:01:01 00:00:00"})
	write(t, file, other, mtime)
	again, err := ScanWith(context.Background(), "f", root, known)
	if err != nil || again[0].TakenAt.Year() != 2024 {
		t.Fatalf("unchanged file should keep what was known: %+v %v", again, err)
	}

	// A new modification time: the file is read again.
	write(t, file, other, mtime.Add(time.Minute))
	third, err := ScanWith(context.Background(), "f", root, known)
	if err != nil || third[0].TakenAt.Year() != 2020 {
		t.Fatalf("changed file should be read again: %+v %v", third, err)
	}

	// Another kind of item at the same path is read again too.
	changed := first[0]
	changed.Media = "live"
	third, _ = ScanWith(context.Background(), "f", root, map[string]store.Photo{changed.RelPath: changed})
	if third[0].TakenAt.Year() != 2024 && third[0].TakenAt.Year() != 2020 {
		t.Fatalf("unexpected date: %+v", third[0])
	}
}

func TestScanWithRefusesAFolderThatCannotBeRead(t *testing.T) {
	tmp := t.TempDir()
	if _, err := ScanWith(context.Background(), "f", filepath.Join(tmp, "missing"), nil); err == nil {
		t.Fatal("a folder that is not there must be an error, not an empty library")
	}
	file := filepath.Join(tmp, "a-file")
	write(t, file, []byte("x"), time.Now())
	if _, err := ScanWith(context.Background(), "f", file, nil); err == nil {
		t.Fatal("a file is not a folder")
	}
	empty := filepath.Join(tmp, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := ScanWith(context.Background(), "f", empty, nil); err != nil || len(got) != 0 {
		t.Fatalf("an empty folder is fine: %v %v", got, err)
	}
}

func TestScanWithStopsWhenCancelled(t *testing.T) {
	root := filepath.Join(t.TempDir(), "library")
	write(t, filepath.Join(root, "a.jpg"), jpegBytes(t, 4, 4), time.Now())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ScanWith(ctx, "f", root, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

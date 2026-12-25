package indexer

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/exif/exiftest"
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

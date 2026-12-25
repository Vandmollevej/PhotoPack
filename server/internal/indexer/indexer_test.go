package indexer

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// jpegWithExif builds a small JPEG-shaped file with an EXIF DateTimeOriginal. It has no picture data,
// which is fine: the EXIF reader never needs it.
func jpegWithExif(order binary.ByteOrder, tiffOrder string, date string) []byte {
	var tiff bytes.Buffer
	tiff.WriteString(tiffOrder)
	binary.Write(&tiff, order, uint16(42))
	binary.Write(&tiff, order, uint32(8)) // IFD0 starts at offset 8

	// IFD0 at 8: one entry that points to the EXIF sub-IFD at 26.
	binary.Write(&tiff, order, uint16(1))
	binary.Write(&tiff, order, uint16(0x8769))
	binary.Write(&tiff, order, uint16(4)) // LONG
	binary.Write(&tiff, order, uint32(1))
	binary.Write(&tiff, order, uint32(26))
	binary.Write(&tiff, order, uint32(0)) // no next IFD

	// EXIF sub-IFD at 26: DateTimeOriginal, the 20 characters are at 44.
	binary.Write(&tiff, order, uint16(1))
	binary.Write(&tiff, order, uint16(0x9003))
	binary.Write(&tiff, order, uint16(2)) // ASCII
	binary.Write(&tiff, order, uint32(20))
	binary.Write(&tiff, order, uint32(44))
	binary.Write(&tiff, order, uint32(0))
	tiff.WriteString(date)
	tiff.WriteByte(0)

	var seg bytes.Buffer
	seg.WriteString("Exif\x00\x00")
	seg.Write(tiff.Bytes())

	var out bytes.Buffer
	out.Write([]byte{0xFF, 0xD8, 0xFF, 0xE1})
	binary.Write(&out, binary.BigEndian, uint16(seg.Len()+2))
	out.Write(seg.Bytes())
	out.Write([]byte{0xFF, 0xD9})
	return out.Bytes()
}

func TestExifDate(t *testing.T) {
	want := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	for name, data := range map[string][]byte{
		"little endian": jpegWithExif(binary.LittleEndian, "II", "2024:05:06 07:08:09"),
		"big endian":    jpegWithExif(binary.BigEndian, "MM", "2024:05:06 07:08:09"),
	} {
		got, ok := exifTakenAt(bytes.NewReader(data), int64(len(data)))
		if !ok || !got.Equal(want) {
			t.Errorf("%s: got %v, %v", name, got, ok)
		}
	}
}

func TestExifDateIsMissingOrBroken(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty":      {},
		"not a jpeg": []byte("hello world"),
		"no exif":    {0xFF, 0xD8, 0xFF, 0xD9},
		"cut short":  jpegWithExif(binary.LittleEndian, "II", "2024:05:06 07:08:09")[:20],
		"impossible": jpegWithExif(binary.LittleEndian, "II", "0000:00:00 00:00:00"),
		"not a date": jpegWithExif(binary.LittleEndian, "II", "hello, this is not"),
	} {
		if got, ok := exifTakenAt(bytes.NewReader(data), int64(len(data))); ok {
			t.Errorf("%s: unexpectedly got %v", name, got)
		}
	}
}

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

func TestScan(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "library")
	mtime := time.Date(2023, 3, 4, 5, 6, 7, 0, time.UTC)

	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}

	write(t, filepath.Join(root, "2024", "a.jpg"), jpegWithExif(binary.LittleEndian, "II", "2024:05:06 07:08:09"), mtime)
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

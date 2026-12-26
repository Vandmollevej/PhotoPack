package filewrite

import (
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/exif"
	"github.com/Vandmollevej/PhotoPack/server/internal/exif/exiftest"
)

var taken = time.Date(2019, 7, 1, 12, 0, 0, 0, time.UTC)

func put(t *testing.T, dir, rel string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, taken, taken); err != nil {
		t.Fatal(err)
	}
	return p
}

func positionOf(t *testing.T, p string) (exif.Info, bool) {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return exif.Read(bytes.NewReader(data), int64(len(data)))
}

func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Ext(p) == ".tmp" {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func TestAPositionIsWrittenIntoAFileWithTheSameTimeAndTheSameContentOtherwise(t *testing.T) {
	dir := t.TempDir()
	original := exiftest.JPEG(exiftest.Options{Date: "2019:07:01 12:00:00", Orientation: 6})
	p := put(t, dir, "holiday/IMG_1.JPG", original)

	back, err := SetPosition(dir, "holiday/IMG_1.JPG", 48.8566, 2.3522)
	if err != nil {
		t.Fatal(err)
	}
	info, ok := positionOf(t, p)
	if !ok || !info.HasPosition || math.Abs(info.Latitude-48.8566) > 1e-6 || math.Abs(info.Longitude-2.3522) > 1e-6 {
		t.Fatalf("the file has no position: %+v", info)
	}
	if info.Orientation != 6 || !info.TakenAt.Equal(time.Date(2019, 7, 1, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("the date or the turn changed: %+v", info)
	}
	st, err := os.Stat(p)
	if err != nil || !st.ModTime().Equal(taken) {
		t.Fatalf("the time of the file changed: %v %v", st.ModTime(), err)
	}
	if st.Mode().Perm() != 0o644 && runtime.GOOS != "windows" {
		t.Fatalf("the permissions changed: %v", st.Mode().Perm())
	}
	if len(leftovers(t, dir)) != 0 {
		t.Fatalf("a temporary file is left: %v", leftovers(t, dir))
	}

	// And it can be taken back, to the last byte.
	if err := Restore(dir, "holiday/IMG_1.JPG", back, 48.8566, 2.3522); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if !bytes.Equal(got, original) {
		t.Fatal("the file is not what it was")
	}
	if st, _ := os.Stat(p); !st.ModTime().Equal(taken) {
		t.Fatalf("the time of the file changed: %v", st.ModTime())
	}
}

func TestOnlyJPEGFilesAreWrittenAndNoOtherFileIsTouched(t *testing.T) {
	dir := t.TempDir()
	heic := exiftest.HEIC(exiftest.Options{Date: "2019:07:01 12:00:00"})
	put(t, dir, "a.heic", heic)
	put(t, dir, "b.png", []byte("\x89PNG\r\n\x1a\n"))
	put(t, dir, "c.jpg", []byte("this is a text that is called c.jpg"))
	for _, rel := range []string{"a.heic", "b.png", "c.jpg", "missing.jpg", "../outside.jpg", "/etc/passwd.jpg", "a/../b.jpg"} {
		if _, err := SetPosition(dir, rel, 1, 2); err == nil {
			t.Errorf("%s was written", rel)
		}
	}
	for rel, want := range map[string][]byte{"a.heic": heic, "b.png": []byte("\x89PNG\r\n\x1a\n"), "c.jpg": []byte("this is a text that is called c.jpg")} {
		got, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s was changed", rel)
		}
	}
	if _, err := SetPosition(dir, "a.heic", 1, 2); !errors.Is(err, ErrNotSupported) {
		t.Errorf("a HEIC file: %v", err)
	}
	if _, err := SetPosition(dir, "c.jpg", 1, 2); !errors.Is(err, ErrNotSupported) {
		t.Errorf("a file that is called JPEG and is not: %v", err)
	}
	if len(leftovers(t, dir)) != 0 {
		t.Fatalf("a temporary file is left: %v", leftovers(t, dir))
	}
}

func TestALinkCannotTakeAWriteOutOfTheFolder(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "photos")
	outside := filepath.Join(tmp, "outside")
	secret := exiftest.JPEG(exiftest.Options{Date: "2019:07:01 12:00:00"})
	put(t, outside, "secret.jpg", secret)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.jpg"), filepath.Join(dir, "link.jpg")); err != nil {
		t.Skipf("no links here: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "linkdir")); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"link.jpg", "linkdir/secret.jpg"} {
		if _, err := SetPosition(dir, rel, 1, 2); err == nil {
			t.Errorf("%s was written", rel)
		}
	}
	got, _ := os.ReadFile(filepath.Join(outside, "secret.jpg"))
	if !bytes.Equal(got, secret) {
		t.Fatal("a file outside the folder was changed")
	}
}

func TestAFileThatChangesWhileItIsWrittenIsLeftAsItIs(t *testing.T) {
	dir := t.TempDir()
	original := exiftest.JPEG(exiftest.Options{Date: "2019:07:01 12:00:00"})
	p := put(t, dir, "a.jpg", original)
	changed := exiftest.JPEG(exiftest.Options{Date: "2020:01:01 00:00:00"})
	afterCheck = func() {
		_ = os.WriteFile(p, changed, 0o644)
		_ = os.Chtimes(p, taken.Add(time.Hour), taken.Add(time.Hour))
	}
	defer func() { afterCheck = nil }()

	if _, err := SetPosition(dir, "a.jpg", 1, 2); !errors.Is(err, ErrChanged) {
		t.Fatalf("%v", err)
	}
	got, _ := os.ReadFile(p)
	if !bytes.Equal(got, changed) {
		t.Fatal("the file that somebody else wrote was overwritten")
	}
	if len(leftovers(t, dir)) != 0 {
		t.Fatalf("a temporary file is left: %v", leftovers(t, dir))
	}
}

func TestAFileThatHasChangedSinceCannotBeGivenBack(t *testing.T) {
	dir := t.TempDir()
	original := exiftest.JPEG(exiftest.Options{Date: "2019:07:01 12:00:00"})
	p := put(t, dir, "a.jpg", original)
	back, err := SetPosition(dir, "a.jpg", 48.8566, 2.3522)
	if err != nil {
		t.Fatal(err)
	}
	// Somebody gave the file another position.
	if _, err := SetPosition(dir, "a.jpg", 10, 20); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(p)
	if err := Restore(dir, "a.jpg", back, 48.8566, 2.3522); !errors.Is(err, ErrChanged) {
		t.Fatalf("%v", err)
	}
	after, _ := os.ReadFile(p)
	if !bytes.Equal(before, after) {
		t.Fatal("the file was changed although it was not as it had been left")
	}
}

func TestAFolderThatCannotBeWrittenSaysSo(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder cannot be made read-only here, or the user may write everywhere")
	}
	dir := t.TempDir()
	original := exiftest.JPEG(exiftest.Options{Date: "2019:07:01 12:00:00"})
	p := put(t, dir, "sub/a.jpg", original)
	if err := os.Chmod(filepath.Dir(p), 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Dir(p), 0o755)
	if _, err := SetPosition(dir, "sub/a.jpg", 1, 2); !errors.Is(err, ErrNoAccess) {
		t.Fatalf("%v", err)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, original) {
		t.Fatal("the file was changed")
	}
}

func TestAFileOfTheMostThatCanBeWrittenIsRefused(t *testing.T) {
	dir := t.TempDir()
	p := put(t, dir, "big.jpg", exiftest.JPEG(exiftest.Options{Date: "2019:07:01 12:00:00"}))
	if err := os.Truncate(p, maxFile+10); err != nil { // a file that is longer than it can be: the rest of it is zeros
		t.Fatal(err)
	}
	if _, err := SetPosition(dir, "big.jpg", 1, 2); !errors.Is(err, ErrTooBig) {
		t.Fatalf("%v", err)
	}
}

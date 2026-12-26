package indexer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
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

func TestScanReportSaysWhatItReadAndWhatItKept(t *testing.T) {
	root := filepath.Join(t.TempDir(), "library")
	mtime := time.Date(2023, 3, 4, 5, 6, 7, 0, time.UTC)
	write(t, filepath.Join(root, "a.jpg"), exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09"}), mtime)
	write(t, filepath.Join(root, "b.jpg"), exiftest.JPEG(exiftest.Options{Date: "2024:05:07 07:08:09"}), mtime)
	write(t, filepath.Join(root, "clip.mp4"), []byte("not really a video"), mtime)

	first, err := ScanReport(context.Background(), "f", root, nil)
	if err != nil || len(first.Items) != 3 || first.Read != 3 || first.Reused != 0 || first.Unreadable != 0 {
		t.Fatalf("a first scan reads everything: %+v %v", first, err)
	}
	known := map[string]store.Photo{}
	for _, p := range first.Items {
		known[p.RelPath] = p
	}

	again, err := ScanReport(context.Background(), "f", root, known)
	if err != nil || len(again.Items) != 3 || again.Read != 0 || again.Reused != 3 {
		t.Fatalf("nothing changed, so nothing is read again: %+v %v", again, err)
	}

	write(t, filepath.Join(root, "b.jpg"), exiftest.JPEG(exiftest.Options{Date: "2020:01:01 00:00:00"}), mtime.Add(time.Minute))
	write(t, filepath.Join(root, "c.jpg"), exiftest.JPEG(exiftest.Options{Date: "2024:05:08 07:08:09"}), mtime)
	third, err := ScanReport(context.Background(), "f", root, known)
	if err != nil || len(third.Items) != 4 || third.Read != 2 || third.Reused != 2 {
		t.Fatalf("one changed and one new file are read, the two others are not: %+v %v", third, err)
	}
}

func TestScanReportRefusesAFolderThatMayNotBeRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file permissions do not stop this user")
	}
	root := filepath.Join(t.TempDir(), "library")
	write(t, filepath.Join(root, "a.jpg"), jpegBytes(t, 4, 4), time.Now())
	if err := os.Chmod(root, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	if _, err := ScanReport(context.Background(), "f", root, nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("a folder that may not be read must be an error, not an empty library: %v", err)
	}
}

func TestScanReportCountsTheSubFoldersItCouldNotRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file permissions do not stop this user")
	}
	root := filepath.Join(t.TempDir(), "library")
	write(t, filepath.Join(root, "a.jpg"), jpegBytes(t, 4, 4), time.Now())
	write(t, filepath.Join(root, "locked", "b.jpg"), jpegBytes(t, 4, 4), time.Now())
	locked := filepath.Join(root, "locked")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	got, err := ScanReport(context.Background(), "f", root, nil)
	if err != nil || len(got.Items) != 1 || got.Unreadable != 1 {
		t.Fatalf("the photo next to the locked folder is found, and the locked folder is counted: %+v %v", got, err)
	}
}

func TestScanStreamHandsOverWhatItFindsAFewAtATimeAndSaysHowFarItHasCome(t *testing.T) {
	root := filepath.Join(t.TempDir(), "library")
	mtime := time.Date(2023, 3, 4, 5, 6, 7, 0, time.UTC)
	for i := 0; i < 5; i++ {
		write(t, filepath.Join(root, fmt.Sprintf("p%d.jpg", i)), jpegBytes(t, 4, 4), mtime)
	}
	write(t, filepath.Join(root, "sub", "deep", "q.jpg"), jpegBytes(t, 4, 4), mtime)

	var batches [][]store.Photo
	var progress []Progress
	found, err := ScanStream(context.Background(), "f", root, nil, Options{BatchSize: 2}, func(b []store.Photo, p Progress) error {
		batches = append(batches, b)
		progress = append(progress, p)
		return nil
	})
	if err != nil || found.Items != 6 || found.Read != 6 || found.Reused != 0 || len(found.IDs) != 6 {
		t.Fatalf("everything was found and read: %+v %v", found, err)
	}
	if len(batches) < 3 {
		t.Fatalf("six new items in batches of two come in at least three batches, got %d", len(batches))
	}
	handedOver := map[string]bool{}
	for i, b := range batches {
		for _, p := range b {
			if handedOver[p.ID] {
				t.Fatalf("%s was handed over twice", p.RelPath)
			}
			handedOver[p.ID] = true
			if _, ok := found.IDs[p.ID]; !ok {
				t.Fatalf("%s is not among the ids that are on disk", p.RelPath)
			}
		}
		if i > 0 && progress[i].Items < progress[i-1].Items {
			t.Fatalf("progress must never go back: %+v", progress)
		}
	}
	if len(handedOver) != 6 || progress[len(progress)-1].Items != 6 {
		t.Fatalf("all six were handed over and the last progress says six: %d %+v", len(handedOver), progress[len(progress)-1])
	}
}

func TestScanStreamHandsOverOnlyWhatIsNewOrChanged(t *testing.T) {
	root := filepath.Join(t.TempDir(), "library")
	mtime := time.Date(2023, 3, 4, 5, 6, 7, 0, time.UTC)
	for _, n := range []string{"a.jpg", "b.jpg", "c.jpg"} {
		write(t, filepath.Join(root, n), exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09"}), mtime)
	}
	count := func(known map[string]store.Photo, all bool) (handed int, f Found) {
		f, err := ScanStream(context.Background(), "f", root, known, Options{All: all}, func(b []store.Photo, _ Progress) error {
			handed += len(b)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return handed, f
	}
	handed, first := count(nil, false)
	if handed != 3 || first.Read != 3 {
		t.Fatalf("the first scan hands over everything: %d %+v", handed, first)
	}
	all, _ := ScanWith(context.Background(), "f", root, nil)
	known := map[string]store.Photo{}
	for _, p := range all {
		known[p.RelPath] = p
	}

	handed, again := count(known, false)
	if handed != 0 || again.Items != 3 || again.Reused != 3 || again.Read != 0 || len(again.IDs) != 3 {
		t.Fatalf("nothing changed, so nothing is handed over, but all three are on disk: %d %+v", handed, again)
	}
	if handed, _ := count(known, true); handed != 3 {
		t.Fatalf("with All the unchanged items come too: %d", handed)
	}

	write(t, filepath.Join(root, "b.jpg"), exiftest.JPEG(exiftest.Options{Date: "2020:01:01 00:00:00"}), mtime.Add(time.Minute))
	handed, third := count(known, false)
	if handed != 1 || third.Read != 1 || third.Reused != 2 || len(third.IDs) != 3 {
		t.Fatalf("one file changed: %d %+v", handed, third)
	}
}

func TestScanStreamSaysHowFarItHasComeEvenWhenNothingIsNew(t *testing.T) {
	root := filepath.Join(t.TempDir(), "library")
	mtime := time.Date(2023, 3, 4, 5, 6, 7, 0, time.UTC)
	for i := 0; i < 5; i++ {
		write(t, filepath.Join(root, fmt.Sprintf("p%d.jpg", i)), jpegBytes(t, 4, 4), mtime)
	}
	all, _ := ScanWith(context.Background(), "f", root, nil)
	known := map[string]store.Photo{}
	for _, p := range all {
		known[p.RelPath] = p
	}
	var calls int
	var last Progress
	// With a time of one nanosecond, every item is a reason to say how far the scan has come.
	_, err := ScanStream(context.Background(), "f", root, known, Options{Every: time.Nanosecond}, func(b []store.Photo, p Progress) error {
		if len(b) != 0 {
			t.Fatalf("nothing is new, so the batches are empty: %d", len(b))
		}
		calls++
		last = p
		return nil
	})
	if err != nil || calls < 5 || last.Items != 5 || last.Reused != 5 {
		t.Fatalf("progress was reported %d times, the last said %+v: %v", calls, last, err)
	}
}

func TestScanStreamStopsAtOnceWhenTheCallerFails(t *testing.T) {
	root := filepath.Join(t.TempDir(), "library")
	write(t, filepath.Join(root, "a.jpg"), jpegBytes(t, 4, 4), time.Now())
	disk := errors.New("disk full")
	_, err := ScanStream(context.Background(), "f", root, nil, Options{}, func([]store.Photo, Progress) error { return disk })
	if !errors.Is(err, disk) {
		t.Fatalf("the error of the caller comes back: %v", err)
	}
}

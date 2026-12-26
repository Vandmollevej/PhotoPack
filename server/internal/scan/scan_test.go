package scan

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/exif/exiftest"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

type fixture struct {
	t       *testing.T
	ctx     context.Context
	cancel  context.CancelFunc
	st      *store.Store
	sc      *Scanner
	root    string
	mu      sync.Mutex
	logs    []string
	scanned int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st, err := store.Open(filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &fixture{t: t, ctx: ctx, cancel: cancel, st: st, root: filepath.Join(t.TempDir(), "photo")}
	if err := os.MkdirAll(f.root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := st.AddFolder(ctx, store.Folder{ID: "f1", Name: "Photo", RootPath: f.root}); err != nil {
		t.Fatal(err)
	}
	f.sc = New(ctx, st)
	f.sc.logf = func(format string, args ...any) {
		f.mu.Lock()
		defer f.mu.Unlock()
		line := strings.TrimSpace(sprintf(format, args...))
		f.logs = append(f.logs, line)
		if strings.HasPrefix(line, "scanned ") {
			f.scanned++
		}
	}
	return f
}

func sprintf(format string, args ...any) string { return fmtSprintf(format, args...) }

func (f *fixture) put(name, date string, mtime time.Time) {
	f.t.Helper()
	p := filepath.Join(f.root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, exiftest.JPEG(exiftest.Options{Date: date}), 0o644); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) names() []string {
	f.t.Helper()
	got, err := f.st.FolderPhotos(f.ctx, "f1")
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for name := range got {
		out = append(out, name)
	}
	sortStrings(out)
	return out
}

func (f *fixture) scan() {
	f.t.Helper()
	f.sc.Queue("f1")
	f.sc.Wait()
}

func (f *fixture) log() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.logs, "\n")
}

var mtime = time.Date(2023, 3, 4, 5, 6, 7, 0, time.UTC)

func TestAFolderIsReadIntoTheIndex(t *testing.T) {
	f := newFixture(t)
	f.put("a.jpg", "2024:05:06 07:08:09", mtime)
	f.put("2024/b.jpg", "2024:05:07 07:08:09", mtime)
	f.scan()
	if got := f.names(); strings.Join(got, ",") != "2024/b.jpg,a.jpg" {
		t.Fatalf("index: %v\n%s", got, f.log())
	}
	if v, _ := f.st.Meta(f.ctx, versionKey("f1")); v != "1" {
		t.Fatalf("the version of the index is noted: %q", v)
	}
	photos, _ := f.st.FolderPhotos(f.ctx, "f1")
	if photos["a.jpg"].TakenAt.Year() != 2024 {
		t.Fatalf("the date was read: %+v", photos["a.jpg"])
	}
}

func TestANewScanSeesNewAndRemovedFiles(t *testing.T) {
	f := newFixture(t)
	f.put("a.jpg", "2024:05:06 07:08:09", mtime)
	f.put("b.jpg", "2024:05:06 07:08:10", mtime)
	f.scan()
	if err := os.Remove(filepath.Join(f.root, "b.jpg")); err != nil {
		t.Fatal(err)
	}
	f.put("c.jpg", "2024:05:06 07:08:11", mtime)
	f.scan()
	if got := strings.Join(f.names(), ","); got != "a.jpg,c.jpg" {
		t.Fatalf("index: %s", got)
	}
}

func TestAFolderThatLooksEmptyOrCannotBeReadNeverWipesTheIndex(t *testing.T) {
	f := newFixture(t)
	f.put("a.jpg", "2024:05:06 07:08:09", mtime)
	f.put("b.jpg", "2024:05:06 07:08:10", mtime)
	f.scan()

	// An unmounted share: the folder is there, but empty.
	for _, n := range []string{"a.jpg", "b.jpg"} {
		if err := os.Remove(filepath.Join(f.root, n)); err != nil {
			t.Fatal(err)
		}
	}
	f.scan()
	if got := strings.Join(f.names(), ","); got != "a.jpg,b.jpg" {
		t.Fatalf("an empty-looking folder must not wipe the index: %s", got)
	}
	if !strings.Contains(f.log(), "looks empty") {
		t.Fatalf("the log should say why:\n%s", f.log())
	}

	// A share that is gone altogether.
	if err := os.RemoveAll(f.root); err != nil {
		t.Fatal(err)
	}
	f.scan()
	if got := strings.Join(f.names(), ","); got != "a.jpg,b.jpg" {
		t.Fatalf("a missing folder must not wipe the index: %s", got)
	}
	if !strings.Contains(f.log(), "could not be read") {
		t.Fatalf("the log should say why:\n%s", f.log())
	}

	// When it comes back with something in it, the index follows.
	f.put("c.jpg", "2024:05:06 07:08:11", mtime)
	f.scan()
	if got := strings.Join(f.names(), ","); got != "c.jpg" {
		t.Fatalf("the index follows when the folder is back: %s", got)
	}
}

func TestAnEmptyFolderThatNeverHadPhotosIsFine(t *testing.T) {
	f := newFixture(t)
	f.scan()
	if len(f.names()) != 0 || !strings.Contains(f.log(), "scanned") {
		t.Fatalf("%v\n%s", f.names(), f.log())
	}
}

func TestAskingManyTimesWhileWaitingScansOnceMore(t *testing.T) {
	f := newFixture(t)
	f.put("a.jpg", "2024:05:06 07:08:09", mtime)
	f.sc.sem <- struct{}{} // hold the only place, so the first scan has to wait
	f.sc.Queue("f1")
	for i := 0; i < 10; i++ {
		f.sc.Queue("f1")
	}
	f.put("b.jpg", "2024:05:06 07:08:10", mtime)
	<-f.sc.sem
	f.sc.Wait()
	f.mu.Lock()
	n := f.scanned
	f.mu.Unlock()
	if n != 2 {
		t.Fatalf("eleven requests should give one scan and one more, got %d\n%s", n, f.log())
	}
	if got := strings.Join(f.names(), ","); got != "a.jpg,b.jpg" {
		t.Fatalf("index: %s", got)
	}
}

func TestAnIndexFromAnotherVersionIsReadAgainInFull(t *testing.T) {
	f := newFixture(t)
	f.put("a.jpg", "2024:05:06 07:08:09", mtime)
	f.scan()

	// Same size and same time, but another date inside: only a full read finds out.
	f.put("a.jpg", "2020:01:01 00:00:00", mtime)
	f.scan()
	photos, _ := f.st.FolderPhotos(f.ctx, "f1")
	if photos["a.jpg"].TakenAt.Year() != 2024 {
		t.Fatalf("an unchanged file is not read again: %+v", photos["a.jpg"])
	}

	if err := f.st.SetMeta(f.ctx, versionKey("f1"), "0"); err != nil {
		t.Fatal(err)
	}
	f.scan()
	photos, _ = f.st.FolderPhotos(f.ctx, "f1")
	if photos["a.jpg"].TakenAt.Year() != 2020 {
		t.Fatalf("another version means everything is read again: %+v", photos["a.jpg"])
	}
}

func TestStoppingTheContextStopsTheScans(t *testing.T) {
	f := newFixture(t)
	f.put("a.jpg", "2024:05:06 07:08:09", mtime)
	f.cancel()
	done := make(chan struct{})
	go func() {
		f.sc.Queue("f1")
		f.sc.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the scan did not stop")
	}
}

func fmtSprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }

func sortStrings(s []string) { sort.Strings(s) }

func onlyStatus(t *testing.T, sc *Scanner) Status {
	t.Helper()
	got := sc.Statuses()
	if len(got) != 1 {
		t.Fatalf("one folder has been asked for: %+v", got)
	}
	return got[0]
}

func TestTheStatusSaysHowEachReadingWent(t *testing.T) {
	f := newFixture(t)
	f.put("a.jpg", "2024:05:06 07:08:09", mtime)
	f.put("b.jpg", "2024:05:06 07:08:10", mtime)
	if got := f.sc.Statuses(); len(got) != 0 {
		t.Fatalf("nothing has been asked for yet: %+v", got)
	}

	f.scan()
	st := onlyStatus(t, f.sc)
	if st.FolderID != "f1" || st.State != Done || st.Items != 2 || st.Read != 2 || st.Reused != 0 || st.Unreadable != 0 || st.Error != "" || st.StartedAt.IsZero() {
		t.Fatalf("the first reading reads everything: %+v", st)
	}

	// Nothing changed: nothing is read again.
	f.scan()
	st = onlyStatus(t, f.sc)
	if st.State != Done || st.Items != 2 || st.Read != 0 || st.Reused != 2 {
		t.Fatalf("an unchanged folder is not read again: %+v", st)
	}

	// The folder is gone: the reading fails and says why, and what the last finished reading found stays as it was.
	if err := os.RemoveAll(f.root); err != nil {
		t.Fatal(err)
	}
	f.scan()
	st = onlyStatus(t, f.sc)
	if st.State != Failed || !strings.Contains(st.Error, "could not be read") || st.Items != 2 {
		t.Fatalf("a folder that is gone is a failure: %+v", st)
	}

	// Back again with something in it: done again, and the error is gone.
	f.put("c.jpg", "2024:05:06 07:08:11", mtime)
	f.scan()
	st = onlyStatus(t, f.sc)
	if st.State != Done || st.Error != "" || st.Items != 1 || st.Read != 1 {
		t.Fatalf("a folder that is back is done: %+v", st)
	}
}

func TestAFolderThatLooksEmptyButHadPhotosIsSaidToHaveFailed(t *testing.T) {
	f := newFixture(t)
	f.put("a.jpg", "2024:05:06 07:08:09", mtime)
	f.scan()
	if err := os.Remove(filepath.Join(f.root, "a.jpg")); err != nil {
		t.Fatal(err)
	}
	f.scan()
	st := onlyStatus(t, f.sc)
	if st.State != Failed || !strings.Contains(st.Error, "looks empty") || st.Items != 1 {
		t.Fatalf("an empty-looking folder is said to have failed, with the index as it was: %+v", st)
	}
}

func TestAFolderThatIsQueuedIsWaiting(t *testing.T) {
	f := newFixture(t)
	f.put("a.jpg", "2024:05:06 07:08:09", mtime)
	f.sc.sem <- struct{}{} // hold the only place, so the reading has to wait
	f.sc.Queue("f1")
	if st := onlyStatus(t, f.sc); st.State != Waiting {
		t.Fatalf("a queued folder is waiting: %+v", st)
	}
	<-f.sc.sem
	f.sc.Wait()
	if st := onlyStatus(t, f.sc); st.State != Done || st.Items != 1 {
		t.Fatalf("and then it is done: %+v", st)
	}
}

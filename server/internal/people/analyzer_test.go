package people

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/facecv"
	"github.com/Vandmollevej/PhotoPack/server/internal/indexer"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// fakeEngine finds one face in every picture: its description depends on the red value of the pixel at (1, 1), so a
// picture is "a photo of person 10" or "of person 20" as the test paints it. It stands in for the real models.
type fakeEngine struct {
	calls atomic.Int64
	fail  bool
}

func (f *fakeEngine) Analyze(img image.Image, orientation int) (*facecv.Analysis, error) {
	f.calls.Add(1)
	if f.fail {
		return nil, os.ErrInvalid
	}
	b := img.Bounds()
	r, g, _, _ := img.At(b.Min.X+1, b.Min.Y+1).RGBA()
	who, noise := int(r>>8), int(g>>8)
	return &facecv.Analysis{
		Width: b.Dx(), Height: b.Dy(),
		Faces: []facecv.Face{{X: 4, Y: 4, W: float32(b.Dx() - 8), H: float32(b.Dy() - 8), Score: 0.97, Embedding: at(who, 100+noise%20, 0.95)}},
	}, nil
}

func writePNG(t *testing.T, path string, who, noise uint8) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			img.SetRGBA(x, y, color.RGBA{R: who, G: noise, B: 80, A: 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

type library struct {
	st     *store.Store
	folder store.Folder
	root   string
}

func (l library) Folders(ctx context.Context) ([]store.Folder, error) { return l.st.Folders(ctx) }
func (l library) FolderPhotos(ctx context.Context, id string) (map[string]store.Photo, error) {
	return l.st.FolderPhotos(ctx, id)
}

// rescan reads the folder into the index, as the scanner of the server does.
func (l library) rescan(t *testing.T) {
	t.Helper()
	items, err := indexer.Scan(l.folder.ID, l.root)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.st.ReplaceFolderPhotos(context.Background(), l.folder.ID, items); err != nil {
		t.Fatal(err)
	}
}

func newLibrary(t *testing.T) library {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	root := t.TempDir()
	folder := store.Folder{ID: "folder-1", Name: "made up", RootPath: root}
	if err := st.AddFolder(context.Background(), folder); err != nil {
		t.Fatal(err)
	}
	return library{st: st, folder: folder, root: root}
}

func TestTheJobReadsPhotosGroupsFacesAndKeepsTheirPictures(t *testing.T) {
	lib := newLibrary(t)
	writePNG(t, filepath.Join(lib.root, "a1.png"), 10, 1)
	writePNG(t, filepath.Join(lib.root, "a2.png"), 10, 2)
	writePNG(t, filepath.Join(lib.root, "b1.png"), 20, 3)
	if err := os.WriteFile(filepath.Join(lib.root, "broken.jpg"), []byte("this is not a picture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib.root, "iphone.heic"), []byte("not decodable yet"), 0o600); err != nil {
		t.Fatal(err)
	}
	lib.rescan(t)

	e := newEnv(t)
	eng := &fakeEngine{}
	job := NewAnalyzer(e.svc, lib, eng, AnalyzerOptions{Workers: 2, CropDir: e.svc.CropDir()})
	ctx := context.Background()

	// Switched off: nothing is read.
	job.cycle(ctx)
	if eng.calls.Load() != 0 || job.State(ctx) != StateOff {
		t.Fatalf("switched off: %d calls, state %s", eng.calls.Load(), job.State(ctx))
	}
	// Switched on, but no folder has a mode: nothing is read.
	if err := e.svc.SetEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	job.cycle(ctx)
	if eng.calls.Load() != 0 || job.State(ctx) != StateOff {
		t.Fatalf("no folder on: %d calls, state %s", eng.calls.Load(), job.State(ctx))
	}
	if err := e.svc.SetFolderMode(ctx, lib.folder.ID, ModeGlobal); err != nil {
		t.Fatal(err)
	}

	job.cycle(ctx)
	// Three photos and the broken one are read; the HEIC picture is not one that can be read.
	if got := eng.calls.Load(); got != 3 {
		t.Fatalf("the engine was asked %d times, want 3 (the broken file never reaches it)", got)
	}
	if p := job.Progress()[lib.folder.ID]; p.Total != 4 || p.Done != 4 {
		t.Errorf("progress %+v, want 4 of 4", p)
	}
	if job.State(ctx) != StateIdle {
		t.Errorf("state %s", job.State(ctx))
	}
	readable := []string{lib.folder.ID}
	groups, err := e.svc.People(ctx, readable, PeopleQuery{MinPhotos: 1})
	if err != nil || len(groups) != 2 || groups[0].Faces != 2 || groups[1].Faces != 1 {
		t.Fatalf("groups: %+v %v", groups, err)
	}
	// Every face has its small picture on disk, and it is a JPEG.
	for _, g := range groups {
		data, err := os.ReadFile(CropPath(e.svc.CropDir(), g.CoverFace))
		if err != nil || len(data) < 100 || data[0] != 0xff || data[1] != 0xd8 {
			t.Errorf("the picture of the face %s: %d bytes, %v", g.CoverFace, len(data), err)
		}
	}
	// A photo that could not be read is noted with the reason and is not tried again.
	done, err := e.svc.analyzedPhotos(ctx, lib.folder.ID)
	if err != nil || len(done) != 4 {
		t.Fatalf("done: %v %v", done, err)
	}
	var withError int
	if err := e.svc.db.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM analyzed WHERE error != ''`).Scan(&withError); err != nil || withError != 1 {
		t.Errorf("photos with an error: %d %v", withError, err)
	}

	// Again: nothing has changed, so nothing is read.
	job.cycle(ctx)
	if got := eng.calls.Load(); got != 3 {
		t.Errorf("a second reading asked the engine again: %d calls", got)
	}

	// One photo is changed, one is new, one is gone.
	time.Sleep(1100 * time.Millisecond) // the index keeps whole seconds
	writePNG(t, filepath.Join(lib.root, "a1.png"), 20, 4)
	writePNG(t, filepath.Join(lib.root, "b2.png"), 20, 5)
	if err := os.Remove(filepath.Join(lib.root, "a2.png")); err != nil {
		t.Fatal(err)
	}
	lib.rescan(t)
	job.cycle(ctx)
	if got := eng.calls.Load(); got != 5 {
		t.Errorf("the changed and the new photo must be read, and no other: %d calls", got)
	}
	groups, err = e.svc.People(ctx, readable, PeopleQuery{MinPhotos: 1})
	if err != nil || len(groups) != 1 || groups[0].Faces != 3 {
		t.Errorf("after the change all three faces are person 20: %+v %v", groups, err)
	}
	faces, _, _, _ := e.svc.Counts(ctx, readable)
	if faces != 3 {
		t.Errorf("the face of the photo that is gone must be forgotten: %d faces", faces)
	}
}

func TestAPausedOrSwitchedOffJobReadsNothing(t *testing.T) {
	lib := newLibrary(t)
	writePNG(t, filepath.Join(lib.root, "a1.png"), 10, 1)
	lib.rescan(t)
	e := newEnv(t)
	eng := &fakeEngine{}
	job := NewAnalyzer(e.svc, lib, eng, AnalyzerOptions{Workers: 1, CropDir: e.svc.CropDir()})
	ctx := context.Background()
	if err := e.svc.SetEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetFolderMode(ctx, lib.folder.ID, ModeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetPaused(ctx, true); err != nil {
		t.Fatal(err)
	}
	if job.State(ctx) != StatePaused {
		t.Errorf("state %s", job.State(ctx))
	}
	short, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
	defer cancel()
	job.cycle(short) // waits while paused, and stops when the program stops
	if eng.calls.Load() != 0 {
		t.Fatalf("a paused job read %d photos", eng.calls.Load())
	}
	// Resumed, it goes on.
	if err := e.svc.SetPaused(ctx, false); err != nil {
		t.Fatal(err)
	}
	job.cycle(ctx)
	if eng.calls.Load() != 1 {
		t.Errorf("the resumed job read %d photos, want 1", eng.calls.Load())
	}
}

func TestTheJobWaitsForTheModelsAndNotesNothingUntilTheyAreHere(t *testing.T) {
	lib := newLibrary(t)
	writePNG(t, filepath.Join(lib.root, "a1.png"), 10, 1)
	lib.rescan(t)
	e := newEnv(t)
	job := NewAnalyzer(e.svc, lib, nil, AnalyzerOptions{Workers: 1, CropDir: e.svc.CropDir()}) // the models are not here
	ctx := context.Background()
	if job.State(ctx) != StateOff {
		t.Fatalf("switched off, the state is %s", job.State(ctx))
	}
	_ = e.svc.SetEnabled(ctx, true)
	_ = e.svc.SetFolderMode(ctx, lib.folder.ID, ModeGlobal)
	if job.State(ctx) != StatePreparing {
		t.Fatalf("switched on without the models, the state is %s, want preparing", job.State(ctx))
	}
	job.cycle(ctx)
	if done, err := e.svc.analyzedPhotos(ctx, lib.folder.ID); err != nil || len(done) != 0 {
		t.Fatalf("a photo was noted as read without the models: %v %v", done, err)
	}

	eng := &fakeEngine{}
	job.SetEngine(eng) // the models have been fetched
	if job.State(ctx) != StateIdle {
		t.Errorf("with the models the state is %s", job.State(ctx))
	}
	job.cycle(ctx)
	if eng.calls.Load() != 1 {
		t.Errorf("the photo must be read once the models are here: %d calls", eng.calls.Load())
	}
	if faces, _, _, _ := e.svc.Counts(ctx, []string{lib.folder.ID}); faces != 1 {
		t.Errorf("faces: %d", faces)
	}
}

func TestAPhotoWhereFacesCannotBeLookedForIsNotTriedAgain(t *testing.T) {
	lib := newLibrary(t)
	writePNG(t, filepath.Join(lib.root, "a1.png"), 10, 1)
	lib.rescan(t)
	e := newEnv(t)
	eng := &fakeEngine{fail: true}
	job := NewAnalyzer(e.svc, lib, eng, AnalyzerOptions{Workers: 1, CropDir: e.svc.CropDir()})
	ctx := context.Background()
	_ = e.svc.SetEnabled(ctx, true)
	_ = e.svc.SetFolderMode(ctx, lib.folder.ID, ModeGlobal)
	job.cycle(ctx)
	job.cycle(ctx)
	if eng.calls.Load() != 1 {
		t.Errorf("a photo that failed must not be tried every time: %d calls", eng.calls.Load())
	}
	if faces, _, _, _ := e.svc.Counts(ctx, []string{lib.folder.ID}); faces != 0 {
		t.Errorf("faces: %d", faces)
	}
}

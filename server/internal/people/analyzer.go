package people

import (
	"context"
	"errors"
	"image"
	_ "image/gif"  // register the decoders that image.Decode needs
	_ "image/jpeg" // register the decoders that image.Decode needs
	_ "image/png"  // register the decoders that image.Decode needs
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "golang.org/x/image/tiff" // register the decoders that image.Decode needs
	_ "golang.org/x/image/webp" // register the decoders that image.Decode needs

	"github.com/Vandmollevej/PhotoPack/server/internal/exif"
	"github.com/Vandmollevej/PhotoPack/server/internal/facecv"
	"github.com/Vandmollevej/PhotoPack/server/internal/pathsafe"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// Library is where the photos are: the attached folders, and what the index holds of each. *store.Store is one.
type Library interface {
	Folders(ctx context.Context) ([]store.Folder, error)
	FolderPhotos(ctx context.Context, folderID string) (map[string]store.Photo, error)
}

// Engine finds the faces in a picture. *facecv.Engine is one; the tests use a made-up one.
type Engine interface {
	Analyze(img image.Image, orientation int) (*facecv.Analysis, error)
}

// State is what the background job is doing.
type State string

const (
	// StateOff means face recognition is switched off (or no folder has it switched on).
	StateOff State = "off"
	// StatePaused means an administrator has paused the job.
	StatePaused State = "paused"
	// StateWorking means photos are being read now.
	StateWorking State = "working"
	// StateIdle means every photo that is to be read has been read.
	StateIdle State = "idle"
	// StatePreparing means face recognition is on, but the models are not here yet (they are being fetched, or could not be):
	// no photo is read until they are.
	StatePreparing State = "preparing"
)

// Progress is how far the reading of a folder has come: its photos that can be read for faces, and how many are done.
type Progress struct {
	Total, Done int
}

// AnalyzerOptions tune the background job. Zero values mean the defaults.
type AnalyzerOptions struct {
	Workers  int           // photos read at the same time (default 2)
	Interval time.Duration // how often the folders are looked at again (default 10 minutes)
	CropDir  string        // where the small pictures of the faces are kept ("" keeps none)
	CropSize int           // their side in pixels (default 192)
	// LowPriority is called once in every worker, on the thread that does the work, to let the operating system give
	// the processor to everything else first. May be nil.
	LowPriority func()
	// Logf receives short notes. They hold counts and never anything about a face or a person.
	Logf func(format string, args ...any)
}

// Analyzer reads the photos in the background, one folder after the other, and hands what it finds to the Service. It
// runs only for folders that have a mode, only when an administrator has switched face recognition on, and not while
// it is paused. It is meant to be slow and polite: a few photos at a time, each on a thread of low priority.
type Analyzer struct {
	svc *Service
	lib Library
	opt AnalyzerOptions

	engMu sync.RWMutex
	eng   Engine // nil until the models are here (SetEngine)

	kick     chan struct{}
	mu       sync.Mutex
	progress map[string]Progress
	working  atomic.Bool
}

// NewAnalyzer creates the job. eng may be nil: the models are then handed over later, with SetEngine.
func NewAnalyzer(svc *Service, lib Library, eng Engine, opt AnalyzerOptions) *Analyzer {
	if opt.Workers <= 0 {
		opt.Workers = 2
	}
	if opt.Interval <= 0 {
		opt.Interval = 10 * time.Minute
	}
	if opt.CropSize <= 0 {
		opt.CropSize = 192
	}
	if opt.Logf == nil {
		opt.Logf = func(string, ...any) {}
	}
	if opt.CropDir != "" {
		svc.SetCropDir(opt.CropDir)
	}
	return &Analyzer{svc: svc, lib: lib, eng: eng, opt: opt, kick: make(chan struct{}, 1), progress: map[string]Progress{}}
}

// SetEngine hands the job the models, when they have been fetched and loaded (NewAnalyzer may be given none). Until then no
// photo is read, and State says StatePreparing.
func (a *Analyzer) SetEngine(eng Engine) {
	a.engMu.Lock()
	a.eng = eng
	a.engMu.Unlock()
}

func (a *Analyzer) engine() Engine {
	a.engMu.RLock()
	defer a.engMu.RUnlock()
	return a.eng
}

// Kick asks the job to look at the folders now (after a setting changed).
func (a *Analyzer) Kick() {
	select {
	case a.kick <- struct{}{}:
	default:
	}
}

// Run works until the context ends: it looks at the folders now and again every interval, or when kicked.
func (a *Analyzer) Run(ctx context.Context) {
	for {
		a.cycle(ctx)
		select {
		case <-ctx.Done():
			return
		case <-a.kick:
		case <-time.After(a.opt.Interval):
		}
	}
}

// State says what the job is doing.
func (a *Analyzer) State(ctx context.Context) State {
	if on, _ := a.svc.Enabled(ctx); !on {
		return StateOff
	}
	if modes, err := a.svc.db.FolderModes(ctx); err == nil && len(modes) == 0 {
		return StateOff
	}
	if paused, _ := a.svc.Paused(ctx); paused {
		return StatePaused
	}
	if a.engine() == nil {
		return StatePreparing
	}
	if a.working.Load() {
		return StateWorking
	}
	return StateIdle
}

// Progress says how far each folder has come.
func (a *Analyzer) Progress() map[string]Progress {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make(map[string]Progress, len(a.progress))
	for k, v := range a.progress {
		out[k] = v
	}
	return out
}

func (a *Analyzer) setProgress(folderID string, p Progress) {
	a.mu.Lock()
	a.progress[folderID] = p
	a.mu.Unlock()
}

func (a *Analyzer) bump(folderID string) {
	a.mu.Lock()
	p := a.progress[folderID]
	p.Done++
	a.progress[folderID] = p
	a.mu.Unlock()
}

// readable are the kinds of picture that the decoders know (HEIC and RAW are not among them yet).
var readable = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".tif": true, ".tiff": true}

func analyzable(p store.Photo) bool {
	return (p.Media == "photo" || p.Media == "live") && readable[strings.ToLower(path.Ext(p.RelPath))]
}

type job struct {
	folder store.Folder
	scope  string
	photo  store.Photo
}

// cycle looks at every folder with a mode once.
func (a *Analyzer) cycle(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	if on, err := a.svc.Enabled(ctx); err != nil || !on {
		return
	}
	if a.engine() == nil {
		return // the models are not here yet; SetEngine and Kick bring the job back
	}
	modes, err := a.svc.db.FolderModes(ctx)
	if err != nil || len(modes) == 0 {
		return
	}
	folders, err := a.lib.Folders(ctx)
	if err != nil {
		a.opt.Logf("faces: could not list the folders: %v", err)
		return
	}
	for _, folder := range folders {
		mode, ok := modes[folder.ID]
		if !ok {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		a.folder(ctx, folder, scopeFor(folder.ID, mode))
	}
}

func (a *Analyzer) folder(ctx context.Context, folder store.Folder, scope string) {
	photos, err := a.lib.FolderPhotos(ctx, folder.ID)
	if err != nil {
		a.opt.Logf("faces: could not read the index of a folder: %v", err)
		return
	}
	done, err := a.svc.analyzedPhotos(ctx, folder.ID)
	if err != nil {
		a.opt.Logf("faces: could not read what was done: %v", err)
		return
	}

	var todo []job
	total := 0
	present := make(map[string]bool, len(photos))
	for _, p := range photos {
		present[p.ID] = true
		if !analyzable(p) {
			continue
		}
		total++
		if row, ok := done[p.ID]; ok && row.size == p.Size && row.mtime == p.ModTime.Unix() && row.model == facecv.ModelVersion {
			continue
		}
		todo = append(todo, job{folder: folder, scope: scope, photo: p})
	}
	a.setProgress(folder.ID, Progress{Total: total, Done: total - len(todo)})

	// What was found in photos that are gone is forgotten, but only when the index looks whole: a folder that was read
	// in part (or not at all) must not make the program forget its work.
	if len(photos) > 0 && len(done) > 0 {
		var gone []string
		for id := range done {
			if !present[id] {
				gone = append(gone, id)
			}
		}
		if len(gone)*2 < len(done) && len(gone) > 0 {
			if err := a.svc.Forget(ctx, gone); err != nil {
				a.opt.Logf("faces: could not forget photos that are gone: %v", err)
			}
		}
	}
	if len(todo) == 0 {
		return
	}
	// The newest first: what was taken lately is what people look for.
	sort.Slice(todo, func(i, j int) bool {
		if !todo[i].photo.TakenAt.Equal(todo[j].photo.TakenAt) {
			return todo[i].photo.TakenAt.After(todo[j].photo.TakenAt)
		}
		return todo[i].photo.ID > todo[j].photo.ID
	})

	a.working.Store(true)
	defer a.working.Store(false)
	jobs := make(chan job)
	var wg sync.WaitGroup
	var count atomic.Int64
	for i := 0; i < a.opt.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// This goroutine keeps its thread, so what the thread is told about its priority holds for all the work.
			runtime.LockOSThread()
			if a.opt.LowPriority != nil {
				a.opt.LowPriority()
			}
			for j := range jobs {
				if !a.waitWhilePaused(ctx) {
					return
				}
				a.process(ctx, j)
				a.bump(j.folder.ID)
				if n := count.Add(1); n%100 == 0 {
					if err := a.svc.Consolidate(ctx); err != nil && ctx.Err() == nil {
						a.opt.Logf("faces: could not join groups: %v", err)
					}
				}
			}
		}()
	}
feed:
	for _, j := range todo {
		select {
		case jobs <- j:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	if err := a.svc.Consolidate(ctx); err != nil && ctx.Err() == nil {
		a.opt.Logf("faces: could not join groups: %v", err)
	}
	a.opt.Logf("faces: read %d photos of a folder", count.Load())
}

// waitWhilePaused returns true when the work may go on, and false when the program is stopping. While face recognition is
// paused or switched off it waits.
func (a *Analyzer) waitWhilePaused(ctx context.Context) bool {
	for {
		if ctx.Err() != nil {
			return false
		}
		on, err1 := a.svc.Enabled(ctx)
		paused, err2 := a.svc.Paused(ctx)
		if err1 == nil && err2 == nil && on && !paused {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(2 * time.Second):
		}
	}
}

// process reads one photo and stores what is in it. A photo that cannot be read is noted as read with the reason, so it is
// not tried again until the file changes.
func (a *Analyzer) process(ctx context.Context, j job) {
	eng := a.engine()
	if eng == nil {
		return // not read, and not noted as read: the models are not here
	}
	rec := Recording{
		PhotoID: j.photo.ID, FolderID: j.folder.ID, Scope: j.scope,
		TakenAt: j.photo.TakenAt, Size: j.photo.Size, ModTime: j.photo.ModTime,
	}
	img, orientation, why := a.load(j)
	var analysis *facecv.Analysis
	if why == "" {
		var err error
		analysis, err = eng.Analyze(img, orientation)
		switch {
		case errors.Is(err, facecv.ErrTooLarge):
			why = "the picture is too large"
		case err != nil:
			why = "faces could not be looked for in the picture"
		}
	}
	if why != "" {
		rec.Error = why
	} else {
		rec.Width, rec.Height, rec.Faces = analysis.Width, analysis.Height, analysis.Faces
	}
	ids, err := a.svc.Record(ctx, rec)
	if err != nil {
		if ctx.Err() == nil {
			a.opt.Logf("faces: could not save what was found in a photo: %v", err)
		}
		return
	}
	if a.opt.CropDir == "" || why != "" {
		return
	}
	for i, id := range ids {
		if id == "" {
			continue
		}
		data, err := facecv.CropJPEG(img, orientation, rec.Faces[i], a.opt.CropSize)
		if err == nil {
			err = writeFileAtomic(CropPath(a.opt.CropDir, id), data)
		}
		if err != nil {
			a.opt.Logf("faces: could not keep the picture of a face: %v", err)
		}
	}
}

// load opens and decodes a photo. why says what was wrong when it could not be done.
func (a *Analyzer) load(j job) (img image.Image, orientation int, why string) {
	f, err := pathsafe.Open(j.folder.RootPath, j.photo.RelPath)
	if err != nil {
		return nil, 1, "the file could not be opened"
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, 1, "the picture could not be read"
	}
	if cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > 120_000_000 {
		return nil, 1, "the picture is too large"
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, 1, "the file could not be read"
	}
	img, _, err = image.Decode(f)
	if err != nil {
		return nil, 1, "the picture could not be decoded"
	}
	orientation = 1
	if ext := strings.ToLower(path.Ext(j.photo.RelPath)); ext == ".jpg" || ext == ".jpeg" {
		if info, err := f.Stat(); err == nil {
			if x, ok := exif.Read(f, info.Size()); ok && x.Orientation >= 1 && x.Orientation <= 8 {
				orientation = x.Orientation
			}
		}
	}
	return img, orientation, ""
}

// CropPath is where the small picture of a face is kept.
func CropPath(dir, faceID string) string {
	if len(faceID) < 2 {
		return filepath.Join(dir, "__", faceID+".jpg")
	}
	return filepath.Join(dir, faceID[:2], faceID+".jpg")
}

func writeFileAtomic(dest string, data []byte) error {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		if werr != nil {
			return werr
		}
		return cerr
	}
	if err := os.Rename(tmp.Name(), dest); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// Package scan keeps the photo index of every attached folder up to date, in the background.
package scan

import (
	"context"
	"log"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/indexer"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// State is where the reading of a folder stands.
type State string

const (
	// Waiting means the folder is queued and is not being read yet.
	Waiting State = "waiting"
	// Reading means the folder is being read now.
	Reading State = "reading"
	// Done means the last reading finished, and the index follows the folder.
	Done State = "done"
	// Failed means the last reading could not be done, and the index was left as it was.
	Failed State = "failed"
)

// Status tells how the last reading of a folder went, or how far the one that is running has come. The administrator
// who sets PhotoPack up sees it: a folder that cannot be read, or a first reading that takes long, would otherwise only
// show as photos that do not come.
type Status struct {
	FolderID   string
	State      State
	Items      int       // what the reading has found so far, or all of it when it is done
	Read       int       // of those, how many were new or changed, and so read from the file
	Reused     int       // and how many were unchanged, and so not read again
	Unreadable int       // sub-folders that could not be read, whose photos are missing
	StartedAt  time.Time // when the reading that is running, or the last one, began
	Seconds    float64   // how long the reading has taken so far, or took in all
	Error      string    // why the last reading failed
}

// Scanner reads the attached folders, one at a time, and updates the index.
type Scanner struct {
	ctx    context.Context
	store  *store.Store
	sem    chan struct{} // only one folder is read at a time: a NAS has little to spare
	mu     sync.Mutex
	jobs   map[string]*job   // the folders that are waiting to be read, or are being read
	status map[string]Status // how the last reading of each folder went
	wg     sync.WaitGroup
	logf   func(format string, args ...any)

	opt        indexer.Options                  // how often a reading saves what it has found (the defaults do for the NAS)
	afterBatch func(folderID string, saved int) // for tests: called after each batch has been saved

	places        Places // makes the country and the city of a position; nil means that no place is made
	placesVersion int    // the version of the data that places is made from
}

type job struct {
	again bool // the folder was asked for once more while it was waiting or being read
}

// New creates a scanner. Cancelling ctx stops the scans that are running.
func New(ctx context.Context, st *store.Store) *Scanner {
	return &Scanner{
		ctx:    ctx,
		store:  st,
		sem:    make(chan struct{}, 1),
		jobs:   map[string]*job{},
		status: map[string]Status{},
		logf:   log.Printf,
	}
}

// Queue reads a folder in the background. If the folder is already waiting or being read, it is read once more
// afterwards, no matter how many times it is asked for: the answer is always as new as the last call.
func (s *Scanner) Queue(folderID string) {
	s.mu.Lock()
	if j := s.jobs[folderID]; j != nil {
		j.again = true
		s.mu.Unlock()
		return
	}
	s.jobs[folderID] = &job{}
	if st := s.status[folderID]; st.State != Reading {
		st.FolderID, st.State = folderID, Waiting
		s.status[folderID] = st
	}
	s.wg.Add(1)
	s.mu.Unlock()
	go s.run(folderID)
}

// QueueAll reads every attached folder.
func (s *Scanner) QueueAll() {
	folders, err := s.store.Folders(s.ctx)
	if err != nil {
		s.logf("scan: could not list the folders: %v", err)
		return
	}
	for _, f := range folders {
		s.Queue(f.ID)
	}
}

// Run reads every folder now and again every interval, until the context ends.
func (s *Scanner) Run(interval time.Duration) {
	s.QueueAll()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			s.QueueAll()
		case <-s.ctx.Done():
			return
		}
	}
}

// Wait returns when no scan is waiting or running.
func (s *Scanner) Wait() { s.wg.Wait() }

// Statuses says how the last reading of every folder that has been asked for went, ordered by folder id.
func (s *Scanner) Statuses() []Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Status, 0, len(s.status))
	for _, st := range s.status {
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FolderID < out[j].FolderID })
	return out
}

func (s *Scanner) update(folderID string, change func(*Status)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status[folderID]
	st.FolderID = folderID
	change(&st)
	s.status[folderID] = st
}

// fail notes that a reading could not be done. The numbers say how far it came. Nothing is removed from the index, and
// what the reading had saved before it failed stays in it.
func (s *Scanner) fail(folderID string, started time.Time, why string) {
	s.update(folderID, func(st *Status) {
		st.State, st.StartedAt, st.Seconds, st.Error = Failed, started, time.Since(started).Seconds(), why
	})
}

func (s *Scanner) run(folderID string) {
	defer s.wg.Done()
	for {
		s.scanOnce(folderID)
		s.mu.Lock()
		j := s.jobs[folderID]
		if j.again && s.ctx.Err() == nil {
			j.again = false
			s.mu.Unlock()
			continue
		}
		delete(s.jobs, folderID)
		s.mu.Unlock()
		return
	}
}

func versionKey(folderID string) string { return "index_version:" + folderID }

func (s *Scanner) scanOnce(folderID string) {
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-s.ctx.Done():
		return
	}
	started := time.Now()
	folder, err := s.store.Folder(s.ctx, folderID)
	if err != nil {
		s.logf("scan: folder %s: %v", folderID, err)
		s.fail(folderID, started, "the folder is not known to the index: "+err.Error())
		return
	}
	s.update(folderID, func(st *Status) {
		st.State, st.StartedAt, st.Error = Reading, started, ""
		st.Items, st.Read, st.Reused, st.Unreadable, st.Seconds = 0, 0, 0, 0, 0 // the numbers are those of this reading
	})

	// What an earlier scan found is only trusted if it was made by this version of the scanner.
	version := strconv.Itoa(indexer.Version)
	var known map[string]store.Photo
	if stored, err := s.store.Meta(s.ctx, versionKey(folderID)); err == nil && stored == version {
		known, _ = s.store.FolderPhotos(s.ctx, folderID)
	}

	// What the reading finds is saved as it goes, a few items at a time, so that photos can be listed while a big folder
	// is still being read. Only new and changed items are written: an unchanged folder costs no writes at all.
	opt := s.opt
	opt.All = false // a batch must hold only photos that were read from their files: the positions are saved from it
	found, err := indexer.ScanStream(s.ctx, folder.ID, folder.RootPath, known, opt, func(batch []store.Photo, p indexer.Progress) error {
		if err := s.store.SavePhotos(s.ctx, batch); err != nil {
			return err
		}
		// Where each photo was taken comes from its file. A photo that has no position loses any it had, because its file
		// has changed. If the positions cannot be saved, the index must not be trusted next time (the photos of this batch
		// are saved, so they would look unchanged and never get their positions): the folder is then read in full.
		if err := s.store.SavePositions(s.ctx, batch); err != nil {
			s.logf("scan: %q: the positions could not be saved: %v", folder.Name, err)
			_ = s.store.SetMeta(s.ctx, versionKey(folderID), "")
			return err
		}
		// The places of the new positions are made at once, so that the photos can be listed by place while a big folder is
		// still being read. If it fails, the pass at the end of the reading makes them.
		if err := s.savePlaces(batch); err != nil {
			s.logf("scan: %q: the places could not be saved: %v", folder.Name, err)
		}
		s.update(folderID, func(st *Status) {
			st.Items, st.Read, st.Reused, st.Unreadable = p.Items, p.Read, p.Reused, p.Unreadable
			st.Seconds = time.Since(started).Seconds()
		})
		if s.afterBatch != nil {
			s.afterBatch(folderID, len(batch))
		}
		return nil
	})
	if err != nil {
		s.logf("scan: %q could not be read to the end, so nothing is removed from the index: %v", folder.Name, err)
		s.fail(folderID, started, "the folder could not be read to the end, so nothing was removed from the index: "+err.Error())
		return
	}
	// A share that is not mounted, or a disk that sleeps, looks like an empty folder. The index of a folder that had
	// photos is never emptied by one scan.
	if found.Items == 0 {
		if n, err := s.store.CountPhotos(s.ctx, folder.ID); err != nil || n > 0 {
			s.logf("scan: %q looks empty but the index holds photos from it, so the index is left as it was", folder.Name)
			s.fail(folderID, started, "the folder looks empty but the index holds photos from it, so the index was left as it was")
			return
		}
	}
	// Files that are gone are removed now, when the whole folder has been read. If a sub-folder could not be read, what
	// is in it is not known, so nothing is removed.
	if found.Unreadable == 0 {
		removed, err := s.store.RemoveOtherPhotos(s.ctx, folder.ID, found.IDs)
		if err != nil {
			s.logf("scan: %q could not be tidied: %v", folder.Name, err)
			s.fail(folderID, started, "the items of files that are gone could not be removed: "+err.Error())
			return
		}
		if removed > 0 {
			s.logf("scan: %q: %d items of files that are gone were removed", folder.Name, removed)
		}
	} else {
		s.logf("scan: %q has %d sub-folders that could not be read, so nothing is removed from the index", folder.Name, found.Unreadable)
	}
	if err := s.store.SetMeta(s.ctx, versionKey(folder.ID), version); err != nil {
		s.logf("scan: could not note the version of %q: %v", folder.Name, err)
	}
	s.lookUpPlaces(folder.Name)
	took := time.Since(started)
	s.update(folderID, func(st *Status) {
		st.State, st.Items, st.Read, st.Reused, st.Unreadable = Done, found.Items, found.Read, found.Reused, found.Unreadable
		st.StartedAt, st.Seconds, st.Error = started, took.Seconds(), ""
	})
	s.logf("scanned %q: %d items in %s", folder.Name, found.Items, took.Round(time.Millisecond))
}

// HasBeenRead says whether a reading of the folder has ever been finished. Until then the list of its photos is still
// growing, because a reading saves what it finds as it goes.
func HasBeenRead(ctx context.Context, st *store.Store, folderID string) (bool, error) {
	v, err := st.Meta(ctx, versionKey(folderID))
	return v != "", err
}

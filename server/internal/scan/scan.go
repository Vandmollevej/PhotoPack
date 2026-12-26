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

// Status tells how the last reading of a folder went. The administrator who sets PhotoPack up sees it: a folder that
// cannot be read, or a first reading that takes long, would otherwise only show as photos that do not come.
type Status struct {
	FolderID   string
	State      State
	Items      int       // what the last finished reading found
	Read       int       // of those, how many were new or changed, and so read from the file
	Reused     int       // and how many were unchanged, and so not read again
	Unreadable int       // sub-folders that could not be read, whose photos are missing
	StartedAt  time.Time // when the reading that is running, or the last one, began
	Seconds    float64   // how long the last reading took, finished or not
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

// fail notes that a reading could not be done. What the last finished reading found stays as it was, because the
// index stays as it was.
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
	s.update(folderID, func(st *Status) { st.State, st.StartedAt, st.Error = Reading, started, "" })

	// What an earlier scan found is only trusted if it was made by this version of the scanner.
	version := strconv.Itoa(indexer.Version)
	var known map[string]store.Photo
	if stored, err := s.store.Meta(s.ctx, versionKey(folderID)); err == nil && stored == version {
		known, _ = s.store.FolderPhotos(s.ctx, folderID)
	}

	report, err := indexer.ScanReport(s.ctx, folder.ID, folder.RootPath, known)
	if err != nil {
		s.logf("scan: %q could not be read, so the index is left as it was: %v", folder.Name, err)
		s.fail(folderID, started, "the folder could not be read, so the index was left as it was: "+err.Error())
		return
	}
	items := report.Items
	// A share that is not mounted, or a disk that sleeps, looks like an empty folder. The index of a folder that had
	// photos is never emptied by one scan.
	if len(items) == 0 {
		if n, err := s.store.CountPhotos(s.ctx, folder.ID); err != nil || n > 0 {
			s.logf("scan: %q looks empty but the index holds photos from it, so the index is left as it was", folder.Name)
			s.fail(folderID, started, "the folder looks empty but the index holds photos from it, so the index was left as it was")
			return
		}
	}
	if err := s.store.ReplaceFolderPhotos(s.ctx, folder.ID, items); err != nil {
		s.logf("scan: %q could not be saved: %v", folder.Name, err)
		s.fail(folderID, started, "the result could not be saved: "+err.Error())
		return
	}
	if err := s.store.SetMeta(s.ctx, versionKey(folder.ID), version); err != nil {
		s.logf("scan: could not note the version of %q: %v", folder.Name, err)
	}
	took := time.Since(started)
	s.update(folderID, func(st *Status) {
		st.State, st.Items, st.Read, st.Reused, st.Unreadable = Done, len(items), report.Read, report.Reused, report.Unreadable
		st.StartedAt, st.Seconds, st.Error = started, took.Seconds(), ""
	})
	if report.Unreadable > 0 {
		s.logf("scan: %q has %d sub-folders that could not be read, so their photos are missing", folder.Name, report.Unreadable)
	}
	s.logf("scanned %q: %d items in %s", folder.Name, len(items), took.Round(time.Millisecond))
}

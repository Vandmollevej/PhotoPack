// Package scan keeps the photo index of every attached folder up to date, in the background.
package scan

import (
	"context"
	"log"
	"strconv"
	"sync"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/indexer"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// Scanner reads the attached folders, one at a time, and updates the index.
type Scanner struct {
	ctx   context.Context
	store *store.Store
	sem   chan struct{} // only one folder is read at a time: a NAS has little to spare
	mu    sync.Mutex
	jobs  map[string]*job // the folders that are waiting to be read, or are being read
	wg    sync.WaitGroup
	logf  func(format string, args ...any)
}

type job struct {
	again bool // the folder was asked for once more while it was waiting or being read
}

// New creates a scanner. Cancelling ctx stops the scans that are running.
func New(ctx context.Context, st *store.Store) *Scanner {
	return &Scanner{
		ctx:   ctx,
		store: st,
		sem:   make(chan struct{}, 1),
		jobs:  map[string]*job{},
		logf:  log.Printf,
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
	folder, err := s.store.Folder(s.ctx, folderID)
	if err != nil {
		s.logf("scan: folder %s: %v", folderID, err)
		return
	}
	started := time.Now()

	// What an earlier scan found is only trusted if it was made by this version of the scanner.
	version := strconv.Itoa(indexer.Version)
	var known map[string]store.Photo
	if stored, err := s.store.Meta(s.ctx, versionKey(folderID)); err == nil && stored == version {
		known, _ = s.store.FolderPhotos(s.ctx, folderID)
	}

	items, err := indexer.ScanWith(s.ctx, folder.ID, folder.RootPath, known)
	if err != nil {
		s.logf("scan: %q could not be read, so the index is left as it was: %v", folder.Name, err)
		return
	}
	// A share that is not mounted, or a disk that sleeps, looks like an empty folder. The index of a folder that had
	// photos is never emptied by one scan.
	if len(items) == 0 {
		if n, err := s.store.CountPhotos(s.ctx, folder.ID); err != nil || n > 0 {
			s.logf("scan: %q looks empty but the index holds photos from it, so the index is left as it was", folder.Name)
			return
		}
	}
	if err := s.store.ReplaceFolderPhotos(s.ctx, folder.ID, items); err != nil {
		s.logf("scan: %q could not be saved: %v", folder.Name, err)
		return
	}
	if err := s.store.SetMeta(s.ctx, versionKey(folder.ID), version); err != nil {
		s.logf("scan: could not note the version of %q: %v", folder.Name, err)
	}
	s.logf("scanned %q: %d items in %s", folder.Name, len(items), time.Since(started).Round(time.Millisecond))
}

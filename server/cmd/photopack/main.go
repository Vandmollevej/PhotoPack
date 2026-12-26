// Command photopack is the PhotoPack server that runs as a native Synology package.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/config"
	"github.com/Vandmollevej/PhotoPack/server/internal/dsm"
	"github.com/Vandmollevej/PhotoPack/server/internal/facecv"
	"github.com/Vandmollevej/PhotoPack/server/internal/geo"
	"github.com/Vandmollevej/PhotoPack/server/internal/httpapi"
	"github.com/Vandmollevej/PhotoPack/server/internal/modelfetch"
	"github.com/Vandmollevej/PhotoPack/server/internal/people"
	"github.com/Vandmollevej/PhotoPack/server/internal/scan"
	"github.com/Vandmollevej/PhotoPack/server/internal/shares"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
	"github.com/Vandmollevej/PhotoPack/server/internal/version"
)

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version.Version)
		return
	}

	cfg, err := config.FromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		log.Fatalf("data folder: %v", err)
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "photopack.sqlite"))
	if err != nil {
		log.Fatalf("index: %v", err)
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Every attached folder is read now and again at an interval, in the background.
	scanner := scan.New(ctx, st)
	// The country and the city of every position are made on the NAS, from data inside the program (package geo): a
	// position never leaves it.
	if places, err := geo.Default(); err != nil {
		log.Printf("places: off, because the geography data could not be read: %v", err)
	} else {
		scanner.SetPlaces(places, geo.Version)
	}
	go scanner.Run(cfg.ScanInterval)

	// Who is calling, and what that person may do, is asked of DSM on this NAS (see docs/OPEN-DECISIONS.md). Without DSM's
	// program for it on this machine nobody can log in, and the API answers 503 instead of ever running open.
	share, err := shares.New(st.DB(), shares.Options{GroupsOf: dsm.OSGroups})
	if err != nil {
		log.Fatalf("sharing: %v", err)
	}
	go purgeShares(ctx, share)
	deps := httpapi.Deps{Store: st, Scanner: scanner, Shares: share, Directory: dsm.Directory{}}
	if _, err := os.Stat(cfg.AuthCGI); err == nil {
		deps.Auth = dsm.NewAuthenticator(dsm.CGIRunner{Path: cfg.AuthCGI}, dsm.OSGroups, dsm.Options{AdminGroup: cfg.AdminGroup})
		deps.Access = shares.WithShareRight(dsm.NewFileStation(cfg.DSMURL, st, dsm.FileStationOptions{}), share)
		log.Printf("DSM login: on (%s, rights from %s)", cfg.AuthCGI, cfg.DSMURL)
	} else {
		log.Printf("DSM login: off, because %s is not on this machine, so the API stays closed", cfg.AuthCGI)
	}

	// The faces in the photos (People). Faces are biometric data: they are kept in a database of their own in the data
	// folder, nothing leaves the NAS, and nothing is read before an administrator switches face recognition on in the app.
	// The two model files are not in the package (it must stay small): they are fetched, with a check of their SHA-256, the
	// first time an administrator switches face recognition on.
	if svc, job, models, closeFaces := startFaces(ctx, cfg, st); svc != nil {
		defer closeFaces()
		deps.People, deps.Faces, deps.Models = svc, job, models
	}
	api := httpapi.New(cfg, deps)
	// The thumbnails of the newest photos are made ahead of time, one photo at a time, in the background.
	var warmed sync.WaitGroup
	warmed.Add(1)
	go func() {
		defer warmed.Done()
		api.WarmThumbnails(ctx)
	}()
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("PhotoPack %s listening on %s", version.Version, cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
	scanner.Wait() // the scans have been told to stop; the index is closed after they have
	warmed.Wait()  // and so has the making of thumbnails ahead of time
}

// purgeShares forgets shares that ended more than 90 days ago.
func purgeShares(ctx context.Context, s *shares.Service) {
	tick := time.NewTicker(6 * time.Hour)
	defer tick.Stop()
	for {
		if err := s.Purge(ctx, time.Now().AddDate(0, 0, -90)); err != nil && ctx.Err() == nil {
			log.Printf("sharing: could not remove old shares: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// startFaces opens the database of faces and starts the background job that reads the photos. The job waits for the two
// models: they are in the models folder of the data folder when they have been fetched before; otherwise they are fetched,
// with a check of their SHA-256, the first time an administrator switches face recognition on (or at once, when it was
// switched on before and the models are gone). It returns nil when the database cannot be opened.
func startFaces(ctx context.Context, cfg config.Config, st *store.Store) (*people.Service, *people.Analyzer, *modelfetch.Manager, func()) {
	db, err := people.Open(filepath.Join(cfg.DataDir, "faces.sqlite"))
	if err != nil {
		log.Printf("faces: off, the database could not be opened: %v", err)
		return nil, nil, nil, nil
	}
	svc := people.NewService(db)
	job := people.NewAnalyzer(svc, st, nil, people.AnalyzerOptions{
		Workers:     cfg.FaceWorkers,
		CropDir:     filepath.Join(cfg.DataDir, "faces"),
		LowPriority: people.LowPriority,
		Logf:        log.Printf,
	})
	modelDir := cfg.ModelDir
	if modelDir == "" {
		modelDir = filepath.Join(cfg.DataDir, "models")
	}
	models := modelfetch.New(ctx, modelDir, facecv.ModelFiles(facecv.ModelSource), modelfetch.Options{
		Logf: log.Printf,
		// Called when both files are here and are the files that were meant (also for files that were here already).
		OnReady: func() error {
			engine, err := facecv.Load(modelDir, facecv.Options{})
			if err != nil {
				return err
			}
			job.SetEngine(engine)
			job.Kick()
			return nil
		},
	})
	if models.Status().State != modelfetch.Ready {
		// Face recognition was switched on before, and the models are not here (the package no longer carries them).
		if on, err := svc.Enabled(ctx); err == nil && on {
			models.Start()
		}
	}
	go job.Run(ctx)
	log.Printf("faces: ready (switched on and off by an administrator in the app; models: %s)", models.Status().State)
	return svc, job, models, func() { db.Close() }
}

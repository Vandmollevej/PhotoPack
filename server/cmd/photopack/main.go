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
	"syscall"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/config"
	"github.com/Vandmollevej/PhotoPack/server/internal/httpapi"
	"github.com/Vandmollevej/PhotoPack/server/internal/scan"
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
	go scanner.Run(cfg.ScanInterval)

	// The DSM authenticator and permission provider are not written yet (they need a real DSM, see
	// docs/NAS-TEST-PLAN.md), so the API answers 503 instead of ever running open.
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           httpapi.New(cfg, httpapi.Deps{Store: st, Scanner: scanner}).Handler(),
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
}

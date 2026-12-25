// Package config reads the runtime settings of the PhotoPack server.
package config

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds the runtime settings.
type Config struct {
	// Addr is the listen address, for example ":8765".
	Addr string
	// DataDir is where the database and caches live (the package "var" folder on DSM).
	DataDir string
	// AllowedRoots are the places a folder may be attached from. A folder must lie inside one of them, and
	// the place itself (for example a whole volume) can never be attached.
	AllowedRoots []string
	// ScanInterval is how often every attached folder is read again.
	ScanInterval time.Duration
}

// FromEnv reads the settings from environment variables. getenv is injected so tests need no real environment.
func FromEnv(getenv func(string) string) (Config, error) {
	cfg := Config{
		Addr:         ":8765",
		DataDir:      "./data",
		AllowedRoots: []string{"/volume1", "/volume2", "/volume3", "/volume4"},
		ScanInterval: 15 * time.Minute,
	}
	if p := getenv("PHOTOPACK_PORT"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return Config{}, fmt.Errorf("PHOTOPACK_PORT must be a port number, got %q", p)
		}
		cfg.Addr = ":" + p
	}
	if d := getenv("PHOTOPACK_DATA_DIR"); d != "" {
		cfg.DataDir = d
	}
	if r := getenv("PHOTOPACK_ALLOWED_ROOTS"); r != "" {
		var roots []string
		for _, p := range strings.Split(r, ":") {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if !filepath.IsAbs(p) {
				return Config{}, fmt.Errorf("PHOTOPACK_ALLOWED_ROOTS must hold absolute paths separated by colons, got %q", p)
			}
			roots = append(roots, filepath.Clean(p))
		}
		if len(roots) == 0 {
			return Config{}, fmt.Errorf("PHOTOPACK_ALLOWED_ROOTS has no path in it")
		}
		cfg.AllowedRoots = roots
	}
	if m := getenv("PHOTOPACK_SCAN_MINUTES"); m != "" {
		n, err := strconv.Atoi(m)
		if err != nil || n < 1 || n > 24*60 {
			return Config{}, fmt.Errorf("PHOTOPACK_SCAN_MINUTES must be a number of minutes from 1 to 1440, got %q", m)
		}
		cfg.ScanInterval = time.Duration(n) * time.Minute
	}
	return cfg, nil
}

// Package config reads the runtime settings of the PhotoPack server.
package config

import (
	"fmt"
	"strconv"
)

// Config holds the runtime settings.
type Config struct {
	// Addr is the listen address, for example ":8765".
	Addr string
	// DataDir is where the database and caches live (the package "var" folder on DSM).
	DataDir string
}

// FromEnv reads the settings from environment variables. getenv is injected so tests need no real environment.
func FromEnv(getenv func(string) string) (Config, error) {
	cfg := Config{Addr: ":8765", DataDir: "./data"}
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
	return cfg, nil
}

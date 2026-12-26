// Package config reads the runtime settings of the PhotoPack server.
package config

import (
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds the runtime settings.
type Config struct {
	// Addr is the listen address, for example "127.0.0.1:8765". It is the NAS itself by default: DSM's own web server
	// is the front (see docs/OPEN-DECISIONS.md), and nothing here speaks plain HTTP to the network.
	Addr string
	// DataDir is where the database and caches live (the package "var" folder on DSM).
	DataDir string
	// AllowedRoots are the places a folder may be attached from. A folder must lie inside one of them, and
	// the place itself (for example a whole volume) can never be attached.
	AllowedRoots []string
	// ScanInterval is how often every attached folder is read again.
	ScanInterval time.Duration
	// ThumbsAhead is how many of the newest photos get their thumbnails made ahead of time, in the background, so
	// that they are there the first time the app shows them. 0 switches it off.
	ThumbsAhead int
	// DSMURL is where DSM's own web API answers on this NAS. It is only ever used from the NAS itself.
	DSMURL string
	// AuthCGI is DSM's program that tells who a login belongs to. Without it on this machine, nobody can log in.
	AuthCGI string
	// AdminGroup is the DSM group whose members are administrators.
	AdminGroup string
	// WriteFiles says that a place that a person gives photos may also be written into their files (JPEG files only), when the
	// person asks for it. DSM decides whether PhotoPack may write in a folder at all, so this only switches the feature off.
	WriteFiles bool
	// ModelDir is where the two face models are kept (see server/models/README.md). The package does not carry them: the
	// server fetches them into this folder the first time an administrator switches face recognition on, and an
	// administrator can also put the two files here by hand. Empty means the "models" folder of the data folder.
	ModelDir string
	// FaceWorkers is how many photos are read for faces at the same time (the reading is slow, and meant to be).
	FaceWorkers int
}

// FromEnv reads the settings from environment variables. getenv is injected so tests need no real environment.
func FromEnv(getenv func(string) string) (Config, error) {
	cfg := Config{
		Addr:         "127.0.0.1:8765",
		DataDir:      "./data",
		AllowedRoots: []string{"/volume1", "/volume2", "/volume3", "/volume4"},
		ScanInterval: 15 * time.Minute,
		ThumbsAhead:  3000,
		DSMURL:       "http://127.0.0.1:5000",
		AuthCGI:      "/usr/syno/synoman/webman/modules/authenticate.cgi",
		AdminGroup:   "administrators",
		WriteFiles:   true,
		FaceWorkers:  2,
	}
	if p := getenv("PHOTOPACK_PORT"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return Config{}, fmt.Errorf("PHOTOPACK_PORT must be a port number, got %q", p)
		}
		cfg.Addr = "127.0.0.1:" + p
	}
	if l := getenv("PHOTOPACK_LISTEN"); l != "" {
		host, port, err := net.SplitHostPort(l)
		if err != nil || host == "" {
			return Config{}, fmt.Errorf("PHOTOPACK_LISTEN must be an address like 127.0.0.1:8765, got %q", l)
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return Config{}, fmt.Errorf("PHOTOPACK_LISTEN must end in a port number, got %q", l)
		}
		cfg.Addr = l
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
	if a := getenv("PHOTOPACK_THUMBS_AHEAD"); a != "" {
		n, err := strconv.Atoi(a)
		if err != nil || n < 0 || n > 1_000_000 {
			return Config{}, fmt.Errorf("PHOTOPACK_THUMBS_AHEAD must be a number of photos from 0 (off) to 1000000, got %q", a)
		}
		cfg.ThumbsAhead = n
	}
	if u := getenv("PHOTOPACK_DSM_URL"); u != "" {
		parsed, err := url.Parse(u)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || (parsed.Path != "" && parsed.Path != "/") {
			return Config{}, fmt.Errorf("PHOTOPACK_DSM_URL must be an address like http://127.0.0.1:5000, got %q", u)
		}
		// The session of a user is sent there, so it must be this NAS.
		if ip := net.ParseIP(parsed.Hostname()); (ip == nil || !ip.IsLoopback()) && parsed.Hostname() != "localhost" {
			return Config{}, fmt.Errorf("PHOTOPACK_DSM_URL must be on this NAS (127.0.0.1 or localhost), got %q", u)
		}
		cfg.DSMURL = strings.TrimSuffix(u, "/")
	}
	if c := getenv("PHOTOPACK_AUTH_CGI"); c != "" {
		if !filepath.IsAbs(c) {
			return Config{}, fmt.Errorf("PHOTOPACK_AUTH_CGI must be an absolute path, got %q", c)
		}
		cfg.AuthCGI = filepath.Clean(c)
	}
	if g := strings.TrimSpace(getenv("PHOTOPACK_ADMIN_GROUP")); g != "" {
		cfg.AdminGroup = g
	}
	if d := getenv("PHOTOPACK_MODEL_DIR"); d != "" {
		if !filepath.IsAbs(d) {
			return Config{}, fmt.Errorf("PHOTOPACK_MODEL_DIR must be an absolute path, got %q", d)
		}
		cfg.ModelDir = filepath.Clean(d)
	}
	if w := getenv("PHOTOPACK_FACE_WORKERS"); w != "" {
		n, err := strconv.Atoi(w)
		if err != nil || n < 1 || n > 8 {
			return Config{}, fmt.Errorf("PHOTOPACK_FACE_WORKERS must be a number from 1 to 8, got %q", w)
		}
		cfg.FaceWorkers = n
	}
	if w := strings.ToLower(strings.TrimSpace(getenv("PHOTOPACK_WRITE_FILES"))); w != "" {
		switch w {
		case "on", "true", "1", "yes":
			cfg.WriteFiles = true
		case "off", "false", "0", "no":
			cfg.WriteFiles = false
		default:
			return Config{}, fmt.Errorf("PHOTOPACK_WRITE_FILES must be on or off, got %q", w)
		}
	}
	return cfg, nil
}

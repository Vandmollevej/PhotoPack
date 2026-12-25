package config

import (
	"reflect"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaults(t *testing.T) {
	cfg, err := FromEnv(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":8765" || cfg.DataDir != "./data" || cfg.ScanInterval != 15*time.Minute {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if !reflect.DeepEqual(cfg.AllowedRoots, []string{"/volume1", "/volume2", "/volume3", "/volume4"}) {
		t.Fatalf("unexpected roots: %v", cfg.AllowedRoots)
	}
}

func TestOverrides(t *testing.T) {
	cfg, err := FromEnv(env(map[string]string{
		"PHOTOPACK_PORT":          "9000",
		"PHOTOPACK_DATA_DIR":      "/var/x",
		"PHOTOPACK_ALLOWED_ROOTS": "/data/one: /data/two/ :",
		"PHOTOPACK_SCAN_MINUTES":  "5",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":9000" || cfg.DataDir != "/var/x" || cfg.ScanInterval != 5*time.Minute {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if !reflect.DeepEqual(cfg.AllowedRoots, []string{"/data/one", "/data/two"}) {
		t.Fatalf("unexpected roots: %v", cfg.AllowedRoots)
	}
}

func TestInvalidValues(t *testing.T) {
	for name, vars := range map[string]map[string]string{
		"port is not a number":       {"PHOTOPACK_PORT": "abc"},
		"port zero":                  {"PHOTOPACK_PORT": "0"},
		"port too big":               {"PHOTOPACK_PORT": "70000"},
		"port negative":              {"PHOTOPACK_PORT": "-1"},
		"relative root":              {"PHOTOPACK_ALLOWED_ROOTS": "volume1"},
		"only separators":            {"PHOTOPACK_ALLOWED_ROOTS": ":: :"},
		"scan interval is no number": {"PHOTOPACK_SCAN_MINUTES": "often"},
		"scan interval zero":         {"PHOTOPACK_SCAN_MINUTES": "0"},
		"scan interval too long":     {"PHOTOPACK_SCAN_MINUTES": "1441"},
	} {
		if _, err := FromEnv(env(vars)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

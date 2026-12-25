package config

import "testing"

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaults(t *testing.T) {
	cfg, err := FromEnv(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":8765" || cfg.DataDir != "./data" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestOverrides(t *testing.T) {
	cfg, err := FromEnv(env(map[string]string{"PHOTOPACK_PORT": "9000", "PHOTOPACK_DATA_DIR": "/var/x"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":9000" || cfg.DataDir != "/var/x" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestInvalidPort(t *testing.T) {
	for _, p := range []string{"abc", "0", "70000", "-1"} {
		if _, err := FromEnv(env(map[string]string{"PHOTOPACK_PORT": p})); err == nil {
			t.Fatalf("port %q should be rejected", p)
		}
	}
}

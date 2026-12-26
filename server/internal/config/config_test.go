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
	if cfg.Addr != "127.0.0.1:8765" || cfg.DataDir != "./data" || cfg.ScanInterval != 15*time.Minute {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if !reflect.DeepEqual(cfg.AllowedRoots, []string{"/volume1", "/volume2", "/volume3", "/volume4"}) {
		t.Fatalf("unexpected roots: %v", cfg.AllowedRoots)
	}
	if cfg.ThumbsAhead != 3000 {
		t.Fatalf("thumbnails are made ahead for the newest 3000 photos by default: %d", cfg.ThumbsAhead)
	}
	if cfg.DSMURL != "http://127.0.0.1:5000" || cfg.AdminGroup != "administrators" ||
		cfg.AuthCGI != "/usr/syno/synoman/webman/modules/authenticate.cgi" {
		t.Fatalf("unexpected DSM defaults: %+v", cfg)
	}
}

func TestTheServerOnlyListensOnThisNasUnlessToldOtherwise(t *testing.T) {
	cfg, err := FromEnv(env(map[string]string{"PHOTOPACK_PORT": "9000"}))
	if err != nil || cfg.Addr != "127.0.0.1:9000" {
		t.Fatalf("a port alone keeps the loopback address: %+v %v", cfg, err)
	}
	cfg, err = FromEnv(env(map[string]string{"PHOTOPACK_PORT": "9000", "PHOTOPACK_LISTEN": "0.0.0.0:9100"}))
	if err != nil || cfg.Addr != "0.0.0.0:9100" {
		t.Fatalf("an address is used as it is: %+v %v", cfg, err)
	}
}

func TestOverrides(t *testing.T) {
	cfg, err := FromEnv(env(map[string]string{
		"PHOTOPACK_PORT":          "9000",
		"PHOTOPACK_DATA_DIR":      "/var/x",
		"PHOTOPACK_ALLOWED_ROOTS": "/data/one: /data/two/ :",
		"PHOTOPACK_SCAN_MINUTES":  "5",
		"PHOTOPACK_DSM_URL":       "http://localhost:5000/",
		"PHOTOPACK_AUTH_CGI":      "/opt/auth/authenticate.cgi",
		"PHOTOPACK_ADMIN_GROUP":   " admins ",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "127.0.0.1:9000" || cfg.DataDir != "/var/x" || cfg.ScanInterval != 5*time.Minute {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if !reflect.DeepEqual(cfg.AllowedRoots, []string{"/data/one", "/data/two"}) {
		t.Fatalf("unexpected roots: %v", cfg.AllowedRoots)
	}
	if cfg.DSMURL != "http://localhost:5000" || cfg.AuthCGI != "/opt/auth/authenticate.cgi" || cfg.AdminGroup != "admins" {
		t.Fatalf("unexpected DSM settings: %+v", cfg)
	}
}

func TestInvalidValues(t *testing.T) {
	for name, vars := range map[string]map[string]string{
		"port is not a number":        {"PHOTOPACK_PORT": "abc"},
		"port zero":                   {"PHOTOPACK_PORT": "0"},
		"port too big":                {"PHOTOPACK_PORT": "70000"},
		"port negative":               {"PHOTOPACK_PORT": "-1"},
		"listen without a port":       {"PHOTOPACK_LISTEN": "127.0.0.1"},
		"listen without a host":       {"PHOTOPACK_LISTEN": ":8765"},
		"listen with a bad port":      {"PHOTOPACK_LISTEN": "127.0.0.1:99999"},
		"relative root":               {"PHOTOPACK_ALLOWED_ROOTS": "volume1"},
		"only separators":             {"PHOTOPACK_ALLOWED_ROOTS": ":: :"},
		"scan interval is no number":  {"PHOTOPACK_SCAN_MINUTES": "often"},
		"scan interval zero":          {"PHOTOPACK_SCAN_MINUTES": "0"},
		"scan interval too long":      {"PHOTOPACK_SCAN_MINUTES": "1441"},
		"thumbs ahead is no number":   {"PHOTOPACK_THUMBS_AHEAD": "many"},
		"thumbs ahead is negative":    {"PHOTOPACK_THUMBS_AHEAD": "-1"},
		"thumbs ahead is far too big": {"PHOTOPACK_THUMBS_AHEAD": "1000001"},
		"DSM address is not an URL":   {"PHOTOPACK_DSM_URL": "dsm"},
		"DSM address with a path":     {"PHOTOPACK_DSM_URL": "http://127.0.0.1:5000/webapi"},
		"DSM address is another host": {"PHOTOPACK_DSM_URL": "http://nas.example.net:5000"},
		"DSM address is another IP":   {"PHOTOPACK_DSM_URL": "http://192.0.2.10:5000"},
		"login program is relative":   {"PHOTOPACK_AUTH_CGI": "authenticate.cgi"},
	} {
		if _, err := FromEnv(env(vars)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestThumbnailsMadeAheadCanBeSwitchedOffOrChanged(t *testing.T) {
	cfg, err := FromEnv(env(map[string]string{"PHOTOPACK_THUMBS_AHEAD": "0"}))
	if err != nil || cfg.ThumbsAhead != 0 {
		t.Fatalf("0 switches it off: %+v %v", cfg, err)
	}
	cfg, err = FromEnv(env(map[string]string{"PHOTOPACK_THUMBS_AHEAD": "500"}))
	if err != nil || cfg.ThumbsAhead != 500 {
		t.Fatalf("a number is used as it is: %+v %v", cfg, err)
	}
}

func TestWritingPlacesIntoFilesCanBeSwitchedOff(t *testing.T) {
	cfg, err := FromEnv(env(nil))
	if err != nil || !cfg.WriteFiles {
		t.Fatalf("it is on to begin with: %+v %v", cfg, err)
	}
	for _, v := range []string{"off", "OFF", "false", "0", "no", " off "} {
		cfg, err = FromEnv(env(map[string]string{"PHOTOPACK_WRITE_FILES": v}))
		if err != nil || cfg.WriteFiles {
			t.Errorf("%q: %+v %v", v, cfg, err)
		}
	}
	for _, v := range []string{"on", "true", "1", "yes"} {
		cfg, err = FromEnv(env(map[string]string{"PHOTOPACK_WRITE_FILES": v}))
		if err != nil || !cfg.WriteFiles {
			t.Errorf("%q: %+v %v", v, cfg, err)
		}
	}
	if _, err := FromEnv(env(map[string]string{"PHOTOPACK_WRITE_FILES": "maybe"})); err == nil {
		t.Error("maybe was accepted")
	}
}

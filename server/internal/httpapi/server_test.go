package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Vandmollevej/PhotoPack/server/internal/config"
)

func newTestServer() http.Handler {
	return New(config.Config{Addr: ":0", DataDir: "."}).Handler()
}

func TestHealthz(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestServer().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Fatalf("unexpected response: %d %q", rec.Code, rec.Body.String())
	}
}

func TestInfo(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestServer().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/info", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["name"] != "PhotoPack" || body["api"] != "v1" {
		t.Fatalf("unexpected body: %v", body)
	}
}

func TestNoIndexHeaderOnEveryResponse(t *testing.T) {
	for _, path := range []string{"/healthz", "/api/v1/info", "/does-not-exist"} {
		rec := httptest.NewRecorder()
		newTestServer().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if got := rec.Header().Get("X-Robots-Tag"); got != "noindex, nofollow, noarchive" {
			t.Fatalf("%s: X-Robots-Tag = %q", path, got)
		}
	}
}

func TestOnlyGetIsAllowed(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestServer().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/healthz", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /healthz returned %d", rec.Code)
	}
}

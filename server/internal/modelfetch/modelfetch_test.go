package modelfetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Two made-up "models" stand in for the real files, which are 39 MB.
var (
	bodyA = []byte(strings.Repeat("model A ", 5000)) // 40,000 bytes
	bodyB = []byte(strings.Repeat("model B! ", 9000)) // 72,000 bytes
)

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func filesAt(base string) []File {
	return []File{
		{Name: "a.onnx", URL: base + "/a", SHA256: sum(bodyA), Size: int64(len(bodyA))},
		{Name: "b.onnx", URL: base + "/b", SHA256: sum(bodyB), Size: int64(len(bodyB))},
	}
}

// source serves the two files, and counts the requests.
type source struct {
	*httptest.Server
	hits atomic.Int64
}

func newSource(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, s *source)) *source {
	t.Helper()
	s := &source{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		handler(w, r, s)
	}))
	t.Cleanup(s.Close)
	return s
}

func serveBodies(w http.ResponseWriter, r *http.Request, _ *source) {
	switch r.URL.Path {
	case "/a":
		_, _ = w.Write(bodyA)
	case "/b":
		_, _ = w.Write(bodyB)
	default:
		http.NotFound(w, r)
	}
}

func fast(opt Options) Options {
	opt.AllowHTTP = true
	if opt.Backoff == nil {
		opt.Backoff = []time.Duration{time.Millisecond, time.Millisecond}
	}
	if opt.IdleTimeout == 0 {
		opt.IdleTimeout = 2 * time.Second
	}
	return opt
}

func waitFor(t *testing.T, m *Manager, want State) Status {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if st := m.Status(); st.State == want {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("the state never became %s: %+v", want, m.Status())
	return Status{}
}

func TestTheModelsAreFetchedCheckedAndPutInPlace(t *testing.T) {
	src := newSource(t, serveBodies)
	dir := filepath.Join(t.TempDir(), "models") // does not exist yet
	var ready atomic.Int64
	m := New(context.Background(), dir, filesAt(src.URL), fast(Options{OnReady: func() error { ready.Add(1); return nil }}))
	if st := m.Status(); st.State != Missing || st.Done != 0 || st.Total != int64(len(bodyA)+len(bodyB)) {
		t.Fatalf("before: %+v", st)
	}
	if ready.Load() != 0 {
		t.Fatal("OnReady was called before anything was here")
	}
	m.Start()
	st := waitFor(t, m, Ready)
	if st.Done != st.Total || st.Error != "" {
		t.Fatalf("after: %+v", st)
	}
	if ready.Load() != 1 {
		t.Errorf("OnReady was called %d times, want 1", ready.Load())
	}
	for name, want := range map[string][]byte{"a.onnx": bodyA, "b.onnx": bodyB} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != string(want) {
			t.Errorf("%s: %d bytes, %v", name, len(got), err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.part")); len(left) != 0 {
		t.Errorf("a half file was left: %v", left)
	}
	// Ready: starting again fetches nothing.
	before := src.hits.Load()
	m.Start()
	time.Sleep(50 * time.Millisecond)
	if src.hits.Load() != before || m.Status().State != Ready {
		t.Errorf("Start on ready models asked the server again")
	}
}

func TestModelsThatAreHereAlreadyAreNotFetchedAgain(t *testing.T) {
	src := newSource(t, serveBodies)
	dir := t.TempDir()
	for name, body := range map[string][]byte{"a.onnx": bodyA, "b.onnx": bodyB} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var ready atomic.Int64
	m := New(context.Background(), dir, filesAt(src.URL), fast(Options{OnReady: func() error { ready.Add(1); return nil }}))
	if st := m.Status(); st.State != Ready || st.Done != st.Total {
		t.Fatalf("%+v", st)
	}
	if ready.Load() != 1 {
		t.Errorf("OnReady was called %d times at once, want 1", ready.Load())
	}
	m.Start()
	time.Sleep(50 * time.Millisecond)
	if src.hits.Load() != 0 {
		t.Errorf("the server was asked %d times for files that were here", src.hits.Load())
	}
}

func TestOnlyTheMissingOrDamagedFileIsFetched(t *testing.T) {
	src := newSource(t, serveBodies)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.onnx"), bodyA, 0o600); err != nil {
		t.Fatal(err)
	}
	// b is here, but one byte is wrong: the size is right and the SHA-256 is not.
	damaged := append([]byte(nil), bodyB...)
	damaged[100] ^= 0xff
	if err := os.WriteFile(filepath.Join(dir, "b.onnx"), damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(context.Background(), dir, filesAt(src.URL), fast(Options{}))
	if st := m.Status(); st.State != Missing || st.Done != int64(len(bodyA)) {
		t.Fatalf("a damaged file must count as missing: %+v", st)
	}
	m.Start()
	waitFor(t, m, Ready)
	if src.hits.Load() != 1 {
		t.Errorf("%d requests, want 1 (only the damaged file)", src.hits.Load())
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "b.onnx")); string(got) != string(bodyB) {
		t.Error("the damaged file was not replaced")
	}
}

func TestAFileThatIsNotTheOneThatWasMeantIsNeverKept(t *testing.T) {
	cases := map[string]func(w http.ResponseWriter, r *http.Request, s *source){
		"another file of the same size": func(w http.ResponseWriter, r *http.Request, _ *source) {
			other := append([]byte(nil), bodyA...)
			other[0] ^= 1
			_, _ = w.Write(other)
		},
		"a smaller file": func(w http.ResponseWriter, r *http.Request, _ *source) { _, _ = w.Write(bodyA[:100]) },
		"a bigger file": func(w http.ResponseWriter, r *http.Request, _ *source) {
			_, _ = w.Write(bodyA)
			w.(http.Flusher).Flush() // no length is sent: the body is counted as it comes
			_, _ = w.Write([]byte("more"))
		},
		"a page of errors": func(w http.ResponseWriter, r *http.Request, _ *source) { http.Error(w, "gone", http.StatusNotFound) },
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			src := newSource(t, h)
			dir := t.TempDir()
			m := New(context.Background(), dir, filesAt(src.URL), fast(Options{}))
			m.Start()
			st := waitFor(t, m, Failed)
			if st.Error == "" {
				t.Error("a failure must say why")
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("files were left in the folder: %v", entries)
			}
			// 1 try and 2 more after the waits.
			if src.hits.Load() != 3 {
				t.Errorf("%d tries, want 3", src.hits.Load())
			}
		})
	}
}

func TestAFailureSaysWhyAndAnotherStartTriesAgain(t *testing.T) {
	var broken atomic.Bool
	broken.Store(true)
	src := newSource(t, func(w http.ResponseWriter, r *http.Request, s *source) {
		if broken.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		serveBodies(w, r, s)
	})
	m := New(context.Background(), t.TempDir(), filesAt(src.URL), fast(Options{}))
	m.Start()
	st := waitFor(t, m, Failed)
	if !strings.Contains(st.Error, "503") {
		t.Errorf("the reason should name the answer of the server: %q", st.Error)
	}
	broken.Store(false)
	m.Start()
	st = waitFor(t, m, Ready)
	if st.Error != "" {
		t.Errorf("the old reason stayed: %q", st.Error)
	}
}

func TestStartTwiceFetchesOnce(t *testing.T) {
	release := make(chan struct{})
	src := newSource(t, func(w http.ResponseWriter, r *http.Request, s *source) {
		<-release
		serveBodies(w, r, s)
	})
	letGo := sync.OnceFunc(func() { close(release) })
	t.Cleanup(letGo) // runs before the server is closed, so a failed test does not hang
	m := New(context.Background(), t.TempDir(), filesAt(src.URL), fast(Options{}))
	m.Start()
	m.Start()
	m.Start()
	if st := m.Status(); st.State != Downloading {
		t.Fatalf("%+v", st)
	}
	letGo()
	waitFor(t, m, Ready)
	if src.hits.Load() != 2 {
		t.Errorf("%d requests, want 2 (one per file)", src.hits.Load())
	}
}

func TestTheProgressGrowsWhileTheBytesCome(t *testing.T) {
	half := make(chan struct{})
	finish := make(chan struct{})
	var once sync.Once
	src := newSource(t, func(w http.ResponseWriter, r *http.Request, _ *source) {
		if r.URL.Path == "/b" {
			_, _ = w.Write(bodyB)
			return
		}
		w.Header().Set("Content-Length", "40000")
		_, _ = w.Write(bodyA[:30000])
		w.(http.Flusher).Flush()
		once.Do(func() { close(half) })
		<-finish
		_, _ = w.Write(bodyA[30000:])
	})
	letGo := sync.OnceFunc(func() { close(finish) })
	t.Cleanup(letGo) // runs before the server is closed, so a failed test does not hang
	m := New(context.Background(), t.TempDir(), filesAt(src.URL), fast(Options{}))
	m.Start()
	<-half
	var mid Status
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if mid = m.Status(); mid.Done >= 30000 {
			break
		}
	}
	if mid.State != Downloading || mid.Done < 30000 || mid.Done >= mid.Total {
		t.Fatalf("in the middle of the download: %+v", mid)
	}
	letGo()
	st := waitFor(t, m, Ready)
	if st.Done != st.Total {
		t.Errorf("%+v", st)
	}
}

func TestADownloadThatGoesQuietIsGivenUp(t *testing.T) {
	src := newSource(t, func(w http.ResponseWriter, r *http.Request, _ *source) {
		w.Header().Set("Content-Length", "40000")
		_, _ = w.Write(bodyA[:1000])
		w.(http.Flusher).Flush()
		<-r.Context().Done() // never goes on
	})
	m := New(context.Background(), t.TempDir(), filesAt(src.URL), fast(Options{IdleTimeout: 100 * time.Millisecond, Backoff: []time.Duration{time.Millisecond}}))
	m.Start()
	st := waitFor(t, m, Failed)
	if !strings.Contains(st.Error, "stalled") {
		t.Errorf("the reason: %q", st.Error)
	}
}

func TestAnAddressThatIsNotHTTPSIsRefused(t *testing.T) {
	src := newSource(t, serveBodies)
	opt := fast(Options{})
	opt.AllowHTTP = false
	m := New(context.Background(), t.TempDir(), filesAt(src.URL), opt) // src.URL is http://
	m.Start()
	st := waitFor(t, m, Failed)
	if !strings.Contains(st.Error, "https") || src.hits.Load() != 0 {
		t.Errorf("%+v, %d requests", st, src.hits.Load())
	}
}

func TestARedirectToAPlaceWithoutHTTPSIsNotFollowed(t *testing.T) {
	target := newSource(t, serveBodies)
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer tls.Close()
	client := tls.Client() // trusts the certificate of the test server
	client.CheckRedirect = defaultClient(false).CheckRedirect
	m := New(context.Background(), t.TempDir(), filesAt(tls.URL), Options{
		Client: client, Backoff: []time.Duration{time.Millisecond}, IdleTimeout: 2 * time.Second,
	})
	m.Start()
	st := waitFor(t, m, Failed)
	if target.hits.Load() != 0 {
		t.Errorf("the redirect to http was followed (%d requests)", target.hits.Load())
	}
	if !strings.Contains(st.Error, "https") {
		t.Errorf("the reason: %q", st.Error)
	}
}

func TestModelsThatCannotBeLoadedAreFailedAndTriedAgainOnStart(t *testing.T) {
	src := newSource(t, serveBodies)
	var attempts atomic.Int64
	m := New(context.Background(), t.TempDir(), filesAt(src.URL), fast(Options{OnReady: func() error {
		if attempts.Add(1) == 1 {
			return errors.New("the models are made for a newer program")
		}
		return nil
	}}))
	m.Start()
	st := waitFor(t, m, Failed)
	if !strings.Contains(st.Error, "could not be loaded") || !strings.Contains(st.Error, "newer program") {
		t.Errorf("the reason: %q", st.Error)
	}
	hits := src.hits.Load()
	m.Start() // the files are here: only the loading is tried again
	waitFor(t, m, Ready)
	if src.hits.Load() != hits {
		t.Errorf("the files were fetched again (%d requests, were %d)", src.hits.Load(), hits)
	}
}

func TestStoppingTheProgramStopsTheFetching(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	started := make(chan struct{})
	var once sync.Once
	src := newSource(t, func(w http.ResponseWriter, r *http.Request, _ *source) {
		w.Header().Set("Content-Length", "40000")
		_, _ = w.Write(bodyA[:100])
		w.(http.Flusher).Flush()
		once.Do(func() { close(started) })
		<-r.Context().Done()
	})
	m := New(ctx, t.TempDir(), filesAt(src.URL), fast(Options{Backoff: []time.Duration{time.Hour}}))
	m.Start()
	<-started
	stop()
	st := waitFor(t, m, Failed)
	if !strings.Contains(st.Error, "stopping") {
		t.Errorf("the reason: %q", st.Error)
	}
}

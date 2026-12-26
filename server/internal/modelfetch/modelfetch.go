// Package modelfetch fetches the files that the program does not carry with it: the two face models. They are 39 MB, and
// the package of PhotoPack has to stay small (the tool that puts packages on a NAS takes about 10 MB), so the server
// fetches them once, when an administrator switches face recognition on, from a fixed public address.
//
// Nothing about a photo, a face or a person is sent: it is a plain GET of a public file, over HTTPS. A file that is not
// exactly the one that was meant (its size and its SHA-256 are checked) is never kept.
package modelfetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// File is one file to fetch.
type File struct {
	Name   string // the name of the file in the folder
	URL    string
	SHA256 string // in lower case
	Size   int64  // in bytes
}

// State says where the fetching stands.
type State string

const (
	// Ready means every file is here and is the one that was meant, and OnReady has said yes.
	Ready State = "ready"
	// Missing means something is not here, and nothing is being fetched.
	Missing State = "missing"
	// Downloading means the files are being fetched now (Status.Error says why the last try did not work, when one did not).
	Downloading State = "downloading"
	// Failed means the tries did not work: Status.Error says why. It is tried again when Start is called.
	Failed State = "failed"
)

// Status is what the app shows while the models are fetched.
type Status struct {
	State State
	Done  int64  // bytes that are here and right, or have come
	Total int64  // bytes of all the files
	Error string // why the last try failed
}

// Options tune the manager. Zero values mean the defaults.
type Options struct {
	// Client is used for the requests. The default has time limits, and does not follow a redirect to a place without https.
	Client *http.Client
	// AllowHTTP lets the default client use plain http. Only for tests.
	AllowHTTP bool
	// Backoff is how long to wait before each new try after a failure; when it is used up the state is Failed.
	// The default is 5 s, 30 s and 2 min.
	Backoff []time.Duration
	// IdleTimeout is how long a download may get no bytes before it is given up (default 60 s).
	IdleTimeout time.Duration
	// OnReady is called when every file is here and right: when the manager is made (if they were here already) and after
	// they have been fetched. The program loads the models in it. An error makes the state Failed (Start tries again).
	OnReady func() error
	// Logf receives short notes without anything but counts and plain reasons.
	Logf func(format string, args ...any)
}

// Manager fetches the files in the background. It is safe for use by several goroutines.
type Manager struct {
	ctx    context.Context
	dir    string
	files  []File
	opt    Options
	client *http.Client
	total  int64

	mu        sync.Mutex
	state     State
	err       string
	running   bool
	completed int64 // bytes of the files that are here and right
	current   int64 // bytes of the file that is being fetched
}

// New looks at the folder: it reads (and so checks) the files that are there, and when they all are, calls OnReady. Cancelling
// ctx stops the fetching.
func New(ctx context.Context, dir string, files []File, opt Options) *Manager {
	if opt.Logf == nil {
		opt.Logf = func(string, ...any) {}
	}
	if opt.IdleTimeout <= 0 {
		opt.IdleTimeout = 60 * time.Second
	}
	if opt.Backoff == nil {
		opt.Backoff = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute}
	}
	m := &Manager{ctx: ctx, dir: dir, files: files, opt: opt, client: opt.Client, state: Missing}
	for _, f := range files {
		m.total += f.Size
	}
	if m.client == nil {
		m.client = defaultClient(opt.AllowHTTP)
	}
	all := true
	for _, f := range files {
		if verified(filepath.Join(dir, f.Name), f) {
			m.completed += f.Size
		} else {
			all = false
		}
	}
	if all {
		m.finish()
	}
	return m
}

func defaultClient(allowHTTP bool) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   30 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
			IdleConnTimeout:       30 * time.Second,
		},
		// An address that sends the program on to a place without HTTPS is not followed (the SHA-256 would catch a wrong
		// file anyway, but the connection should be safe too).
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" && !allowHTTP {
				return errors.New("the address sends on to a place that is not https")
			}
			return nil
		},
	}
}

// verified tells whether a file is there with the right size and the right SHA-256.
func verified(path string, f File) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != f.Size {
		return false
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return false
	}
	return hex.EncodeToString(h.Sum(nil)) == f.SHA256
}

// finish is called when every file is here and right. It ends a run: the state becomes Ready, or Failed when OnReady says no.
func (m *Manager) finish() {
	failure := ""
	if m.opt.OnReady != nil {
		if err := m.opt.OnReady(); err != nil {
			m.opt.Logf("face models: they are here, but could not be loaded: %v", err)
			failure = "the models are here, but could not be loaded (" + shorten(err) + ")"
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.running = false
	if failure != "" {
		m.state, m.err = Failed, failure
		return
	}
	m.state, m.err, m.completed, m.current = Ready, "", m.total, 0
}

// giveUp ends a run that did not work: the state becomes Failed (the reason is in err already).
func (m *Manager) giveUp() {
	m.mu.Lock()
	m.state = Failed
	m.running = false
	m.mu.Unlock()
}

// Status says where the fetching stands.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := Status{State: m.state, Total: m.total, Error: m.err}
	switch m.state {
	case Ready:
		st.Done = m.total
	case Downloading:
		st.Done = min(m.completed+m.current, m.total)
	default:
		st.Done = m.completed
	}
	return st
}

// Start fetches what is missing, in the background, and returns at once. It does nothing when everything is ready, or when
// it is fetching already. After a failure it starts over.
func (m *Manager) Start() {
	m.mu.Lock()
	if m.state == Ready || m.running {
		m.mu.Unlock()
		return
	}
	m.running = true
	m.state, m.err = Downloading, ""
	m.mu.Unlock()
	go m.run()
}

func (m *Manager) run() {
	for attempt := 0; ; attempt++ {
		err := m.fetchMissing()
		if err == nil {
			break
		}
		m.opt.Logf("face models: try %d did not work: %v", attempt+1, err)
		m.mu.Lock()
		m.err = err.Error()
		m.mu.Unlock()
		if m.ctx.Err() != nil || attempt >= len(m.opt.Backoff) {
			m.giveUp()
			return
		}
		select {
		case <-m.ctx.Done():
			m.giveUp()
			return
		case <-time.After(m.opt.Backoff[attempt]):
		}
	}
	m.opt.Logf("face models: fetched")
	m.finish()
}

// fetchMissing fetches every file that is not here and right.
func (m *Manager) fetchMissing() error {
	if err := os.MkdirAll(m.dir, 0o750); err != nil {
		return fmt.Errorf("the folder for the models cannot be made: %w", err)
	}
	var have int64
	for _, f := range m.files {
		if verified(filepath.Join(m.dir, f.Name), f) {
			have += f.Size
		}
	}
	m.mu.Lock()
	m.completed, m.current = have, 0
	m.mu.Unlock()
	for _, f := range m.files {
		path := filepath.Join(m.dir, f.Name)
		if verified(path, f) {
			continue
		}
		if err := m.fetchOne(path, f); err != nil {
			return err
		}
		m.mu.Lock()
		m.completed += f.Size
		m.current = 0
		m.mu.Unlock()
	}
	return nil
}

func (m *Manager) setCurrent(n int64) {
	m.mu.Lock()
	m.current = n
	m.mu.Unlock()
}

func (m *Manager) fetchOne(path string, f File) error {
	m.setCurrent(0)
	ctx, cancel := context.WithCancel(m.ctx)
	defer cancel()
	// A download that gets no bytes for a while is given up, whatever the connection says.
	idle := time.AfterFunc(m.opt.IdleTimeout, cancel)
	defer idle.Stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return errors.New("the address of a model file is not valid")
	}
	if req.URL.Scheme != "https" && !m.opt.AllowHTTP {
		return errors.New("the address of a model file is not https")
	}
	req.Header.Set("User-Agent", "PhotoPack (fetching the face models)")
	resp, err := m.client.Do(req)
	if err != nil {
		return stalledOr(m.ctx, err, "the download address cannot be reached")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the download address answered with the code %d", resp.StatusCode)
	}
	if resp.ContentLength > 0 && resp.ContentLength != f.Size {
		return errors.New("the file at the download address has another size than the one that was meant")
	}

	tmp := path + ".part"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return fmt.Errorf("the file cannot be written: %w", err)
	}
	keep := false
	defer func() {
		out.Close()
		if !keep {
			_ = os.Remove(tmp)
		}
	}()
	h := sha256.New()
	buf := make([]byte, 64<<10)
	var n int64
	for {
		k, rerr := resp.Body.Read(buf)
		if k > 0 {
			n += int64(k)
			if n > f.Size {
				return errors.New("the file at the download address is bigger than the one that was meant")
			}
			if _, err := out.Write(buf[:k]); err != nil {
				return fmt.Errorf("the file cannot be written: %w", err)
			}
			h.Write(buf[:k])
			m.setCurrent(n)
			idle.Reset(m.opt.IdleTimeout)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return stalledOr(m.ctx, rerr, "the download was cut off")
		}
	}
	if n != f.Size {
		return errors.New("the file at the download address is smaller than the one that was meant")
	}
	if hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return errors.New("the file at the download address is not the one that was meant (its SHA-256 differs)")
	}
	if err := out.Sync(); err != nil {
		return fmt.Errorf("the file cannot be written: %w", err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("the file cannot be written: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("the file cannot be put in place: %w", err)
	}
	keep = true
	return nil
}

// stalledOr says "stalled" when the download was stopped by the watch for silence, and the plain reason otherwise.
func stalledOr(parent context.Context, err error, plain string) error {
	if parent.Err() != nil {
		return errors.New("the program is stopping")
	}
	if errors.Is(err, context.Canceled) {
		return errors.New("the download stalled: no bytes came for a while")
	}
	return fmt.Errorf("%s (%s)", plain, shorten(err))
}

// shorten keeps the reason of an error short.
func shorten(err error) string {
	s := err.Error()
	if len(s) > 160 {
		s = s[:160] + "..."
	}
	return s
}

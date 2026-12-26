// Package httpapi serves the PhotoPack HTTP API.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/config"
	"github.com/Vandmollevej/PhotoPack/server/internal/people"
	"github.com/Vandmollevej/PhotoPack/server/internal/ratelimit"
	"github.com/Vandmollevej/PhotoPack/server/internal/shares"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
	"github.com/Vandmollevej/PhotoPack/server/internal/version"
)

// Authenticator finds out who is calling. The DSM implementation checks the caller's DSM session.
type Authenticator interface {
	Authenticate(r *http.Request) (access.User, error)
}

// Scanner reads a folder into the index in the background.
type Scanner interface {
	Queue(folderID string)
}

// Deps are the parts the API needs.
type Deps struct {
	Store   *store.Store
	Access  access.Provider
	Auth    Authenticator
	Scanner Scanner // may be nil: attaching a folder then does not start a scan
	// Shares may be nil: nothing can then be shared.
	Shares    *shares.Service
	Directory Directory
	Now       func() time.Time // the clock of sharing (default time.Now)
	People    *people.Service  // may be nil: the faces of the photos are then not available (503)
	Faces     FaceJob          // the background job that reads the photos for faces; may be nil
	Models    ModelFetcher     // gets the face models when face recognition is switched on; may be nil (the models are then taken to be there)
}

// Server holds the dependencies of the HTTP handlers.
type Server struct {
	cfg      config.Config
	deps     Deps
	thumbDir string        // where finished thumbnails are kept; empty means they are not kept
	thumbSem chan struct{} // limits how many pictures are decoded at the same time

	warmSem    chan struct{}       // the one place for making thumbnails ahead of time, next to the ones for the app
	warmPace   float64             // how long the warmer rests after a job, as a part of how long the job took
	warmFailed map[string]struct{} // the thumbnails that could not be made (only the warmer looks at it)
	now        func() time.Time
	zipSem     chan struct{} // limits how many zip files are sent at the same time
	keyMu      sync.Mutex
	key        []byte // signs the cookie of a protected link
	// Limits on what can be tried (see package ratelimit).
	visitLimit, missLimit, passwordLimit, passwordIPLimit, createLimit *ratelimit.Limiter
}

// maxThumbJobs is how many pictures may be decoded at once: decoding a large photo uses a lot of memory.
const maxThumbJobs = 2

// New creates a server.
func New(cfg config.Config, deps Deps) *Server {
	s := &Server{
		cfg: cfg, deps: deps, thumbSem: make(chan struct{}, maxThumbJobs),
		warmSem: make(chan struct{}, 1), warmPace: 1, warmFailed: map[string]struct{}{},
	}
	if cfg.DataDir != "" {
		s.thumbDir = filepath.Join(cfg.DataDir, "thumbs")
	}
	s.now = deps.Now
	if s.now == nil {
		s.now = time.Now
	}
	s.zipSem = make(chan struct{}, 2)
	s.visitLimit = ratelimit.New(600, 100*time.Millisecond, s.now)
	s.missLimit = ratelimit.New(20, time.Minute, s.now)
	s.passwordLimit = ratelimit.New(5, 3*time.Minute, s.now)
	s.passwordIPLimit = ratelimit.New(10, time.Minute, s.now)
	s.createLimit = ratelimit.New(20, 10*time.Second, s.now)
	return s
}

// Handler returns the root handler with all routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /api/v1/info", s.info)
	mux.HandleFunc("GET /api/v1/me", s.withUser(s.me))
	mux.HandleFunc("GET /api/v1/folders", s.withUser(s.folders))
	mux.HandleFunc("POST /api/v1/folders", s.withUser(s.attachFolder))
	mux.HandleFunc("POST /api/v1/folders/{id}/scan", s.withUser(s.scanFolder))
	mux.HandleFunc("GET /api/v1/admin/directories", s.withUser(s.directories))
	mux.HandleFunc("GET /api/v1/admin/scans", s.withUser(s.scans))
	mux.HandleFunc("GET /api/v1/photos", s.withUser(s.photos))
	mux.HandleFunc("GET /api/v1/places", s.withUser(s.places))
	mux.HandleFunc("GET /api/v1/countries", s.withUser(s.countries))
	mux.HandleFunc("GET /api/v1/cities", s.withUser(s.cities))
	mux.HandleFunc("POST /api/v1/geotags", s.withUser(s.editGeotags))
	mux.HandleFunc("POST /api/v1/geotags/{id}/undo", s.withUser(s.undoGeotags))
	mux.HandleFunc("GET /api/v1/photos/{id}", s.withUser(s.photo))
	mux.HandleFunc("GET /api/v1/photos/{id}/thumbnail", s.withUser(s.thumbnail))
	mux.HandleFunc("GET /api/v1/photos/{id}/original", s.withUser(s.original))
	mux.HandleFunc("GET /api/v1/photos/{id}/live", s.withUser(s.live))
	s.shareRoutes(mux)
	s.peopleRoutes(mux)
	return secureHeaders(mux)
}

// secureHeaders keeps search engines away from every response (requirement R64) and stops browsers from
// guessing what a file is: a file is only ever shown as the type the server says it is.
func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

type userHandler func(w http.ResponseWriter, r *http.Request, u access.User)

// withUser requires a logged-in user. Without an authenticator the API is closed, never open.
func (s *Server) withUser(h userHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.deps.Auth == nil || s.deps.Store == nil || s.deps.Access == nil {
			writeError(w, http.StatusServiceUnavailable, "authentication is not configured")
			return
		}
		u, err := s.deps.Auth.Authenticate(r)
		if errors.Is(err, access.ErrAuthUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "could not check the login")
			return
		}
		if err != nil {
			writeError(w, http.StatusUnauthorized, "not logged in")
			return
		}
		h(w, r, u)
	}
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

func (s *Server) info(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name":    "PhotoPack",
		"version": version.Version,
		"api":     "v1",
	})
}

type rightsJSON struct {
	Read   bool `json:"read"`
	Upload bool `json:"upload"`
	Delete bool `json:"delete"`
	Share  bool `json:"share"`
}

type folderJSON struct {
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	Kind   string     `json:"kind"`
	Rights rightsJSON `json:"rights"`
	// Reading is true while the first reading of the folder is not done: photos show as they are found, so more will come.
	Reading bool `json:"reading,omitempty"`
}

type photoJSON struct {
	ID         string   `json:"id"`
	FolderID   string   `json:"folder_id"`
	Name       string   `json:"name"`
	TakenAt    string   `json:"taken_at"`
	Media      string   `json:"media"`
	Screenshot bool     `json:"screenshot"`
	Width      int      `json:"width"`
	Height     int      `json:"height"`
	Favorite   bool     `json:"favorite"`
	Tags       []string `json:"tags"`
	Synced     bool     `json:"synced"`
	// Where the photo is: the country (ISO 3166-1 alpha-2), the city or place, and where it was taken when that is known.
	Country   string   `json:"country,omitempty"`
	Place     string   `json:"place,omitempty"`
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
}

func toPhotoJSON(p store.Photo) photoJSON {
	return photoJSON{
		ID: p.ID, FolderID: p.FolderID, Name: path.Base(p.RelPath),
		TakenAt: p.TakenAt.UTC().Format(time.RFC3339), Media: p.Media,
		Width: p.Width, Height: p.Height, Tags: []string{}, Synced: true,
	}
}

// photosJSON turns photos into their answers, with where each one is.
func (s *Server) photosJSON(ctx context.Context, items []store.Photo) ([]photoJSON, error) {
	ids := make([]string, len(items))
	for i, p := range items {
		ids[i] = p.ID
	}
	places, err := s.deps.Store.PlacesOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]photoJSON, 0, len(items))
	for _, p := range items {
		j := toPhotoJSON(p)
		if place, ok := places[p.ID]; ok {
			j.Country, j.Place = place.Country, place.Place
			if place.HasPosition {
				lat, lon := place.Latitude, place.Longitude
				j.Latitude, j.Longitude = &lat, &lon
			}
		}
		out = append(out, j)
	}
	return out, nil
}

type userJSON struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	IsAdmin bool     `json:"is_admin"`
	Groups  []string `json:"groups"`
}

// me tells the app who is logged in, and so whether to show the setup of PhotoPack. It never hands back the session.
func (s *Server) me(w http.ResponseWriter, _ *http.Request, u access.User) {
	groups := u.Groups
	if groups == nil {
		groups = []string{}
	}
	writeJSON(w, http.StatusOK, userJSON{ID: u.ID, Name: u.Name, IsAdmin: u.Admin, Groups: groups})
}

// visibleFolders returns the attached folders the user may read, with the user's rights.
func (s *Server) visibleFolders(r *http.Request, u access.User) ([]folderJSON, error) {
	all, err := s.deps.Store.Folders(r.Context())
	if err != nil {
		return nil, err
	}
	out := []folderJSON{}
	for _, f := range all {
		rights, err := s.deps.Access.Rights(r.Context(), u, access.FolderID(f.ID))
		if err != nil {
			return nil, err
		}
		if !rights.Read {
			continue // a folder the user may not read does not exist for the user
		}
		out = append(out, folderJSON{
			ID: f.ID, Name: f.Name, Kind: "shared",
			Rights: rightsJSON{Read: rights.Read, Upload: rights.Upload, Delete: rights.Delete, Share: rights.Share},
		})
	}
	return out, nil
}

func (s *Server) folders(w http.ResponseWriter, r *http.Request, u access.User) {
	out, err := s.visibleFolders(r, u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list folders")
		return
	}
	s.markReading(r.Context(), out)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) photos(w http.ResponseWriter, r *http.Request, u access.User) {
	visible, err := s.visibleFolders(r, u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list folders")
		return
	}
	q := r.URL.Query()
	var ids []string
	if want := q.Get("folder_id"); want != "" {
		for _, f := range visible {
			if f.ID == want {
				ids = []string{want}
			}
		}
		if ids == nil {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
	} else {
		for _, f := range visible {
			ids = append(ids, f.ID)
		}
	}

	query := store.Query{FolderIDs: ids, Cursor: q.Get("cursor")}
	switch m := q.Get("media"); m {
	case "", "photo", "live", "video":
		query.Media = m
	default:
		writeError(w, http.StatusBadRequest, "media must be photo, live or video")
		return
	}
	for name, dst := range map[string]*time.Time{"from": &query.From, "to": &query.To} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				writeError(w, http.StatusBadRequest, name+" must be an RFC 3339 time")
				return
			}
			*dst = t
		}
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			writeError(w, http.StatusBadRequest, "limit must be 1 to 500")
			return
		}
		query.Limit = n
	}
	if msg := placeFilter(q, &query); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	items, next, err := s.deps.Store.ListPhotos(r.Context(), query)
	if errors.Is(err, store.ErrBadCursor) {
		writeError(w, http.StatusBadRequest, "bad cursor")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list photos")
		return
	}
	out, err := s.photosJSON(r.Context(), items)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list photos")
		return
	}
	resp := map[string]any{"items": out}
	if next != "" {
		resp["next_cursor"] = next
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) photo(w http.ResponseWriter, r *http.Request, u access.User) {
	p, _, ok := s.readable(w, r, u)
	if !ok {
		return
	}
	out, err := s.photosJSON(r.Context(), []store.Photo{p})
	if err != nil || len(out) != 1 {
		writeError(w, http.StatusInternalServerError, "could not read the photo")
		return
	}
	writeJSON(w, http.StatusOK, out[0])
}

// readable finds the photo and its folder and checks that the user may read it. On failure it has already answered.
// Without the right to read the folder the photo does not exist for the user: the answer is the same as for a missing id.
func (s *Server) readable(w http.ResponseWriter, r *http.Request, u access.User) (store.Photo, store.Folder, bool) {
	p, err := s.deps.Store.PhotoByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return store.Photo{}, store.Folder{}, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the photo")
		return store.Photo{}, store.Folder{}, false
	}
	switch err := access.Authorize(r.Context(), s.deps.Access, u, access.FolderID(p.FolderID), access.Read); {
	case err == nil:
	case errors.Is(err, access.ErrNotFound), errors.Is(err, access.ErrForbidden):
		writeError(w, http.StatusNotFound, "not found")
		return store.Photo{}, store.Folder{}, false
	default:
		writeError(w, http.StatusInternalServerError, "could not check the rights")
		return store.Photo{}, store.Folder{}, false
	}
	folder, err := s.deps.Store.Folder(r.Context(), p.FolderID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return store.Photo{}, store.Folder{}, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the folder")
		return store.Photo{}, store.Folder{}, false
	}
	return p, folder, true
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

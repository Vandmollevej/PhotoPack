package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/folders"
	"github.com/Vandmollevej/PhotoPack/server/internal/scan"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// unreadableMessage is what an administrator is told when PhotoPack may not read a folder. On a Synology the fix is in DSM.
const unreadableMessage = "PhotoPack is not allowed to read this folder: in DSM, give the user PhotoPack read access to the shared folder (Control Panel, Shared Folder, Edit, Permissions, System internal user), then try again"

// maxBody keeps a request from using memory without limit. These bodies are a few hundred bytes.
const maxBody = 1 << 16

// requireAdmin answers 403 unless the caller is a DSM administrator. Being an administrator is only about
// setting up PhotoPack (which folders it shows): it gives no access to what is in them.
func requireAdmin(w http.ResponseWriter, u access.User) bool {
	if !u.Admin {
		writeError(w, http.StatusForbidden, "only an administrator may do this")
		return false
	}
	return true
}

// decodeJSON reads exactly one JSON object and refuses fields it does not know.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "the request is not valid JSON of the expected shape")
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "the request has something after the JSON object")
		return false
	}
	return true
}

type attachRequest struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func validName(name string) bool {
	if name == "" || len([]rune(name)) > 100 {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// attachFolder attaches an existing folder on the NAS (administrators only) and starts reading it.
func (s *Server) attachFolder(w http.ResponseWriter, r *http.Request, u access.User) {
	if !requireAdmin(w, u) {
		return
	}
	var req attachRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if !validName(name) {
		writeError(w, http.StatusBadRequest, "name must be 1 to 100 characters without control characters")
		return
	}
	real, err := folders.Resolve(req.Path, s.cfg.AllowedRoots, s.cfg.DataDir)
	switch {
	case errors.Is(err, folders.ErrNotFound):
		writeError(w, http.StatusBadRequest, "there is no such folder")
		return
	case errors.Is(err, folders.ErrNotAllowed):
		writeError(w, http.StatusBadRequest, "this folder cannot be attached: it must be a folder inside one of the allowed places, not a whole volume and not a system folder")
		return
	case errors.Is(err, folders.ErrUnreadable):
		writeError(w, http.StatusBadRequest, unreadableMessage)
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not check the folder")
		return
	}
	f := store.Folder{ID: store.NewID(), Name: name, RootPath: real}
	switch err := s.deps.Store.AddFolder(r.Context(), f); {
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, "this folder is already attached")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not attach the folder")
		return
	}
	if s.deps.Scanner != nil {
		s.deps.Scanner.Queue(f.ID)
	}
	rights, err := s.deps.Access.Rights(r.Context(), u, access.FolderID(f.ID))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not check the rights")
		return
	}
	writeJSON(w, http.StatusCreated, folderJSON{
		ID: f.ID, Name: f.Name, Kind: "shared",
		Rights:  rightsJSON{Read: rights.Read, Upload: rights.Upload, Delete: rights.Delete, Share: rights.Share},
		Reading: s.deps.Scanner != nil, // its first reading has just been queued
	})
}

// scanFolder reads a folder again (administrators only). The answer comes at once; the reading happens in the background.
func (s *Server) scanFolder(w http.ResponseWriter, r *http.Request, u access.User) {
	if !requireAdmin(w, u) {
		return
	}
	f, err := s.deps.Store.Folder(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the folder")
		return
	}
	if s.deps.Scanner != nil {
		s.deps.Scanner.Queue(f.ID)
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

// directories lists the folders an administrator can choose from when attaching one (administrators only).
// Without a path it lists the allowed places that exist on this NAS.
func (s *Server) directories(w http.ResponseWriter, r *http.Request, u access.User) {
	if !requireAdmin(w, u) {
		return
	}
	dir, names, err := folders.Browse(r.URL.Query().Get("path"), s.cfg.AllowedRoots)
	switch {
	case errors.Is(err, folders.ErrNotFound):
		writeError(w, http.StatusBadRequest, "there is no such folder")
		return
	case errors.Is(err, folders.ErrNotAllowed):
		writeError(w, http.StatusBadRequest, "this folder cannot be listed")
		return
	case errors.Is(err, folders.ErrUnreadable):
		writeError(w, http.StatusBadRequest, unreadableMessage)
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not list the folder")
		return
	}
	if names == nil {
		names = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": dir, "directories": names})
}

// ScanReporter is a Scanner that can also tell how the reading of each folder went (scan.Scanner can).
type ScanReporter interface {
	Statuses() []scan.Status
}

type scanJSON struct {
	FolderID   string  `json:"folder_id"`
	Name       string  `json:"name"`
	State      string  `json:"state"`
	Items      int     `json:"items"`
	Read       int     `json:"read"`
	Reused     int     `json:"reused"`
	Unreadable int     `json:"unreadable"`
	StartedAt  string  `json:"started_at,omitempty"`
	Seconds    float64 `json:"seconds"`
	Error      string  `json:"error,omitempty"`
}

// markReading sets Reading on the folders that are being read for the first time: the list of their photos is still
// growing, and an app can say so instead of showing an unfinished library as if it were whole.
func (s *Server) markReading(ctx context.Context, folders []folderJSON) {
	reporter, ok := s.deps.Scanner.(ScanReporter)
	if !ok {
		return
	}
	going := map[string]bool{}
	for _, st := range reporter.Statuses() {
		if st.State == scan.Waiting || st.State == scan.Reading {
			going[st.FolderID] = true
		}
	}
	for i := range folders {
		if !going[folders[i].ID] {
			continue
		}
		if read, err := scan.HasBeenRead(ctx, s.deps.Store, folders[i].ID); err == nil && !read {
			folders[i].Reading = true
		}
	}
}

// scans tells an administrator how the reading of each attached folder went: whether it is waiting, being read, done
// or failed, how many photos it found, how many of them it had to read from the file and how many it kept from the
// last time, which sub-folders it could not read, how long it took, and why it failed. Without it a folder that cannot
// be read only shows as photos that never come (administrators only).
func (s *Server) scans(w http.ResponseWriter, r *http.Request, u access.User) {
	if !requireAdmin(w, u) {
		return
	}
	out := []scanJSON{}
	if reporter, ok := s.deps.Scanner.(ScanReporter); ok {
		all, err := s.deps.Store.Folders(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not read the folders")
			return
		}
		names := make(map[string]string, len(all))
		for _, f := range all {
			names[f.ID] = f.Name
		}
		for _, st := range reporter.Statuses() {
			name, attached := names[st.FolderID]
			if !attached {
				continue
			}
			item := scanJSON{
				FolderID: st.FolderID, Name: name, State: string(st.State), Items: st.Items, Read: st.Read,
				Reused: st.Reused, Unreadable: st.Unreadable, Seconds: st.Seconds, Error: st.Error,
			}
			if !st.StartedAt.IsZero() {
				item.StartedAt = st.StartedAt.UTC().Format(time.RFC3339)
			}
			out = append(out, item)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

package httpapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/modelfetch"
	"github.com/Vandmollevej/PhotoPack/server/internal/people"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// FaceJob is the background job that reads the photos for faces. *people.Analyzer is one.
type FaceJob interface {
	State(ctx context.Context) people.State
	Progress() map[string]people.Progress
	Kick()
}

// ModelFetcher gets the face models onto the NAS the first time face recognition is switched on (the package does not carry
// them). *modelfetch.Manager is one.
type ModelFetcher interface {
	Status() modelfetch.Status
	// Start fetches what is missing, in the background. It does nothing when the models are ready or are being fetched.
	Start()
}

// modelsJSON is how far the face models are. The app shows it while they are fetched.
type modelsJSON struct {
	State string `json:"state"` // ready, missing, downloading or failed
	Done  int64  `json:"done"`  // bytes that are here
	Total int64  `json:"total"` // bytes of both files
	Error string `json:"error,omitempty"`
}

// models says where the face models are. Without a fetcher they are taken to be ready.
func (s *Server) models() modelsJSON {
	if s.deps.Models == nil {
		return modelsJSON{State: string(modelfetch.Ready)}
	}
	st := s.deps.Models.Status()
	return modelsJSON{State: string(st.State), Done: st.Done, Total: st.Total, Error: st.Error}
}

func (s *Server) peopleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/people", s.withPeople(s.peopleList))
	mux.HandleFunc("GET /api/v1/people/status", s.withPeople(s.peopleStatus))
	mux.HandleFunc("GET /api/v1/people/training/next", s.withPeople(s.trainingNext))
	mux.HandleFunc("GET /api/v1/people/{id}", s.withPeople(s.personOne))
	mux.HandleFunc("GET /api/v1/people/{id}/photos", s.withPeople(s.personPhotos))
	mux.HandleFunc("GET /api/v1/people/{id}/faces", s.withPeople(s.personFaces))
	mux.HandleFunc("POST /api/v1/people/{id}/name", s.withPeople(s.personName))
	mux.HandleFunc("POST /api/v1/people/{id}/merge", s.withPeople(s.personMerge))
	mux.HandleFunc("POST /api/v1/people/{id}/reject", s.withPeople(s.personReject))
	mux.HandleFunc("POST /api/v1/people/{id}/skip", s.withPeople(s.personSkip))
	mux.HandleFunc("GET /api/v1/faces/{id}/crop", s.withPeople(s.faceCrop))
	mux.HandleFunc("POST /api/v1/faces/{id}/unassign", s.withPeople(s.faceUnassign))
	mux.HandleFunc("POST /api/v1/faces/{id}/ignore", s.withPeople(s.faceIgnore))
	mux.HandleFunc("GET /api/v1/admin/people", s.withUser(s.adminPeopleGet))
	mux.HandleFunc("PUT /api/v1/admin/people", s.withUser(s.adminPeoplePut))
	mux.HandleFunc("DELETE /api/v1/admin/people/data", s.withUser(s.adminPeopleWipe))
}

// peopleHandler is a handler for a logged-in user together with the folders that the user may read: everything about
// people is answered from those folders only (requirement R31).
type peopleHandler func(w http.ResponseWriter, r *http.Request, u access.User, readable []string)

func (s *Server) withPeople(h peopleHandler) http.HandlerFunc {
	return s.withUser(func(w http.ResponseWriter, r *http.Request, u access.User) {
		if s.deps.People == nil {
			writeError(w, http.StatusServiceUnavailable, "face recognition is not set up on this server")
			return
		}
		visible, err := s.visibleFolders(r, u)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not list folders")
			return
		}
		ids := make([]string, len(visible))
		for i, f := range visible {
			ids[i] = f.ID
		}
		h(w, r, u, ids)
	})
}

type personJSON struct {
	ID        string  `json:"id"`
	Name      *string `json:"name"`
	Faces     int     `json:"faces"`
	Photos    int     `json:"photos"`
	CoverFace *string `json:"cover_face_id"`
}

func toPersonJSON(p people.Person) personJSON {
	out := personJSON{ID: p.ID, Faces: p.Faces, Photos: p.Photos}
	if p.Name != "" {
		name := p.Name
		out.Name = &name
	}
	if p.CoverFace != "" {
		cover := p.CoverFace
		out.CoverFace = &cover
	}
	return out
}

// peopleError answers for an error of the people service.
func peopleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, people.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, people.ErrBadName):
		writeError(w, http.StatusBadRequest, "the name is not valid (it must have 1 to 80 characters, no control characters)")
	case errors.Is(err, people.ErrOtherScope):
		writeError(w, http.StatusConflict, "these two people are kept apart by the folder settings")
	default:
		writeError(w, http.StatusInternalServerError, "could not do that")
	}
}

func intParam(w http.ResponseWriter, r *http.Request, name string, def, lo, hi int) (int, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		writeError(w, http.StatusBadRequest, name+" must be "+strconv.Itoa(lo)+" to "+strconv.Itoa(hi))
		return 0, false
	}
	return n, true
}

func (s *Server) peopleList(w http.ResponseWriter, r *http.Request, _ access.User, readable []string) {
	filter := r.URL.Query().Get("filter")
	switch filter {
	case "", "all", "named", "unnamed":
	default:
		writeError(w, http.StatusBadRequest, "filter must be all, named or unnamed")
		return
	}
	limit, ok := intParam(w, r, "limit", 100, 1, 500)
	if !ok {
		return
	}
	// A group that nobody has named is listed when it holds at least this many photos (fewer are only asked about in Face training).
	minPhotos, ok := intParam(w, r, "min_photos", 3, 1, 100)
	if !ok {
		return
	}
	offset := 0
	if c := r.URL.Query().Get("cursor"); c != "" {
		n, err := strconv.Atoi(c)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "bad cursor")
			return
		}
		offset = n
	}
	items, err := s.deps.People.People(r.Context(), readable, people.PeopleQuery{Filter: filter, MinPhotos: minPhotos, Limit: limit + 1, Offset: offset})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list people")
		return
	}
	resp := map[string]any{}
	if len(items) > limit {
		items = items[:limit]
		resp["next_cursor"] = strconv.Itoa(offset + limit)
	}
	out := make([]personJSON, len(items))
	for i, p := range items {
		out[i] = toPersonJSON(p)
	}
	resp["items"] = out
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) personOne(w http.ResponseWriter, r *http.Request, _ access.User, readable []string) {
	p, err := s.deps.People.Person(r.Context(), readable, r.PathValue("id"))
	if err != nil {
		peopleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toPersonJSON(p))
}

func (s *Server) personPhotos(w http.ResponseWriter, r *http.Request, _ access.User, readable []string) {
	limit, ok := intParam(w, r, "limit", 100, 1, 500)
	if !ok {
		return
	}
	refs, next, err := s.deps.People.PersonPhotos(r.Context(), readable, r.PathValue("id"), r.URL.Query().Get("cursor"), limit)
	if err != nil {
		if err.Error() == "bad cursor" {
			writeError(w, http.StatusBadRequest, "bad cursor")
			return
		}
		peopleError(w, err)
		return
	}
	out := make([]photoJSON, 0, len(refs))
	for _, ref := range refs {
		p, err := s.deps.Store.PhotoByID(r.Context(), ref.ID)
		if errors.Is(err, store.ErrNotFound) {
			continue // the photo has gone from the index since the face was found
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not read a photo")
			return
		}
		out = append(out, toPhotoJSON(p))
	}
	resp := map[string]any{"items": out}
	if next != "" {
		resp["next_cursor"] = next
	}
	writeJSON(w, http.StatusOK, resp)
}

// personFaces lists the faces of a person that the user may see, so that a wrong one can be taken out.
func (s *Server) personFaces(w http.ResponseWriter, r *http.Request, _ access.User, readable []string) {
	limit, ok := intParam(w, r, "limit", 100, 1, 500)
	if !ok {
		return
	}
	offset := 0
	if c := r.URL.Query().Get("cursor"); c != "" {
		n, err := strconv.Atoi(c)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "bad cursor")
			return
		}
		offset = n
	}
	faces, err := s.deps.People.PersonFaces(r.Context(), readable, r.PathValue("id"), offset, limit+1)
	if err != nil {
		peopleError(w, err)
		return
	}
	type faceJSON struct {
		ID        string `json:"id"`
		PhotoID   string `json:"photo_id"`
		Confirmed bool   `json:"confirmed"`
	}
	resp := map[string]any{}
	if len(faces) > limit {
		faces = faces[:limit]
		resp["next_cursor"] = strconv.Itoa(offset + limit)
	}
	out := make([]faceJSON, len(faces))
	for i, f := range faces {
		out[i] = faceJSON{ID: f.ID, PhotoID: f.PhotoID, Confirmed: f.Confirmed}
	}
	resp["items"] = out
	writeJSON(w, http.StatusOK, resp)
}

// faceCrop sends the small picture of a face, if the user may read the photo that it is in.
func (s *Server) faceCrop(w http.ResponseWriter, r *http.Request, _ access.User, readable []string) {
	f, err := s.deps.People.VisibleFace(r.Context(), readable, r.PathValue("id"))
	if err != nil {
		peopleError(w, err)
		return
	}
	dir := s.deps.People.CropDir()
	if dir == "" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	file, err := os.Open(people.CropPath(dir, f.ID))
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "face.jpg", info.ModTime(), file)
}

type suggestionJSON struct {
	PersonID   string  `json:"person_id"`
	Name       string  `json:"name"`
	Similarity float64 `json:"similarity"`
}

type trainingJSON struct {
	PersonID    string           `json:"person_id"`
	FaceIDs     []string         `json:"face_ids"`
	Faces       int              `json:"faces"`
	Photos      int              `json:"photos"`
	Suggestions []suggestionJSON `json:"suggestions"`
}

func (s *Server) trainingNext(w http.ResponseWriter, r *http.Request, _ access.User, readable []string) {
	limit, ok := intParam(w, r, "limit", 5, 1, 20)
	if !ok {
		return
	}
	items, err := s.deps.People.Training(r.Context(), readable, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not find faces to ask about")
		return
	}
	out := make([]trainingJSON, len(items))
	for i, it := range items {
		t := trainingJSON{PersonID: it.PersonID, FaceIDs: it.Faces, Faces: it.FaceCnt, Photos: it.Photos, Suggestions: []suggestionJSON{}}
		if t.FaceIDs == nil {
			t.FaceIDs = []string{}
		}
		for _, sg := range it.Suggest {
			t.Suggestions = append(t.Suggestions, suggestionJSON{PersonID: sg.PersonID, Name: sg.Name, Similarity: float64(sg.Similarity)})
		}
		out[i] = t
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) personName(w http.ResponseWriter, r *http.Request, u access.User, readable []string) {
	var req struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	res, err := s.deps.People.Name(r.Context(), readable, u.ID, r.PathValue("id"), req.Name)
	if err != nil {
		peopleError(w, err)
		return
	}
	resp := map[string]any{"person_id": res.PersonID}
	if res.MergedInto != "" {
		resp["merged_into"] = res.MergedInto
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) personMerge(w http.ResponseWriter, r *http.Request, u access.User, readable []string) {
	var req struct {
		Into string `json:"into"`
	}
	if !decodeJSON(w, r, &req) || req.Into == "" {
		if req.Into == "" {
			writeError(w, http.StatusBadRequest, "into is needed")
		}
		return
	}
	if err := s.deps.People.Merge(r.Context(), readable, u.ID, r.PathValue("id"), req.Into); err != nil {
		peopleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"person_id": req.Into})
}

func (s *Server) personReject(w http.ResponseWriter, r *http.Request, u access.User, readable []string) {
	var req struct {
		PersonID string `json:"person_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.PersonID == "" {
		writeError(w, http.StatusBadRequest, "person_id is needed")
		return
	}
	if err := s.deps.People.Reject(r.Context(), readable, u.ID, r.PathValue("id"), req.PersonID); err != nil {
		peopleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) personSkip(w http.ResponseWriter, r *http.Request, _ access.User, readable []string) {
	if err := s.deps.People.Skip(r.Context(), readable, r.PathValue("id")); err != nil {
		peopleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) faceUnassign(w http.ResponseWriter, r *http.Request, u access.User, readable []string) {
	if err := s.deps.People.Unassign(r.Context(), readable, u.ID, r.PathValue("id")); err != nil {
		peopleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) faceIgnore(w http.ResponseWriter, r *http.Request, u access.User, readable []string) {
	if err := s.deps.People.Ignore(r.Context(), readable, u.ID, r.PathValue("id")); err != nil {
		peopleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

type peopleStatusJSON struct {
	Enabled     bool   `json:"enabled"`
	State       string `json:"state"` // off, paused, preparing (the models are not here yet), working or idle
	PhotosTotal int    `json:"photos_total"`
	PhotosDone  int    `json:"photos_done"`
	Faces       int    `json:"faces"`
	PhotosWith  int    `json:"photos_with_faces"`
	CanSetUp    bool   `json:"can_set_up"` // the user is an administrator
	// Models is how far the face models are: they are fetched the first time face recognition is switched on.
	Models modelsJSON `json:"models"`
}

// peopleStatus tells whether face recognition is on and how far it has come, as far as the folders of the user go.
func (s *Server) peopleStatus(w http.ResponseWriter, r *http.Request, u access.User, readable []string) {
	ctx := r.Context()
	enabled, err := s.deps.People.Enabled(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the settings")
		return
	}
	st := peopleStatusJSON{Enabled: enabled, State: string(people.StateOff), CanSetUp: u.Admin, Models: s.models()}
	if s.deps.Faces != nil {
		st.State = string(s.deps.Faces.State(ctx))
		modes, err := s.deps.People.FolderModes(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not read the settings")
			return
		}
		progress := s.deps.Faces.Progress()
		for _, id := range readable {
			if _, on := modes[id]; !on {
				continue
			}
			st.PhotosTotal += progress[id].Total
			st.PhotosDone += progress[id].Done
		}
	}
	faces, photos, _, err := s.deps.People.Counts(ctx, readable)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not count the faces")
		return
	}
	st.Faces, st.PhotosWith = faces, photos
	writeJSON(w, http.StatusOK, st)
}

type adminFolderJSON struct {
	FolderID    string `json:"folder_id"`
	Name        string `json:"name"`
	Mode        string `json:"mode"` // off, global or folder
	PhotosTotal int    `json:"photos_total"`
	PhotosDone  int    `json:"photos_done"`
}

type adminPeopleJSON struct {
	Enabled bool              `json:"enabled"`
	Paused  bool              `json:"paused"`
	State   string            `json:"state"`
	Models  modelsJSON        `json:"models"`
	Folders []adminFolderJSON `json:"folders"`
}

func (s *Server) adminPeopleState(ctx context.Context) (adminPeopleJSON, error) {
	out := adminPeopleJSON{State: string(people.StateOff), Models: s.models(), Folders: []adminFolderJSON{}}
	var err error
	if out.Enabled, err = s.deps.People.Enabled(ctx); err != nil {
		return out, err
	}
	if out.Paused, err = s.deps.People.Paused(ctx); err != nil {
		return out, err
	}
	modes, err := s.deps.People.FolderModes(ctx)
	if err != nil {
		return out, err
	}
	folders, err := s.deps.Store.Folders(ctx)
	if err != nil {
		return out, err
	}
	var progress map[string]people.Progress
	if s.deps.Faces != nil {
		out.State = string(s.deps.Faces.State(ctx))
		progress = s.deps.Faces.Progress()
	}
	for _, f := range folders {
		mode := modes[f.ID]
		if mode == "" {
			mode = "off"
		}
		out.Folders = append(out.Folders, adminFolderJSON{
			FolderID: f.ID, Name: f.Name, Mode: mode, PhotosTotal: progress[f.ID].Total, PhotosDone: progress[f.ID].Done,
		})
	}
	return out, nil
}

func (s *Server) adminPeopleGet(w http.ResponseWriter, r *http.Request, u access.User) {
	if !requireAdmin(w, u) {
		return
	}
	if s.deps.People == nil {
		writeError(w, http.StatusServiceUnavailable, "face recognition is not set up on this server")
		return
	}
	out, err := s.adminPeopleState(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the settings")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type adminPeopleRequest struct {
	Enabled *bool `json:"enabled"`
	Paused  *bool `json:"paused"`
	// AllFolders gives every attached folder the same mode: global, folder or off.
	AllFolders *string `json:"all_folders"`
	Folders    []struct {
		FolderID string `json:"folder_id"`
		Mode     string `json:"mode"`
	} `json:"folders"`
}

func validFolderMode(m string) (string, bool) {
	switch m {
	case "off":
		return "", true
	case people.ModeGlobal, people.ModeFolder:
		return m, true
	}
	return "", false
}

func (s *Server) adminPeoplePut(w http.ResponseWriter, r *http.Request, u access.User) {
	if !requireAdmin(w, u) {
		return
	}
	if s.deps.People == nil {
		writeError(w, http.StatusServiceUnavailable, "face recognition is not set up on this server")
		return
	}
	var req adminPeopleRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	// Check everything before anything is changed.
	type change struct{ folder, mode string }
	var changes []change
	if req.AllFolders != nil {
		mode, ok := validFolderMode(*req.AllFolders)
		if !ok {
			writeError(w, http.StatusBadRequest, "all_folders must be global, folder or off")
			return
		}
		folders, err := s.deps.Store.Folders(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not list folders")
			return
		}
		current, err := s.deps.People.FolderModes(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not read the settings")
			return
		}
		for _, f := range folders {
			if current[f.ID] != mode { // a folder that already has the mode keeps what was found in it
				changes = append(changes, change{f.ID, mode})
			}
		}
	}
	for _, f := range req.Folders {
		mode, ok := validFolderMode(f.Mode)
		if !ok {
			writeError(w, http.StatusBadRequest, "mode must be global, folder or off")
			return
		}
		if _, err := s.deps.Store.Folder(ctx, f.FolderID); err != nil {
			writeError(w, http.StatusNotFound, "no such folder")
			return
		}
		changes = append(changes, change{f.FolderID, mode})
	}
	for _, c := range changes {
		if err := s.deps.People.SetFolderMode(ctx, c.folder, c.mode); err != nil {
			writeError(w, http.StatusInternalServerError, "could not change the folder")
			return
		}
	}
	if req.Enabled != nil {
		if err := s.deps.People.SetEnabled(ctx, *req.Enabled); err != nil {
			writeError(w, http.StatusInternalServerError, "could not save the setting")
			return
		}
	}
	if req.Paused != nil {
		if err := s.deps.People.SetPaused(ctx, *req.Paused); err != nil {
			writeError(w, http.StatusInternalServerError, "could not save the setting")
			return
		}
	}
	// The models are not in the package: they are fetched the first time face recognition is on (and again after a failure,
	// when an administrator asks once more). Start does nothing when they are here or on their way.
	if on, err := s.deps.People.Enabled(ctx); err == nil && on && s.deps.Models != nil {
		s.deps.Models.Start()
	}
	if s.deps.Faces != nil {
		s.deps.Faces.Kick()
	}
	out, err := s.adminPeopleState(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the settings")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// adminPeopleWipe removes everything that was found: faces, people, names and the small pictures. The settings stay.
func (s *Server) adminPeopleWipe(w http.ResponseWriter, r *http.Request, u access.User) {
	if !requireAdmin(w, u) {
		return
	}
	if s.deps.People == nil {
		writeError(w, http.StatusServiceUnavailable, "face recognition is not set up on this server")
		return
	}
	if err := s.deps.People.Wipe(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "could not remove the faces")
		return
	}
	if s.deps.Faces != nil {
		s.deps.Faces.Kick()
	}
	w.WriteHeader(http.StatusNoContent)
}

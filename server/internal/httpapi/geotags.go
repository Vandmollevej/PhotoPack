package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/geo"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

const (
	// maxGeotagPhotos is how many photos one change of places may name: every photo of a long holiday, in one go.
	maxGeotagPhotos = 10000
	// maxBigBody is what such a request may be (10,000 ids are about 360 kilobytes).
	maxBigBody = 1 << 20
)

type countryNameJSON struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// countries lists the countries that a place can be given in, by name (requirement R66).
func (s *Server) countries(w http.ResponseWriter, _ *http.Request, _ access.User) {
	lookup, err := geo.Default()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the list of countries")
		return
	}
	list := lookup.Countries()
	out := make([]countryNameJSON, 0, len(list))
	for _, c := range list {
		out = append(out, countryNameJSON{Code: c.Code, Name: c.Name})
	}
	writeJSON(w, http.StatusOK, out)
}

type geotagRequest struct {
	PhotoIDs []string `json:"photo_ids"`
	Action   string   `json:"action"`
	Country  string   `json:"country"`
	Place    string   `json:"place"`
}

type failedJSON struct {
	PhotoID string `json:"photo_id"`
	Error   string `json:"error"`
}

type geotagResultJSON struct {
	// BatchID names the change, so that it can be undone. It is empty when no photo was changed.
	BatchID string `json:"batch_id,omitempty"`
	Changed int    `json:"changed"`
	// Failed lists the photos that were not changed, and why.
	Failed []failedJSON `json:"failed"`
}

// decodeBigJSON reads exactly one JSON object of up to maxBigBody bytes and refuses fields it does not know.
func decodeBigJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBigBody))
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

// changeCheck tells for each photo whether the user may change its place, which takes the right to upload (to write) in its
// folder, as DSM says. The rights of a folder are asked once. A photo that the user may not even read is "not found", as
// if it was not there, and so is a photo that is not in the index.
type changeCheck struct {
	s        *Server
	r        *http.Request
	u        access.User
	byFolder map[string]error
}

func (c *changeCheck) check(photoID string) (string, error) {
	p, err := c.s.deps.Store.PhotoByID(c.r.Context(), photoID)
	if errors.Is(err, store.ErrNotFound) {
		return "not found", nil
	}
	if err != nil {
		return "", err
	}
	ferr, known := c.byFolder[p.FolderID]
	if !known {
		ferr = access.Authorize(c.r.Context(), c.s.deps.Access, c.u, access.FolderID(p.FolderID), access.Upload)
		c.byFolder[p.FolderID] = ferr
	}
	switch {
	case ferr == nil:
		return "", nil
	case errors.Is(ferr, access.ErrNotFound):
		return "not found", nil
	case errors.Is(ferr, access.ErrForbidden):
		return "not allowed", nil
	}
	return "", ferr
}

// editGeotags gives photos a place, takes it away, or gives them back what their file says (requirement R66). The place
// is kept in the index of PhotoPack only: the files of the photos are never changed. The change is one batch, which can be
// undone with undoGeotags.
func (s *Server) editGeotags(w http.ResponseWriter, r *http.Request, u access.User) {
	var req geotagRequest
	if !decodeBigJSON(w, r, &req) {
		return
	}
	var action, country string
	switch req.Action {
	case "set":
		action = store.PlaceSet
	case "clear":
		action = store.PlaceClear
	case "reset":
		action = store.PlaceReset
	default:
		writeError(w, http.StatusBadRequest, "action must be set, clear or reset")
		return
	}
	if len(req.PhotoIDs) == 0 || len(req.PhotoIDs) > maxGeotagPhotos {
		writeError(w, http.StatusBadRequest, "photo_ids must name 1 to 10000 photos")
		return
	}
	if action == store.PlaceSet {
		lookup, err := geo.Default()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not read the list of countries")
			return
		}
		country = strings.ToUpper(req.Country)
		if !validCountry(country) || lookup.Name(country) == "" {
			writeError(w, http.StatusBadRequest, "country must be the code of a country")
			return
		}
		if req.Place != "" && !validName(req.Place) {
			writeError(w, http.StatusBadRequest, "place must be 1 to 100 characters without control characters")
			return
		}
	} else if req.Country != "" || req.Place != "" {
		writeError(w, http.StatusBadRequest, "country and place are only for set")
		return
	}

	check := &changeCheck{s: s, r: r, u: u, byFolder: map[string]error{}}
	result := geotagResultJSON{Failed: []failedJSON{}}
	var allowed []string
	seen := make(map[string]bool, len(req.PhotoIDs))
	for _, id := range req.PhotoIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		why, err := check.check(id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not check the rights")
			return
		}
		if why != "" {
			result.Failed = append(result.Failed, failedJSON{PhotoID: id, Error: why})
			continue
		}
		allowed = append(allowed, id)
	}
	if len(allowed) > 0 {
		batch, err := s.deps.Store.EditPlaces(r.Context(), store.PlaceEdit{
			UserID: u.ID, Action: action, Country: country, Place: req.Place, PhotoID: allowed,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not change the places")
			return
		}
		result.BatchID, result.Changed = batch, len(allowed)
	}
	writeJSON(w, http.StatusOK, result)
}

type undoResultJSON struct {
	Restored int `json:"restored"`
	Skipped  int `json:"skipped"`
}

// undoGeotags takes back a change of places that the user made: each photo that still has the place the change gave it, and
// that the user may still change, gets back what it had. A photo that was changed again since is left as it is.
func (s *Server) undoGeotags(w http.ResponseWriter, r *http.Request, u access.User) {
	batch := r.PathValue("id")
	photos, err := s.deps.Store.PlaceBatchPhotos(r.Context(), u.ID, batch)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the change")
		return
	}
	check := &changeCheck{s: s, r: r, u: u, byFolder: map[string]error{}}
	allowed := make(map[string]bool, len(photos))
	for _, id := range photos {
		why, err := check.check(id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not check the rights")
			return
		}
		if why == "" {
			allowed[id] = true
		}
	}
	restored, skipped, err := s.deps.Store.UndoPlaces(r.Context(), u.ID, batch, allowed)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrAlreadyUndone):
		writeError(w, http.StatusConflict, "this change has been undone already")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not undo the change")
	default:
		writeJSON(w, http.StatusOK, undoResultJSON{Restored: restored, Skipped: skipped})
	}
}

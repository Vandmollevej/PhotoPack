package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/exif"
	"github.com/Vandmollevej/PhotoPack/server/internal/filewrite"
	"github.com/Vandmollevej/PhotoPack/server/internal/geo"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

const (
	// maxGeotagPhotos is how many photos one change of places may name: every photo of a long holiday, in one go.
	maxGeotagPhotos = 10000
	// maxWrittenPhotos is how many photos one request may write into the files of: every file is read, written and checked, and a
	// request that takes minutes is cut by the web server of DSM.
	maxWrittenPhotos = 500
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
	// Latitude and Longitude are where the place is, in degrees (north and east are positive), for set. Both or neither.
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	// WriteFiles asks for the position to be written into the files of the photos too (JPEG files only). It needs a position.
	WriteFiles bool `json:"write_files"`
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
	// Written is how many files got the position (only when it was asked for), and NotWritten lists the photos whose files did
	// not, and why: their place is changed all the same.
	Written    int          `json:"written"`
	NotWritten []failedJSON `json:"not_written"`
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
		if (req.Latitude == nil) != (req.Longitude == nil) {
			writeError(w, http.StatusBadRequest, "latitude and longitude come together")
			return
		}
		if req.Latitude != nil {
			lat, lon := *req.Latitude, *req.Longitude
			if math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 || (lat == 0 && lon == 0) {
				writeError(w, http.StatusBadRequest, "that is not a position")
				return
			}
		}
		if req.WriteFiles && req.Latitude == nil {
			writeError(w, http.StatusBadRequest, "write_files needs a position")
			return
		}
		if req.WriteFiles && len(req.PhotoIDs) > maxWrittenPhotos {
			writeError(w, http.StatusBadRequest, "photo_ids must name at most 500 photos when the files are written")
			return
		}
	} else if req.Country != "" || req.Place != "" || req.Latitude != nil || req.Longitude != nil || req.WriteFiles {
		writeError(w, http.StatusBadRequest, "country, place, position and write_files are only for set")
		return
	}

	check := &changeCheck{s: s, r: r, u: u, byFolder: map[string]error{}}
	result := geotagResultJSON{Failed: []failedJSON{}, NotWritten: []failedJSON{}}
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
			UserID: u.ID, Action: action, Country: country, Place: req.Place,
			Latitude: req.Latitude, Longitude: req.Longitude, PhotoID: allowed,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not change the places")
			return
		}
		result.BatchID, result.Changed = batch, len(allowed)
		if req.WriteFiles {
			result.Written, result.NotWritten = s.writeFiles(r.Context(), batch, allowed, *req.Latitude, *req.Longitude)
		}
	}
	writeJSON(w, http.StatusOK, result)
}

type undoResultJSON struct {
	Restored int `json:"restored"`
	Skipped  int `json:"skipped"`
	// FilesRestored is how many files were given back what they had before a position was written into them, and FilesSkipped
	// how many were not (somebody changed the file since, or it cannot be written now): their place is given back all the same.
	FilesRestored int `json:"files_restored"`
	FilesSkipped  int `json:"files_skipped"`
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
	photosRestored, skipped, err := s.deps.Store.UndoPlaces(r.Context(), u.ID, batch, allowed)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrAlreadyUndone):
		writeError(w, http.StatusConflict, "this change has been undone already")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not undo the change")
	default:
		filesRestored, filesSkipped := s.restoreFiles(r.Context(), batch, photosRestored)
		writeJSON(w, http.StatusOK, undoResultJSON{
			Restored: len(photosRestored), Skipped: skipped, FilesRestored: filesRestored, FilesSkipped: filesSkipped,
		})
	}
}

// notWritten says in a word why a file was not written.
func notWritten(err error) string {
	switch {
	case errors.Is(err, filewrite.ErrNotSupported):
		return "not supported"
	case errors.Is(err, filewrite.ErrNoAccess):
		return "no write access"
	case errors.Is(err, filewrite.ErrTooBig), errors.Is(err, exif.ErrTooLarge):
		return "too big"
	case errors.Is(err, filewrite.ErrChanged):
		return "file changed"
	}
	return "could not write"
}

// fileOf finds where the file of a photo is.
func (s *Server) fileOf(ctx context.Context, folders map[string]store.Folder, photoID string) (root, rel string, err error) {
	p, err := s.deps.Store.PhotoByID(ctx, photoID)
	if err != nil {
		return "", "", err
	}
	f, ok := folders[p.FolderID]
	if !ok {
		if f, err = s.deps.Store.Folder(ctx, p.FolderID); err != nil {
			return "", "", err
		}
		folders[p.FolderID] = f
	}
	return f.RootPath, p.RelPath, nil
}

// writeFiles writes the position into the JPEG files of the photos of a change, one file at a time, and keeps what each file
// had so that the change can be undone. A file that cannot be written is said, and its place is changed all the same. This
// is the only place where PhotoPack changes a photo file, and only when the person asked for it and DSM lets the package write.
func (s *Server) writeFiles(ctx context.Context, batch string, photoIDs []string, lat, lon float64) (int, []failedJSON) {
	written := 0
	failed := []failedJSON{}
	folders := map[string]store.Folder{}
	for _, id := range photoIDs {
		if !s.cfg.WriteFiles {
			failed = append(failed, failedJSON{PhotoID: id, Error: "switched off"})
			continue
		}
		root, rel, err := s.fileOf(ctx, folders, id)
		if err != nil {
			failed = append(failed, failedJSON{PhotoID: id, Error: "could not write"})
			continue
		}
		back, err := filewrite.SetPosition(root, rel, lat, lon)
		if err != nil {
			failed = append(failed, failedJSON{PhotoID: id, Error: notWritten(err)})
			continue
		}
		saved := s.deps.Store.SaveFileBackup(ctx, batch, store.FileBackup{
			PhotoID: id, HadExif: back.Segment.Present, Segment: back.Segment.Bytes, Latitude: lat, Longitude: lon,
		})
		if saved != nil {
			// What the file had could not be kept, so the change could not be undone: the file is given back what it had.
			_ = filewrite.Restore(root, rel, back, lat, lon)
			failed = append(failed, failedJSON{PhotoID: id, Error: "could not write"})
			continue
		}
		written++
	}
	return written, failed
}

// restoreFiles gives the files of the photos that got their place back what they had before the position was written into
// them. A file that has been changed since, or cannot be written now, is left as it is.
func (s *Server) restoreFiles(ctx context.Context, batch string, photoIDs []string) (restored, skipped int) {
	backups, err := s.deps.Store.FileBackups(ctx, batch)
	if err != nil || len(backups) == 0 {
		return 0, 0
	}
	folders := map[string]store.Folder{}
	for _, id := range photoIDs {
		b, ok := backups[id]
		if !ok {
			continue
		}
		root, rel, err := s.fileOf(ctx, folders, id)
		if err != nil {
			skipped++
			continue
		}
		before := filewrite.Backup{Segment: exif.Segment{Present: b.HadExif, Bytes: b.Segment}}
		if err := filewrite.Restore(root, rel, before, b.Latitude, b.Longitude); err != nil {
			skipped++
			continue
		}
		_ = s.deps.Store.DeleteFileBackup(ctx, batch, id)
		restored++
	}
	return restored, skipped
}

type cityJSON struct {
	Name        string  `json:"name"`
	Country     string  `json:"country"`
	CountryName string  `json:"country_name"`
	Latitude    float64 `json:"latitude"`
	Longitude   float64 `json:"longitude"`
	Population  uint32  `json:"population"`
}

// cities finds cities by the beginning of their name, from the data inside the package, so that a place can be given to
// photos by its name and a position that goes with it. The text that is searched for never leaves the NAS.
func (s *Server) cities(w http.ResponseWriter, r *http.Request, _ access.User) {
	lookup, err := geo.Default()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the list of cities")
		return
	}
	q := r.URL.Query()
	limit := 20
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 50 {
			writeError(w, http.StatusBadRequest, "limit must be 1 to 50")
			return
		}
		limit = n
	}
	text := q.Get("q")
	if len(text) > 100 {
		writeError(w, http.StatusBadRequest, "q must be at most 100 characters")
		return
	}
	found := lookup.SearchCities(text, limit)
	out := make([]cityJSON, 0, len(found))
	for _, c := range found {
		out = append(out, cityJSON{
			Name: c.Name, Country: c.Country, CountryName: lookup.Name(c.Country),
			Latitude: c.Latitude, Longitude: c.Longitude, Population: c.Population,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

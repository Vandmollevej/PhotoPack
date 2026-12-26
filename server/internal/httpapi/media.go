package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/exif"
	"github.com/Vandmollevej/PhotoPack/server/internal/pathsafe"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
	"github.com/Vandmollevej/PhotoPack/server/internal/thumb"
)

// thumbVersion goes into the cache key, so changing how thumbnails are made never serves old ones.
const thumbVersion = 1

// thumbSizes are the sizes a client may ask for: the longest side in pixels.
var thumbSizes = map[string]int{"small": 200, "medium": 400, "large": 1000}

// contentTypes are the types the server answers with. They are set from the file name, never guessed from the
// content, and responses carry nosniff, so a file can never be shown as something it is not.
var contentTypes = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif", ".webp": "image/webp",
	".heic": "image/heic", ".heif": "image/heif", ".tif": "image/tiff", ".tiff": "image/tiff", ".dng": "image/x-adobe-dng",
	".mov": "video/quicktime", ".mp4": "video/mp4", ".m4v": "video/x-m4v", ".avi": "video/x-msvideo",
	".mkv": "video/x-matroska", ".3gp": "video/3gpp",
}

// thumbnailable are the file types the thumbnail maker can read. HEIC, RAW and video need more work (see docs).
var thumbnailable = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".tif": true, ".tiff": true,
}

func extOf(rel string) string { return strings.ToLower(path.Ext(rel)) }

func contentType(rel string) string {
	if t, ok := contentTypes[extOf(rel)]; ok {
		return t
	}
	return "application/octet-stream"
}

// original sends the original file. Range requests work, so a video can be played and a download can be resumed.
func (s *Server) original(w http.ResponseWriter, r *http.Request, u access.User) {
	p, folder, ok := s.readable(w, r, u)
	if !ok {
		return
	}
	serveFile(w, r, folder, p.RelPath)
}

// live sends the video part of a Live Photo.
func (s *Server) live(w http.ResponseWriter, r *http.Request, u access.User) {
	p, folder, ok := s.readable(w, r, u)
	if !ok {
		return
	}
	if p.VideoPath == "" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	serveFile(w, r, folder, p.VideoPath)
}

func serveFile(w http.ResponseWriter, r *http.Request, folder store.Folder, rel string) {
	f, err := pathsafe.Open(folder.RootPath, rel)
	if err != nil {
		fileError(w, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	name := path.Base(rel)
	w.Header().Set("Content-Type", contentType(rel))
	if cd := mime.FormatMediaType("inline", map[string]string{"filename": name}); cd != "" {
		w.Header().Set("Content-Disposition", cd)
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, name, info.ModTime(), f)
}

// fileError answers for a file that could not be opened. A path that leaves the folder looks like a missing file.
func fileError(w http.ResponseWriter, err error) {
	if errors.Is(err, pathsafe.ErrOutside) || errors.Is(err, fs.ErrNotExist) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	writeError(w, http.StatusInternalServerError, "could not open the file")
}

// thumbnail sends a JPEG thumbnail, turned upright. size is small, medium or large; fit is original or square.
func (s *Server) thumbnail(w http.ResponseWriter, r *http.Request, u access.User) {
	size, fit, msg := thumbQuery(r)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	p, folder, ok := s.readable(w, r, u)
	if !ok {
		return
	}
	s.serveThumb(w, r, p, folder, size, fit, "private, max-age=86400")
}

// thumbQuery reads size and fit; msg says what is wrong with them.
func thumbQuery(r *http.Request) (size int, fit thumb.Fit, msg string) {
	q := r.URL.Query()
	sizeName := q.Get("size")
	if sizeName == "" {
		sizeName = "medium"
	}
	size, ok := thumbSizes[sizeName]
	if !ok {
		return 0, 0, "size must be small, medium or large"
	}
	fit = thumb.FitOriginal
	switch q.Get("fit") {
	case "", "original":
	case "square":
		fit = thumb.FitSquare
	default:
		return 0, 0, "fit must be original or square"
	}
	return size, fit, ""
}

// serveThumb sends the thumbnail of a photo that the caller has decided may be seen.
func (s *Server) serveThumb(w http.ResponseWriter, r *http.Request, p store.Photo, folder store.Folder, size int, fit thumb.Fit, cache string) {
	if p.Media == "video" || !thumbnailable[extOf(p.RelPath)] {
		writeError(w, http.StatusUnsupportedMediaType, "there is no thumbnail for this file type yet")
		return
	}

	v := thumbVariant{size: size, fit: fit}
	if cachePath := s.thumbCachePath(p, v); cachePath != "" {
		if f, err := os.Open(cachePath); err == nil {
			defer f.Close()
			sendThumbnail(w, r, p, f, cache)
			return
		}
	}

	// Decoding a big photo uses a lot of memory, so only a few run at once; the rest wait their turn.
	select {
	case s.thumbSem <- struct{}{}:
		defer func() { <-s.thumbSem }()
	case <-r.Context().Done():
		return
	}

	data, err := s.render(folder, p, []thumbVariant{v})
	switch {
	case errors.Is(err, thumb.ErrUnsupported):
		writeError(w, http.StatusUnsupportedMediaType, "there is no thumbnail for this file type yet")
		return
	case errors.Is(err, thumb.ErrBroken):
		writeError(w, http.StatusUnprocessableEntity, "the picture could not be decoded")
		return
	case errors.Is(err, pathsafe.ErrOutside), errors.Is(err, fs.ErrNotExist):
		fileError(w, err)
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not make the thumbnail")
		return
	}
	sendThumbnail(w, r, p, bytes.NewReader(data[0]), cache)
}

// thumbVariant is one thumbnail of a photo: how big, and what shape.
type thumbVariant struct {
	size int
	fit  thumb.Fit
}

// thumbCachePath is where a thumbnail of the photo is kept, or "" when thumbnails are not kept. The name holds the
// size, the shape and what the file looked like, so a changed file never gets an old thumbnail.
func (s *Server) thumbCachePath(p store.Photo, v thumbVariant) string {
	if s.thumbDir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%s|%d|%d|%d|%d", thumbVersion, p.ID, v.size, v.fit, p.Size, p.ModTime.Unix())))
	key := hex.EncodeToString(sum[:])
	return filepath.Join(s.thumbDir, key[:2], key+".jpg")
}

// render makes the thumbnails of a photo, one for each variant, in the order of the variants, from one reading and one
// decoding of the file, and keeps them.
func (s *Server) render(folder store.Folder, p store.Photo, variants []thumbVariant) ([][]byte, error) {
	src, err := pathsafe.Open(folder.RootPath, p.RelPath)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	orientation := 1
	if ext := extOf(p.RelPath); ext == ".jpg" || ext == ".jpeg" {
		if info, err := src.Stat(); err == nil {
			if x, ok := exif.Read(src, info.Size()); ok {
				orientation = x.Orientation
			}
		}
	}
	opts := make([]thumb.Options, len(variants))
	for i, v := range variants {
		opts[i] = thumb.Options{Size: v.size, Fit: v.fit}
	}
	data, err := thumb.RenderAll(src, orientation, opts)
	if err != nil {
		return nil, err
	}
	for i, v := range variants {
		if cachePath := s.thumbCachePath(p, v); cachePath != "" {
			writeCache(cachePath, data[i])
		}
	}
	return data, nil
}

func sendThumbnail(w http.ResponseWriter, r *http.Request, p store.Photo, content io.ReadSeeker, cache string) {
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", cache)
	http.ServeContent(w, r, "thumbnail.jpg", p.ModTime, content)
}

// writeCache keeps a finished thumbnail. It is best effort: a thumbnail that cannot be kept is simply made again.
func writeCache(cachePath string, data []byte) {
	dir := filepath.Dir(cachePath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), cachePath) != nil {
		_ = os.Remove(tmp.Name())
	}
}

// warmVariants are the thumbnails that the app asks for first: the squares view and the other views, both at the
// medium size. The large one, for a single photo on the whole screen, is made when it is asked for.
var warmVariants = []thumbVariant{
	{size: thumbSizes["medium"], fit: thumb.FitSquare},
	{size: thumbSizes["medium"], fit: thumb.FitOriginal},
}

const (
	warmEvery = 5 * time.Minute        // how long to wait before looking for photos without thumbnails again
	warmYield = 250 * time.Millisecond // how long to wait for a thumbnail that someone is waiting for
)

// WarmThumbnails makes the thumbnails of the newest photos ahead of time, in the background, so that they are there the
// first time the app shows them. A thumbnail is made from the whole picture and takes about a second on a NAS, so the
// first look at a library would otherwise be slow. It works on one photo at a time, rests as long as the work took
// (about half of one processor at most), and lets a thumbnail that someone is waiting for go first. It looks again every
// few minutes, because a reading finds new photos. It stops when ctx ends, and does nothing when thumbnails are not kept
// or Config.ThumbsAhead is 0.
func (s *Server) WarmThumbnails(ctx context.Context) {
	if s.thumbDir == "" || s.cfg.ThumbsAhead <= 0 || s.deps.Store == nil {
		return
	}
	for {
		started := time.Now()
		if n := s.warmRound(ctx); n > 0 {
			log.Printf("thumbnails made ahead of time for %d photos in %s", n, time.Since(started).Round(time.Second))
		}
		if !sleepCtx(ctx, warmEvery) {
			return
		}
	}
}

// warmRound goes through the newest photos of every folder, newest first, and makes the thumbnails that are missing.
// It returns for how many photos it made some.
func (s *Server) warmRound(ctx context.Context) (made int) {
	folders, err := s.deps.Store.Folders(ctx)
	if err != nil || len(folders) == 0 {
		return
	}
	byID := make(map[string]store.Folder, len(folders))
	ids := make([]string, 0, len(folders))
	for _, f := range folders {
		byID[f.ID] = f
		ids = append(ids, f.ID)
	}
	cursor := ""
	for done := 0; done < s.cfg.ThumbsAhead; {
		photos, next, err := s.deps.Store.ListPhotos(ctx, store.Query{FolderIDs: ids, Limit: 500, Cursor: cursor})
		if err != nil {
			return
		}
		for _, p := range photos {
			if ctx.Err() != nil || done >= s.cfg.ThumbsAhead {
				return
			}
			done++
			if s.warmOne(ctx, byID[p.FolderID], p) {
				made++
			}
		}
		if next == "" {
			return
		}
		cursor = next
	}
	return made
}

// warmOne makes the thumbnails of one photo that are not there yet.
func (s *Server) warmOne(ctx context.Context, folder store.Folder, p store.Photo) bool {
	if p.Media == "video" || !thumbnailable[extOf(p.RelPath)] {
		return false
	}
	var missing []thumbVariant
	for _, v := range warmVariants {
		if _, err := os.Stat(s.thumbCachePath(p, v)); err != nil {
			missing = append(missing, v)
		}
	}
	if len(missing) == 0 {
		return false
	}
	failedKey := s.thumbCachePath(p, missing[0])
	if _, bad := s.warmFailed[failedKey]; bad {
		return false
	}
	// Whoever is waiting for a thumbnail goes first: while a thumbnail for the app is being made, wait.
	for len(s.thumbSem) > 0 {
		if !sleepCtx(ctx, warmYield) {
			return false
		}
	}
	select {
	case s.warmSem <- struct{}{}:
		defer func() { <-s.warmSem }()
	case <-ctx.Done():
		return false
	}
	started := time.Now()
	if _, err := s.render(folder, p, missing); err != nil {
		s.warmFailed[failedKey] = struct{}{} // a picture that cannot be made into a thumbnail is not tried again until the next start
		return false
	}
	sleepCtx(ctx, time.Duration(float64(time.Since(started))*s.warmPace))
	return true
}

// sleepCtx waits for d, and says false if ctx ended first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

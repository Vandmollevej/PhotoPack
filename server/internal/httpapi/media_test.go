package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/config"
	"github.com/Vandmollevej/PhotoPack/server/internal/exif/exiftest"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

func gradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 255 / max(w, 1)), uint8(y * 255 / max(h, 1)), 128, 255})
		}
	}
	return img
}

func jpegData(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, gradient(w, h), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pngData(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, gradient(w, h)); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func getWith(h http.Handler, target, user string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func jpegDims(t *testing.T, body []byte) (int, int) {
	t.Helper()
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("the answer is not a JPEG: %v", err)
	}
	return cfg.Width, cfg.Height
}

type mediaFixture struct {
	handler http.Handler
	dataDir string
	files   map[string][]byte // the files in the public folder, by name
	secret  []byte            // the file outside every folder, and the file in the private folder
}

const (
	mediaPub = "m-public"
	mediaFam = "m-family"
)

func newMedia(t *testing.T) mediaFixture {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	library := filepath.Join(root, "public-photos")
	family := filepath.Join(root, "private-family")

	put := func(p string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wide := jpegData(t, 600, 300)
	whole := pngData(t, 40, 40)
	files := map[string][]byte{
		"wide.jpg":   wide,
		"turned.jpg": exiftest.Insert(wide, exiftest.Options{Orientation: 6}),
		"small.png":  pngData(t, 30, 60),
		"broken.png": whole[:len(whole)/2],
		"photo.heic": []byte("heic bytes"),
		"clip.mp4":   []byte("mp4 bytes"),
		"live.jpg":   jpegData(t, 20, 10),
		"live.mov":   []byte("mov bytes"),
	}
	for name, data := range files {
		put(filepath.Join(library, name), data)
	}
	secret := jpegData(t, 50, 50)
	put(filepath.Join(family, "secret.jpg"), secret)
	put(filepath.Join(root, "outside", "secret.jpg"), secret)
	if err := os.Symlink(filepath.Join(root, "outside", "secret.jpg"), filepath.Join(library, "leak.jpg")); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(root, "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, f := range []store.Folder{
		{ID: mediaPub, Name: "public-photos", RootPath: library},
		{ID: mediaFam, Name: "private-family", RootPath: family},
	} {
		if err := st.AddFolder(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	taken := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	item := func(id, folder, rel, kind string) store.Photo {
		return store.Photo{ID: id, FolderID: folder, RelPath: rel, Media: kind, TakenAt: taken, ModTime: taken, Size: int64(len(files[rel]))}
	}
	live := item("pic-live", mediaPub, "live.jpg", "live")
	live.VideoPath = "live.mov"
	if err := st.ReplaceFolderPhotos(ctx, mediaPub, []store.Photo{
		item("pic-wide", mediaPub, "wide.jpg", "photo"),
		item("pic-turned", mediaPub, "turned.jpg", "photo"),
		item("pic-png", mediaPub, "small.png", "photo"),
		item("pic-broken", mediaPub, "broken.png", "photo"),
		item("pic-heic", mediaPub, "photo.heic", "photo"),
		item("pic-clip", mediaPub, "clip.mp4", "video"),
		live,
		item("pic-escape", mediaPub, "../outside/secret.jpg", "photo"), // a damaged index entry that points out of the folder
		item("pic-leak", mediaPub, "leak.jpg", "photo"),                // a symlink to a file outside the folder
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceFolderPhotos(ctx, mediaFam, []store.Photo{item("fam-secret", mediaFam, "secret.jpg", "photo")}); err != nil {
		t.Fatal(err)
	}

	all := access.Rights{Read: true, Upload: true, Delete: true, Share: true}
	h := New(config.Config{DataDir: dataDir}, Deps{
		Store: st,
		Access: access.Fake{Grants: map[string]map[access.FolderID]access.Rights{
			"parent": {mediaPub: all, mediaFam: all},
			"guest":  {mediaPub: {Read: true}},
			// The administrator has been given nothing.
		}},
		Auth: headerAuth{
			"parent": {ID: "parent", Name: "parent"},
			"guest":  {ID: "guest", Name: "guest"},
			"admin":  {ID: "admin", Name: "admin", Admin: true},
		},
	}).Handler()
	return mediaFixture{handler: h, dataDir: dataDir, files: files, secret: secret}
}

func TestThumbnailShapes(t *testing.T) {
	fx := newMedia(t)
	for _, tc := range []struct {
		id, query    string
		wantW, wantH int
	}{
		{"pic-wide", "", 400, 200},
		{"pic-wide", "?size=small", 200, 100},
		{"pic-wide", "?size=large", 600, 300}, // never bigger than the picture
		{"pic-wide", "?size=small&fit=square", 200, 200},
		{"pic-wide", "?size=large&fit=square", 300, 300},
		{"pic-turned", "", 200, 400}, // stored on its side, shown upright
		{"pic-png", "?size=small", 30, 60},
		{"pic-live", "", 20, 10}, // the still image of a Live Photo
	} {
		rec := getWith(fx.handler, "/api/v1/photos/"+tc.id+"/thumbnail"+tc.query, "parent", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s%s: status %d: %s", tc.id, tc.query, rec.Code, rec.Body)
		}
		if got := rec.Header().Get("Content-Type"); got != "image/jpeg" {
			t.Errorf("%s%s: Content-Type %q", tc.id, tc.query, got)
		}
		if got := rec.Header().Get("Cache-Control"); !strings.HasPrefix(got, "private") {
			t.Errorf("%s%s: Cache-Control %q", tc.id, tc.query, got)
		}
		if w, h := jpegDims(t, rec.Body.Bytes()); w != tc.wantW || h != tc.wantH {
			t.Errorf("%s%s: %d x %d, want %d x %d", tc.id, tc.query, w, h, tc.wantW, tc.wantH)
		}
	}
}

func TestFinishedThumbnailsAreKept(t *testing.T) {
	fx := newMedia(t)
	count := func() int {
		n := 0
		_ = filepath.WalkDir(filepath.Join(fx.dataDir, "thumbs"), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if strings.HasPrefix(d.Name(), ".tmp-") {
					t.Errorf("a temporary file was left behind: %s", p)
				}
				n++
			}
			return nil
		})
		return n
	}
	first := getWith(fx.handler, "/api/v1/photos/pic-wide/thumbnail?size=small", "parent", nil)
	if count() != 1 {
		t.Fatalf("expected one kept thumbnail, found %d", count())
	}
	second := getWith(fx.handler, "/api/v1/photos/pic-wide/thumbnail?size=small", "parent", nil)
	if count() != 1 || !bytes.Equal(first.Body.Bytes(), second.Body.Bytes()) {
		t.Fatalf("the second answer must come from the kept file: %d files", count())
	}
	getWith(fx.handler, "/api/v1/photos/pic-wide/thumbnail?size=small&fit=square", "parent", nil)
	if count() != 2 {
		t.Fatalf("another shape is another thumbnail, found %d files", count())
	}
}

func TestThumbnailRefusals(t *testing.T) {
	fx := newMedia(t)
	for _, tc := range []struct {
		target string
		want   int
	}{
		{"/api/v1/photos/pic-heic/thumbnail", http.StatusUnsupportedMediaType},
		{"/api/v1/photos/pic-clip/thumbnail", http.StatusUnsupportedMediaType},
		{"/api/v1/photos/pic-broken/thumbnail", http.StatusUnprocessableEntity},
		{"/api/v1/photos/pic-wide/thumbnail?size=huge", http.StatusBadRequest},
		{"/api/v1/photos/pic-wide/thumbnail?fit=round", http.StatusBadRequest},
		{"/api/v1/photos/nope/thumbnail", http.StatusNotFound},
	} {
		if rec := getWith(fx.handler, tc.target, "parent", nil); rec.Code != tc.want {
			t.Errorf("%s: status %d, want %d", tc.target, rec.Code, tc.want)
		}
	}
}

func TestOriginalIsSentUnchangedWithRanges(t *testing.T) {
	fx := newMedia(t)
	wide := fx.files["wide.jpg"]

	rec := getWith(fx.handler, "/api/v1/photos/pic-wide/original", "parent", nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), wide) {
		t.Fatalf("original: %d, %d bytes", rec.Code, rec.Body.Len())
	}
	if got := rec.Header().Get("Content-Type"); got != "image/jpeg" {
		t.Errorf("Content-Type %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, `filename=wide.jpg`) || !strings.HasPrefix(got, "inline") {
		t.Errorf("Content-Disposition %q", got)
	}

	part := getWith(fx.handler, "/api/v1/photos/pic-wide/original", "parent", map[string]string{"Range": "bytes=0-9"})
	if part.Code != http.StatusPartialContent || !bytes.Equal(part.Body.Bytes(), wide[:10]) {
		t.Fatalf("range: %d, %d bytes", part.Code, part.Body.Len())
	}
	if got, want := part.Header().Get("Content-Range"), fmt.Sprintf("bytes 0-9/%d", len(wide)); got != want {
		t.Errorf("Content-Range %q, want %q", got, want)
	}

	for id, want := range map[string]string{"pic-heic": "image/heic", "pic-clip": "video/mp4"} {
		if got := getWith(fx.handler, "/api/v1/photos/"+id+"/original", "parent", nil).Header().Get("Content-Type"); got != want {
			t.Errorf("%s: Content-Type %q, want %q", id, got, want)
		}
	}
}

func TestLivePhotoVideo(t *testing.T) {
	fx := newMedia(t)
	rec := getWith(fx.handler, "/api/v1/photos/pic-live/live", "parent", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "mov bytes" || rec.Header().Get("Content-Type") != "video/quicktime" {
		t.Fatalf("live video: %d %q %q", rec.Code, rec.Body, rec.Header().Get("Content-Type"))
	}
	if rec := getWith(fx.handler, "/api/v1/photos/pic-wide/live", "parent", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("a plain photo has no live video: %d", rec.Code)
	}
}

func TestMediaOfAFolderTheUserMayNotReadDoesNotExist(t *testing.T) {
	fx := newMedia(t)
	kinds := []string{"thumbnail", "original", "live"}
	for _, kind := range kinds {
		missing := getWith(fx.handler, "/api/v1/photos/nope/"+kind, "guest", nil)
		for _, user := range []string{"guest", "admin"} {
			hidden := getWith(fx.handler, "/api/v1/photos/fam-secret/"+kind, user, nil)
			if hidden.Code != http.StatusNotFound || hidden.Body.String() != missing.Body.String() {
				t.Errorf("%s as %s: %d %q (a missing photo answers %q)", kind, user, hidden.Code, hidden.Body, missing.Body)
			}
			if bytes.Contains(hidden.Body.Bytes(), fx.secret) {
				t.Errorf("%s as %s: the private file was sent", kind, user)
			}
		}
	}
	if rec := getWith(fx.handler, "/api/v1/photos/fam-secret/original", "parent", nil); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), fx.secret) {
		t.Fatalf("the owner must get the file: %d", rec.Code)
	}
	for _, kind := range kinds {
		if rec := getWith(fx.handler, "/api/v1/photos/pic-wide/"+kind, "", nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a login: %d", kind, rec.Code)
		}
	}
}

func TestFilesOutsideTheFolderAreNeverSent(t *testing.T) {
	fx := newMedia(t)
	for _, id := range []string{"pic-escape", "pic-leak"} {
		for _, kind := range []string{"original", "thumbnail"} {
			rec := getWith(fx.handler, "/api/v1/photos/"+id+"/"+kind, "parent", nil)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s %s: status %d", id, kind, rec.Code)
			}
			if bytes.Contains(rec.Body.Bytes(), fx.secret) {
				t.Errorf("%s %s: the file outside the folder was sent", id, kind)
			}
		}
	}
}

func TestMediaResponsesCannotBeSniffedOrIndexed(t *testing.T) {
	fx := newMedia(t)
	rec := getWith(fx.handler, "/api/v1/photos/pic-wide/original", "parent", nil)
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options %q", got)
	}
	if got := rec.Header().Get("X-Robots-Tag"); got != "noindex, nofollow, noarchive" {
		t.Errorf("X-Robots-Tag %q", got)
	}
}

func newWarm(t *testing.T, ahead int) (*Server, store.Folder, string) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	lib := filepath.Join(root, "lib")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := store.Folder{ID: "w1", Name: "w", RootPath: lib}
	if err := st.AddFolder(ctx, f); err != nil {
		t.Fatal(err)
	}
	var items []store.Photo
	for i, name := range []string{"a.jpg", "b.jpg", "c.jpg"} {
		if err := os.WriteFile(filepath.Join(lib, name), jpegData(t, 80, 60), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Date(2024, 1, 1+i, 0, 0, 0, 0, time.UTC)
		items = append(items, store.Photo{ID: "p-" + name, FolderID: "w1", RelPath: name, Media: "photo", TakenAt: at, ModTime: at, Size: 10})
	}
	items = append(items, store.Photo{ID: "p-v", FolderID: "w1", RelPath: "v.mp4", Media: "video", TakenAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), ModTime: time.Now(), Size: 1})
	if err := st.SavePhotos(ctx, items); err != nil {
		t.Fatal(err)
	}
	s := New(config.Config{DataDir: filepath.Join(root, "data"), ThumbsAhead: ahead}, Deps{Store: st})
	s.warmPace = 0
	return s, f, lib
}

func TestThumbnailsOfTheNewestPhotosAreMadeAheadOfTime(t *testing.T) {
	s, _, lib := newWarm(t, 100)
	if n := s.warmRound(context.Background()); n != 3 {
		t.Fatalf("three photos got thumbnails, the video did not: %d", n)
	}
	p := store.Photo{ID: "p-a.jpg", Size: 10, ModTime: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)}
	for _, v := range warmVariants {
		if _, err := os.Stat(s.thumbCachePath(p, v)); err != nil {
			t.Fatalf("the thumbnail is kept: %v", err)
		}
	}
	// A second round finds nothing to do.
	if n := s.warmRound(context.Background()); n != 0 {
		t.Fatalf("nothing is made twice: %d", n)
	}
	// And the original is no longer needed to answer.
	if err := os.Remove(filepath.Join(lib, "a.jpg")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.thumbCachePath(p, warmVariants[0])); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyTheNewestPhotosGetThumbnailsAhead(t *testing.T) {
	s, _, _ := newWarm(t, 2)
	if n := s.warmRound(context.Background()); n != 1 {
		// the newest item is the video, so only one photo is among the two newest
		t.Fatalf("one photo is among the two newest: %d", n)
	}
}

func TestWarmingStopsWhenAskedAndCanBeSwitchedOff(t *testing.T) {
	s, _, _ := newWarm(t, 100)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if n := s.warmRound(ctx); n != 0 {
		t.Fatalf("a stopped round makes nothing: %d", n)
	}
	s2, _, _ := newWarm(t, 0)
	done := make(chan struct{})
	go func() { s2.WarmThumbnails(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("with 0 it does nothing and returns")
	}
}

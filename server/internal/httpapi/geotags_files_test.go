package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/config"
	"github.com/Vandmollevej/PhotoPack/server/internal/exif"
	"github.com/Vandmollevej/PhotoPack/server/internal/exif/exiftest"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

var shot = time.Date(2019, 7, 1, 12, 0, 0, 0, time.UTC)

// filesLibrary is a folder with real files: a.jpg and d.jpg (no EXIF data at all) can be written, b.jpg has another position,
// c.heic cannot be written, and the guest may only read.
func filesLibrary(t *testing.T, writeFiles bool) (http.Handler, string) {
	t.Helper()
	ctx := t.Context()
	root := t.TempDir()
	files := map[string][]byte{
		"a.jpg":  exiftest.JPEG(exiftest.Options{Date: "2019:07:01 12:00:00", Orientation: 6}),
		"b.jpg":  exiftest.JPEG(exiftest.Options{Date: "2019:07:02 12:00:00", GPS: exiftest.Position(10, 20)}),
		"c.heic": exiftest.HEIC(exiftest.Options{Date: "2019:07:03 12:00:00"}),
		"d.jpg":  {0xFF, 0xD8, 0xFF, 0xD9},
	}
	var photos []store.Photo
	for name, data := range files {
		p := filepath.Join(root, name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, shot, shot); err != nil {
			t.Fatal(err)
		}
		photos = append(photos, store.Photo{ID: "ph-" + name, FolderID: "f-files", RelPath: name, Media: "photo", TakenAt: shot, ModTime: shot, Size: int64(len(data))})
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.AddFolder(ctx, store.Folder{ID: "f-files", Name: "files", RootPath: root}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceFolderPhotos(ctx, "f-files", photos); err != nil {
		t.Fatal(err)
	}
	all := access.Rights{Read: true, Upload: true, Delete: true, Share: true}
	return New(config.Config{WriteFiles: writeFiles}, Deps{
		Store: st,
		Access: access.Fake{Grants: map[string]map[access.FolderID]access.Rights{
			"parent": {"f-files": all},
			"guest":  {"f-files": {Read: true}},
		}},
		Auth: headerAuth{"parent": {ID: "parent", Name: "parent"}, "guest": {ID: "guest", Name: "guest"}},
	}).Handler(), root
}

func fileOf(t *testing.T, root, name string) ([]byte, exif.Info) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	info, _ := exif.Read(bytes.NewReader(data), int64(len(data)))
	return data, info
}

const paris = `"country":"FR","place":"Paris","latitude":48.8566,"longitude":2.3522`

func TestAPositionIsWrittenIntoTheFilesWhenItIsAskedFor(t *testing.T) {
	h, root := filesLibrary(t, true)
	before := map[string][]byte{}
	for _, n := range []string{"a.jpg", "b.jpg", "c.heic", "d.jpg"} {
		before[n], _ = fileOf(t, root, n)
	}
	res, code := edit(t, h, "parent", `{"photo_ids":["ph-a.jpg","ph-b.jpg","ph-c.heic","ph-d.jpg"],"action":"set",`+paris+`,"write_files":true}`)
	if code != http.StatusOK || res.Changed != 4 || res.BatchID == "" || res.Written != 3 {
		t.Fatalf("%d %+v", code, res)
	}
	if len(res.NotWritten) != 1 || res.NotWritten[0].PhotoID != "ph-c.heic" || res.NotWritten[0].Error != "not supported" {
		t.Fatalf("only the HEIC file is not written: %+v", res.NotWritten)
	}
	for _, n := range []string{"a.jpg", "b.jpg", "d.jpg"} {
		data, info := fileOf(t, root, n)
		if !info.HasPosition || info.Latitude < 48.85 || info.Latitude > 48.86 || info.Longitude < 2.35 || info.Longitude > 2.36 {
			t.Errorf("%s has no position: %+v", n, info)
		}
		st, _ := os.Stat(filepath.Join(root, n))
		if !st.ModTime().Equal(shot) {
			t.Errorf("%s: the time of the file changed to %v", n, st.ModTime())
		}
		if bytes.Equal(data, before[n]) {
			t.Errorf("%s is not changed", n)
		}
	}
	if _, info := fileOf(t, root, "a.jpg"); info.Orientation != 6 || !info.TakenAt.Equal(shot) {
		t.Errorf("the turn and the date of a.jpg are kept: %+v", info)
	}
	if data, _ := fileOf(t, root, "c.heic"); !bytes.Equal(data, before["c.heic"]) {
		t.Error("the HEIC file was changed")
	}
	// The place is given to all four, also to the one whose file is not written.
	if got := photoIDs(t, h, "/api/v1/photos?country=FR&place=Paris", "parent"); len(strings.Split(got, ",")) != 4 {
		t.Fatalf("by place: %q", got)
	}
	rec := get(h, "/api/v1/photos/ph-c.heic", "parent")
	var p photoJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.Latitude == nil || *p.Latitude != 48.8566 {
		t.Fatalf("the photo has the position that was given: %s", rec.Body)
	}
}

func TestTheFilesAreNotChangedUnlessTheyAreAskedFor(t *testing.T) {
	h, root := filesLibrary(t, true)
	before, _ := fileOf(t, root, "a.jpg")
	res, code := edit(t, h, "parent", `{"photo_ids":["ph-a.jpg"],"action":"set",`+paris+`}`)
	if code != http.StatusOK || res.Changed != 1 || res.Written != 0 || len(res.NotWritten) != 0 {
		t.Fatalf("%d %+v", code, res)
	}
	if after, _ := fileOf(t, root, "a.jpg"); !bytes.Equal(before, after) {
		t.Fatal("a file was changed that nobody asked to change")
	}
	// A country alone has no position to write.
	res, code = edit(t, h, "parent", `{"photo_ids":["ph-a.jpg"],"action":"set","country":"SE"}`)
	if code != http.StatusOK || res.Written != 0 {
		t.Fatalf("%d %+v", code, res)
	}
	if after, _ := fileOf(t, root, "a.jpg"); !bytes.Equal(before, after) {
		t.Fatal("a file was changed")
	}
}

func TestNoFileIsWrittenWhenTheFeatureIsSwitchedOff(t *testing.T) {
	h, root := filesLibrary(t, false)
	before, _ := fileOf(t, root, "a.jpg")
	res, code := edit(t, h, "parent", `{"photo_ids":["ph-a.jpg","ph-b.jpg"],"action":"set",`+paris+`,"write_files":true}`)
	if code != http.StatusOK || res.Changed != 2 || res.Written != 0 || len(res.NotWritten) != 2 || res.NotWritten[0].Error != "switched off" {
		t.Fatalf("%d %+v", code, res)
	}
	if after, _ := fileOf(t, root, "a.jpg"); !bytes.Equal(before, after) {
		t.Fatal("a file was changed")
	}
	if got := photoIDs(t, h, "/api/v1/photos?country=FR", "parent"); got == "" {
		t.Fatal("the place is given all the same")
	}
}

func TestWhoMayOnlyReadCannotWriteFiles(t *testing.T) {
	h, root := filesLibrary(t, true)
	before, _ := fileOf(t, root, "a.jpg")
	res, code := edit(t, h, "guest", `{"photo_ids":["ph-a.jpg"],"action":"set",`+paris+`,"write_files":true}`)
	if code != http.StatusOK || res.Changed != 0 || res.Written != 0 || len(res.Failed) != 1 || res.Failed[0].Error != "not allowed" {
		t.Fatalf("%d %+v", code, res)
	}
	if after, _ := fileOf(t, root, "a.jpg"); !bytes.Equal(before, after) {
		t.Fatal("a file was changed by somebody who may only read")
	}
}

func TestAFolderThatPhotoPackMayNotWriteInSaysSoAndKeepsThePlace(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder cannot be made read-only here, or the user may write everywhere")
	}
	h, root := filesLibrary(t, true)
	if err := os.Chmod(root, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(root, 0o755)
	before, _ := fileOf(t, root, "a.jpg")
	res, code := edit(t, h, "parent", `{"photo_ids":["ph-a.jpg"],"action":"set",`+paris+`,"write_files":true}`)
	if code != http.StatusOK || res.Changed != 1 || res.Written != 0 || len(res.NotWritten) != 1 || res.NotWritten[0].Error != "no write access" {
		t.Fatalf("%d %+v", code, res)
	}
	if after, _ := fileOf(t, root, "a.jpg"); !bytes.Equal(before, after) {
		t.Fatal("the file was changed")
	}
	if got := photoIDs(t, h, "/api/v1/photos?country=FR", "parent"); got != "ph-a.jpg" {
		t.Fatalf("the place is given: %q", got)
	}
}

func TestTheFilesAreGivenBackWhatTheyHadWhenTheChangeIsUndone(t *testing.T) {
	h, root := filesLibrary(t, true)
	names := []string{"a.jpg", "b.jpg", "d.jpg"}
	before := map[string][]byte{}
	for _, n := range names {
		before[n], _ = fileOf(t, root, n)
	}
	res, _ := edit(t, h, "parent", `{"photo_ids":["ph-a.jpg","ph-b.jpg","ph-d.jpg"],"action":"set",`+paris+`,"write_files":true}`)
	if res.Written != 3 {
		t.Fatalf("%+v", res)
	}
	// Somebody gives d.jpg another position meanwhile (outside PhotoPack): it is not given back what it had.
	other, _, err := exif.SetPosition(mustRead(t, root, "d.jpg"), 10, 20)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "d.jpg"), other, 0o644); err != nil {
		t.Fatal(err)
	}

	rec := send(h, http.MethodPost, "/api/v1/geotags/"+res.BatchID+"/undo", "parent", "")
	var undone undoResultJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &undone); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if undone.Restored != 3 || undone.FilesRestored != 2 || undone.FilesSkipped != 1 {
		t.Fatalf("%+v", undone)
	}
	for _, n := range []string{"a.jpg", "b.jpg"} {
		if got, _ := fileOf(t, root, n); !bytes.Equal(got, before[n]) {
			t.Errorf("%s is not what it was", n)
		}
		st, _ := os.Stat(filepath.Join(root, n))
		if !st.ModTime().Equal(shot) {
			t.Errorf("%s: the time of the file is %v", n, st.ModTime())
		}
	}
	if got, _ := fileOf(t, root, "d.jpg"); !bytes.Equal(got, other) {
		t.Error("a file that somebody else changed was overwritten")
	}
	// The places are back as they were, in the index.
	if got := photoIDs(t, h, "/api/v1/photos?country=FR", "parent"); got != "" {
		t.Fatalf("%q", got)
	}
}

func mustRead(t *testing.T, root, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestARequestToWriteFilesIsCheckedBeforeAnythingIsDone(t *testing.T) {
	h, root := filesLibrary(t, true)
	before, _ := fileOf(t, root, "a.jpg")
	many := make([]string, 501)
	for i := range many {
		many[i] = fmt.Sprintf("%q", fmt.Sprintf("p%d", i))
	}
	for name, body := range map[string]string{
		"write without a position":     `{"photo_ids":["ph-a.jpg"],"action":"set","country":"FR","write_files":true}`,
		"half a position":              `{"photo_ids":["ph-a.jpg"],"action":"set","country":"FR","latitude":48.8}`,
		"a position that is not":       `{"photo_ids":["ph-a.jpg"],"action":"set","country":"FR","latitude":91,"longitude":2}`,
		"the position 0, 0":            `{"photo_ids":["ph-a.jpg"],"action":"set","country":"FR","latitude":0,"longitude":0}`,
		"beyond the date line":         `{"photo_ids":["ph-a.jpg"],"action":"set","country":"FR","latitude":1,"longitude":181}`,
		"too many photos to write":     `{"photo_ids":[` + strings.Join(many, ",") + `],"action":"set",` + paris + `,"write_files":true}`,
		"a position with clear":        `{"photo_ids":["ph-a.jpg"],"action":"clear","latitude":1,"longitude":2}`,
		"write with reset":             `{"photo_ids":["ph-a.jpg"],"action":"reset","write_files":true}`,
		"a position that is a text":    `{"photo_ids":["ph-a.jpg"],"action":"set","country":"FR","latitude":"north","longitude":2}`,
		"a position, not a number yet": `{"photo_ids":["ph-a.jpg"],"action":"set","country":"FR","latitude":null,"longitude":2}`,
	} {
		if _, code := edit(t, h, "parent", body); code != http.StatusBadRequest {
			t.Errorf("%s answered %d", name, code)
		}
	}
	if after, _ := fileOf(t, root, "a.jpg"); !bytes.Equal(before, after) {
		t.Fatal("a refused request changed a file")
	}
}

func TestMoreThanFiveHundredPhotosCanBeGivenAPlaceWhenNoFileIsWritten(t *testing.T) {
	h, _ := filesLibrary(t, true)
	many := make([]string, 501)
	for i := range many {
		many[i] = fmt.Sprintf("%q", fmt.Sprintf("p%d", i))
	}
	res, code := edit(t, h, "parent", `{"photo_ids":[`+strings.Join(many, ",")+`],"action":"set","country":"FR"}`)
	if code != http.StatusOK || res.Changed != 0 || len(res.Failed) != 501 {
		t.Fatalf("%d changed %d, failed %d", code, res.Changed, len(res.Failed))
	}
}

func TestCitiesAreFoundByTheirName(t *testing.T) {
	h, _ := filesLibrary(t, true)
	rec := get(h, "/api/v1/cities?q=Paris&limit=5", "guest")
	var found []cityJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &found); err != nil || rec.Code != http.StatusOK || len(found) == 0 || len(found) > 5 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if first := found[0]; first.Name != "Paris" || first.Country != "FR" || first.CountryName != "France" || first.Latitude < 48 || first.Latitude > 49 || first.Population < 1_000_000 {
		t.Fatalf("%+v", first)
	}
	// Marks on the letters do not matter, and a short text finds nothing.
	rec = get(h, "/api/v1/cities?q=aarhus", "parent")
	if err := json.Unmarshal(rec.Body.Bytes(), &found); err != nil || len(found) == 0 {
		t.Fatalf("aarhus: %s", rec.Body)
	}
	rec = get(h, "/api/v1/cities?q=a", "parent")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("a short text: %d %s", rec.Code, rec.Body)
	}
	for _, q := range []string{"limit=0", "limit=51", "limit=x", "q=" + strings.Repeat("a", 101)} {
		if rec := get(h, "/api/v1/cities?"+q, "parent"); rec.Code != http.StatusBadRequest {
			t.Errorf("%s answered %d", q[:min(len(q), 12)], rec.Code)
		}
	}
	if rec := get(h, "/api/v1/cities?q=paris", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("not logged in: %d", rec.Code)
	}
}

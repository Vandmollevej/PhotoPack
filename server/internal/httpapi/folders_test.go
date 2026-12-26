package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/config"
	"github.com/Vandmollevej/PhotoPack/server/internal/exif/exiftest"
	"github.com/Vandmollevej/PhotoPack/server/internal/scan"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

type attachFixture struct {
	handler http.Handler
	scanner *scan.Scanner
	grants  map[string]map[access.FolderID]access.Rights
	root    string // the allowed place, like /volume1
	outside string
}

func newAttach(t *testing.T) attachFixture {
	t.Helper()
	tmp := t.TempDir()
	root := filepath.Join(tmp, "volume1")
	outside := filepath.Join(tmp, "outside")
	mk := func(p string) {
		t.Helper()
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put := func(p string, data []byte) {
		t.Helper()
		mk(filepath.Dir(p))
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	date := func(d string) []byte { return exiftest.JPEG(exiftest.Options{Date: d}) }
	put(filepath.Join(root, "photo", "2024", "a.jpg"), date("2024:05:06 07:08:09"))
	put(filepath.Join(root, "photo", "b.jpg"), date("2024:05:07 07:08:09"))
	put(filepath.Join(root, "private-family", "secret.jpg"), date("2024:06:01 07:08:09"))
	mk(filepath.Join(root, "@eaDir"))
	put(filepath.Join(outside, "x.jpg"), date("2024:07:01 07:08:09"))
	if err := os.Symlink(outside, filepath.Join(root, "leak")); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st, err := store.Open(filepath.Join(tmp, "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sc := scan.New(ctx, st)

	grants := map[string]map[access.FolderID]access.Rights{"parent": {}, "guest": {}, "admin": {}}
	h := New(config.Config{DataDir: filepath.Join(tmp, "data"), AllowedRoots: []string{root}}, Deps{
		Store:   st,
		Scanner: sc,
		Access:  access.Fake{Grants: grants},
		Auth: headerAuth{
			"parent": {ID: "parent", Name: "parent"},
			"guest":  {ID: "guest", Name: "guest"},
			"admin":  {ID: "admin", Name: "admin", Admin: true},
		},
	}).Handler()
	return attachFixture{handler: h, scanner: sc, grants: grants, root: root, outside: outside}
}

func post(h http.Handler, target, user, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func attachBody(name, path string) string {
	b, _ := json.Marshal(map[string]string{"name": name, "path": path})
	return string(b)
}

func TestAnAdministratorAttachesAFolderAndItIsScanned(t *testing.T) {
	fx := newAttach(t)
	rec := post(fx.handler, "/api/v1/folders", "admin", attachBody("Photo", filepath.Join(fx.root, "photo")))
	if rec.Code != http.StatusCreated {
		t.Fatalf("attach: %d %s", rec.Code, rec.Body)
	}
	var created folderJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.Name != "Photo" || created.ID == "" {
		t.Fatalf("answer: %s", rec.Body)
	}
	fx.scanner.Wait()

	// Being an administrator gives no access to what is in the folder: the rights come from DSM, and nobody has any yet.
	if got, code := list(t, fx.handler, "/api/v1/photos", "admin"); code != 200 || len(got.Items) != 0 {
		t.Fatalf("the administrator sees %d photos without a grant", len(got.Items))
	}
	fx.grants["parent"][access.FolderID(created.ID)] = access.Rights{Read: true}
	got, code := list(t, fx.handler, "/api/v1/photos", "parent")
	if code != 200 || len(got.Items) != 2 {
		t.Fatalf("a user with a grant sees the two photos that were found: %d %+v", code, got)
	}
	if got.Items[0].Name != "b.jpg" || got.Items[1].Name != "a.jpg" {
		t.Fatalf("newest first: %+v", got.Items)
	}
}

func TestOnlyAnAdministratorMaySetFoldersUp(t *testing.T) {
	fx := newAttach(t)
	body := attachBody("Photo", filepath.Join(fx.root, "photo"))
	for _, user := range []string{"parent", "guest"} {
		for _, tc := range []struct{ method, target string }{
			{http.MethodPost, "/api/v1/folders"},
			{http.MethodPost, "/api/v1/folders/anything/scan"},
			{http.MethodGet, "/api/v1/admin/directories"},
		} {
			req := httptest.NewRequest(tc.method, tc.target, strings.NewReader(body))
			req.Header.Set("X-Test-User", user)
			rec := httptest.NewRecorder()
			fx.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %s as %s: %d", tc.method, tc.target, user, rec.Code)
			}
		}
	}
	if rec := post(fx.handler, "/api/v1/folders", "", body); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a login: %d", rec.Code)
	}
	if got, _ := list(t, fx.handler, "/api/v1/photos", "parent"); len(got.Items) != 0 {
		t.Fatal("nothing was attached")
	}
}

func TestFoldersThatMayNotBeAttached(t *testing.T) {
	fx := newAttach(t)
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"the whole volume":           {attachBody("All", fx.root), http.StatusBadRequest},
		"outside the allowed places": {attachBody("X", fx.outside), http.StatusBadRequest},
		"a link out of the volume":   {attachBody("X", filepath.Join(fx.root, "leak")), http.StatusBadRequest},
		"a system folder":            {attachBody("X", filepath.Join(fx.root, "@eaDir")), http.StatusBadRequest},
		"a folder that is not there": {attachBody("X", filepath.Join(fx.root, "nope")), http.StatusBadRequest},
		"a relative path":            {attachBody("X", "volume1/photo"), http.StatusBadRequest},
		"no name":                    {attachBody("  ", filepath.Join(fx.root, "photo")), http.StatusBadRequest},
		"a name with a line break":   {attachBody("a\nb", filepath.Join(fx.root, "photo")), http.StatusBadRequest},
		"a name that is too long":    {attachBody(strings.Repeat("x", 101), filepath.Join(fx.root, "photo")), http.StatusBadRequest},
		"an unknown field":           {`{"name":"X","path":"` + filepath.Join(fx.root, "photo") + `","extra":1}`, http.StatusBadRequest},
		"not JSON":                   {"photo", http.StatusBadRequest},
		"two objects":                {attachBody("X", filepath.Join(fx.root, "photo")) + `{}`, http.StatusBadRequest},
	} {
		if rec := post(fx.handler, "/api/v1/folders", "admin", tc.body); rec.Code != tc.want {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}

	// The same folder twice.
	ok := attachBody("Photo", filepath.Join(fx.root, "photo"))
	if rec := post(fx.handler, "/api/v1/folders", "admin", ok); rec.Code != http.StatusCreated {
		t.Fatalf("first: %d %s", rec.Code, rec.Body)
	}
	if rec := post(fx.handler, "/api/v1/folders", "admin", ok); rec.Code != http.StatusConflict {
		t.Fatalf("second: %d %s", rec.Code, rec.Body)
	}
	fx.scanner.Wait()
}

func TestAFolderCanBeScannedAgain(t *testing.T) {
	fx := newAttach(t)
	rec := post(fx.handler, "/api/v1/folders", "admin", attachBody("Photo", filepath.Join(fx.root, "photo")))
	var created folderJSON
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	fx.scanner.Wait()
	fx.grants["parent"][access.FolderID(created.ID)] = access.Rights{Read: true}

	if err := os.WriteFile(filepath.Join(fx.root, "photo", "c.jpg"),
		exiftest.JPEG(exiftest.Options{Date: "2024:08:01 07:08:09"}), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := list(t, fx.handler, "/api/v1/photos", "parent"); len(got.Items) != 2 {
		t.Fatalf("a new file is not in the index before a scan: %d", len(got.Items))
	}
	if rec := post(fx.handler, "/api/v1/folders/"+created.ID+"/scan", "admin", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("scan: %d %s", rec.Code, rec.Body)
	}
	fx.scanner.Wait()
	if got, _ := list(t, fx.handler, "/api/v1/photos", "parent"); len(got.Items) != 3 {
		t.Fatalf("after the scan: %d", len(got.Items))
	}
	if rec := post(fx.handler, "/api/v1/folders/nope/scan", "admin", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("a folder that is not attached: %d", rec.Code)
	}
}

func TestAdministratorsCanBrowseForAFolder(t *testing.T) {
	fx := newAttach(t)
	type answer struct {
		Path        string   `json:"path"`
		Directories []string `json:"directories"`
	}
	read := func(target string) (answer, int) {
		rec := getWith(fx.handler, target, "admin", nil)
		var a answer
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
				t.Fatal(err)
			}
		}
		return a, rec.Code
	}

	if a, code := read("/api/v1/admin/directories"); code != 200 || len(a.Directories) != 1 {
		t.Fatalf("the allowed places: %d %+v", code, a)
	}
	a, code := read("/api/v1/admin/directories?path=" + fx.root)
	if code != 200 || strings.Join(a.Directories, ",") != "photo,private-family" {
		t.Fatalf("the shares, without system folders and links: %d %+v", code, a)
	}
	if a, code := read("/api/v1/admin/directories?path=" + filepath.Join(fx.root, "photo")); code != 200 || strings.Join(a.Directories, ",") != "2024" {
		t.Fatalf("inside a share: %d %+v", code, a)
	}
	for _, target := range []string{
		"/api/v1/admin/directories?path=" + fx.outside,
		"/api/v1/admin/directories?path=" + filepath.Join(fx.root, "leak"),
		"/api/v1/admin/directories?path=" + filepath.Join(fx.root, "nope"),
		"/api/v1/admin/directories?path=relative",
	} {
		if _, code := read(target); code != http.StatusBadRequest {
			t.Errorf("%s: %d", target, code)
		}
	}
}

func TestTheNoIndexAndNosniffHeadersAlsoCoverTheAdminAnswers(t *testing.T) {
	fx := newAttach(t)
	rec := post(fx.handler, "/api/v1/folders", "admin", attachBody("Photo", filepath.Join(fx.root, "photo")))
	fx.scanner.Wait()
	if rec.Header().Get("X-Robots-Tag") == "" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers: %v", rec.Header())
	}
}

func TestAnAdministratorSeesHowTheReadingOfEachFolderWent(t *testing.T) {
	fx := newAttach(t)
	rec := post(fx.handler, "/api/v1/folders", "admin", attachBody("Photo", filepath.Join(fx.root, "photo")))
	if rec.Code != http.StatusCreated {
		t.Fatalf("attach: %d %s", rec.Code, rec.Body)
	}
	var created folderJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	fx.scanner.Wait()

	rec = get(fx.handler, "/api/v1/admin/scans", "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("scans: %d %s", rec.Code, rec.Body)
	}
	var got []scanJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got) != 1 {
		t.Fatalf("one folder has been read: %v %s", err, rec.Body)
	}
	if s := got[0]; s.FolderID != created.ID || s.Name != "Photo" || s.State != "done" || s.Items != 2 || s.Read != 2 || s.Reused != 0 || s.Unreadable != 0 || s.StartedAt == "" || s.Error != "" {
		t.Fatalf("how the reading went: %+v", s)
	}

	for user, want := range map[string]int{"parent": http.StatusForbidden, "guest": http.StatusForbidden, "": http.StatusUnauthorized} {
		if rec := get(fx.handler, "/api/v1/admin/scans", user); rec.Code != want {
			t.Fatalf("%q: %d, want %d", user, rec.Code, want)
		}
	}
}

func TestWithoutAFolderThereIsNothingToSay(t *testing.T) {
	fx := newAttach(t)
	rec := get(fx.handler, "/api/v1/admin/scans", "admin")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("an empty list, not null: %d %s", rec.Code, rec.Body)
	}
}

func TestAFolderThatPhotoPackMayNotReadIsRefusedWithWhatToDo(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file permissions do not stop this user")
	}
	fx := newAttach(t)
	locked := filepath.Join(fx.root, "private-family")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	rec := post(fx.handler, "/api/v1/folders", "admin", attachBody("Family", locked))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "read access") {
		t.Fatalf("attaching a folder that may not be read: %d %s", rec.Code, rec.Body)
	}
	rec = get(fx.handler, "/api/v1/admin/directories?path="+locked, "admin")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "read access") {
		t.Fatalf("listing a folder that may not be read: %d %s", rec.Code, rec.Body)
	}
	if rec := get(fx.handler, "/api/v1/admin/scans", "admin"); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("nothing was attached, so nothing was read: %s", rec.Body)
	}
}

// fakeReporter is a Scanner that says what the readings are doing.
type fakeReporter struct{ states map[string]scan.State }

func (fakeReporter) Queue(string) {}

func (r fakeReporter) Statuses() []scan.Status {
	var out []scan.Status
	for id, st := range r.states {
		out = append(out, scan.Status{FolderID: id, State: st})
	}
	return out
}

func TestAFolderThatIsBeingReadForTheFirstTimeSaysSo(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	put := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09"}), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"first", "again", "idle"} {
		root := filepath.Join(tmp, id)
		put(filepath.Join(root, "a.jpg"))
		if err := st.AddFolder(ctx, store.Folder{ID: id, Name: id, RootPath: root}); err != nil {
			t.Fatal(err)
		}
	}
	// "again" has been read to the end before, so its list is whole even while it is read once more.
	real := scan.New(ctx, st)
	real.Queue("again")
	real.Wait()

	grants := map[string]map[access.FolderID]access.Rights{"u": {"first": {Read: true}, "again": {Read: true}, "idle": {Read: true}}}
	h := New(config.Config{DataDir: filepath.Join(tmp, "data")}, Deps{
		Store:   st,
		Scanner: fakeReporter{states: map[string]scan.State{"first": scan.Reading, "again": scan.Reading, "idle": scan.Done}},
		Access:  access.Fake{Grants: grants},
		Auth:    headerAuth{"u": {ID: "u", Name: "u"}},
	}).Handler()
	rec := get(h, "/api/v1/folders", "u")
	var list []folderJSON
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list) != 3 {
		t.Fatalf("folders: %d %s", rec.Code, rec.Body)
	}
	reading := map[string]bool{}
	for _, f := range list {
		reading[f.ID] = f.Reading
	}
	if !reading["first"] || reading["again"] || reading["idle"] {
		t.Fatalf("only the folder that is being read for the first time says so: %v", reading)
	}
}

func TestAttachingAFolderSaysItsFirstReadingHasBegunAndLaterThatItIsDone(t *testing.T) {
	fx := newAttach(t)
	rec := post(fx.handler, "/api/v1/folders", "admin", attachBody("Photo", filepath.Join(fx.root, "photo")))
	var created folderJSON
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &created) != nil || !created.Reading {
		t.Fatalf("attach: %d %s", rec.Code, rec.Body)
	}
	fx.scanner.Wait()
	fx.grants["parent"][access.FolderID(created.ID)] = access.Rights{Read: true}
	rec = get(fx.handler, "/api/v1/folders", "parent")
	var list []folderJSON
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list) != 1 || list[0].Reading {
		t.Fatalf("when the reading is done, the folder no longer says it is being read: %d %s", rec.Code, rec.Body)
	}
}

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/config"
	"github.com/Vandmollevej/PhotoPack/server/internal/dsm"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// This file runs the API with the real DSM code (the session, the login check and the rights) against a made-up DSM. It is
// the test of requirement R31 as DSM would see it: the private folder must be hidden from everyone it is not shared with.

// dsmRunner is authenticate.cgi: a session is good when its id is a key of users.
type dsmRunner struct {
	users map[string]string
	err   error
}

func (r dsmRunner) Run(_ context.Context, env []string) (string, error) {
	if r.err != nil {
		return "", r.err
	}
	for _, e := range env {
		if sid, ok := strings.CutPrefix(e, "HTTP_COOKIE=id="); ok {
			return r.users[sid], nil
		}
	}
	return "", nil
}

// madeUpDSM is File Station: what each session may do in each share.
type madeUpDSM struct {
	rights map[string]map[string]bool // session -> File Station path -> may read and write and delete
	real   map[string]string
	down   bool
}

func (d *madeUpDSM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if d.down {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	_ = r.ParseForm()
	c, err := r.Cookie("id")
	if err != nil || d.rights[c.Value] == nil {
		_, _ = w.Write([]byte(`{"success":false,"error":{"code":119}}`))
		return
	}
	var paths []string
	_ = json.Unmarshal([]byte(r.PostForm.Get("path")), &paths)
	if len(paths) != 1 || !d.rights[c.Value][paths[0]] {
		_, _ = w.Write([]byte(`{"success":true,"data":{"files":[{"code":408}]}}`))
		return
	}
	out := `{"success":true,"data":{"files":[{"additional":{"real_path":"` + d.real[paths[0]] +
		`","perm":{"acl":{"append":true,"del":true,"exec":true,"read":true,"write":true}}}}]}}`
	_, _ = w.Write([]byte(out))
}

func newDSMLibrary(t *testing.T, runner dsmRunner, dsmServer *madeUpDSM) (http.Handler, *httptest.Server) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, f := range []store.Folder{
		{ID: famID, Name: "private-family", RootPath: "/volume1/photo/private-family"},
		{ID: pubID, Name: "public-photos", RootPath: "/volume1/photo/public-photos"},
	} {
		if err := st.AddFolder(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	taken := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	mk := func(id, folder string, n int) store.Photo {
		return store.Photo{ID: id, FolderID: folder, RelPath: id + ".jpg", Media: "photo", TakenAt: taken.Add(time.Duration(n) * time.Hour), Width: 4, Height: 3}
	}
	if err := st.ReplaceFolderPhotos(ctx, famID, []store.Photo{mk(famPic, famID, 1)}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceFolderPhotos(ctx, pubID, []store.Photo{mk(pubPic, pubID, 2)}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(dsmServer)
	t.Cleanup(srv.Close)
	groups := func(name string) ([]string, error) {
		if name == "Admin" {
			return []string{"users", "administrators"}, nil
		}
		return []string{"users"}, nil
	}
	h := New(config.Config{}, Deps{
		Store:  st,
		Auth:   dsm.NewAuthenticator(runner, groups, dsm.Options{Lifetime: time.Nanosecond, RefusedLifetime: time.Nanosecond}),
		Access: dsm.NewFileStation(srv.URL, st, dsm.FileStationOptions{Lifetime: time.Nanosecond}),
	}).Handler()
	return h, srv
}

func dsmGet(h http.Handler, path, cookie string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.RemoteAddr = "127.0.0.1:50000"
	req.Header.Set("X-Real-IP", "198.51.100.7")
	req.Header.Set("X-SYNO-TOKEN", "TOKEN-ABCD01")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func theDSM() (dsmRunner, *madeUpDSM) {
	return dsmRunner{users: map[string]string{"SESSION-PARENT": "parent", "SESSION-GUEST": "guest", "SESSION-ADMIN": "Admin"}},
		&madeUpDSM{
			rights: map[string]map[string]bool{
				"SESSION-PARENT": {"/photo/private-family": true, "/photo/public-photos": true},
				"SESSION-GUEST":  {"/photo/public-photos": true},
				"SESSION-ADMIN":  {}, // an administrator of DSM, who has been given no folder
			},
			real: map[string]string{"/photo/private-family": "/volume1/photo/private-family", "/photo/public-photos": "/volume1/photo/public-photos"},
		}
}

func folderNames(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var out []folderJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range out {
		names = append(names, f.Name)
	}
	return names
}

func TestThePrivateFolderIsHiddenFromEveryoneDsmDoesNotShowItTo(t *testing.T) {
	runner, d := theDSM()
	h, _ := newDSMLibrary(t, runner, d)

	if got := folderNames(t, dsmGet(h, "/api/v1/folders", "id=SESSION-PARENT")); strings.Join(got, ",") != "private-family,public-photos" {
		t.Fatalf("the owner: %v", got)
	}
	if got := folderNames(t, dsmGet(h, "/api/v1/folders", "id=SESSION-GUEST")); strings.Join(got, ",") != "public-photos" {
		t.Fatalf("a guest: %v", got)
	}
	if got := folderNames(t, dsmGet(h, "/api/v1/folders", "id=SESSION-ADMIN")); len(got) != 0 {
		t.Fatalf("an administrator of DSM has no folders of his own and sees none: %v", got)
	}

	// The photos too: the guest sees the public one and nothing of the private one, not even that it exists.
	guest := dsmGet(h, "/api/v1/photos/"+famPic, "id=SESSION-GUEST")
	missing := dsmGet(h, "/api/v1/photos/no-such-photo", "id=SESSION-GUEST")
	if guest.Code != http.StatusNotFound || guest.Body.String() != missing.Body.String() {
		t.Fatalf("a private photo looks different from a missing one: %d %q / %d %q", guest.Code, guest.Body, missing.Code, missing.Body)
	}
	for _, kind := range []string{"", "/thumbnail", "/original"} {
		if rec := dsmGet(h, "/api/v1/photos/"+famPic+kind, "id=SESSION-ADMIN"); rec.Code != http.StatusNotFound {
			t.Errorf("the administrator reached the private photo%s: %d", kind, rec.Code)
		}
	}
	if rec := dsmGet(h, "/api/v1/photos/"+pubPic, "id=SESSION-GUEST"); rec.Code != http.StatusOK {
		t.Fatalf("the public photo for a guest: %d", rec.Code)
	}
	var list photoList
	rec := dsmGet(h, "/api/v1/photos", "id=SESSION-GUEST")
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Items) != 1 || list.Items[0].ID != pubPic {
		t.Fatalf("the list of photos for a guest: %d %s", rec.Code, rec.Body)
	}
}

func TestWithoutAGoodSessionNothingIsServed(t *testing.T) {
	runner, d := theDSM()
	h, _ := newDSMLibrary(t, runner, d)
	for name, cookie := range map[string]string{
		"no cookie":              "",
		"a session DSM refuses":  "id=SESSION-NOBODY",
		"something that is none": "id=x",
	} {
		for _, path := range []string{"/api/v1/folders", "/api/v1/photos", "/api/v1/photos/" + pubPic, "/api/v1/photos/" + pubPic + "/original"} {
			if rec := dsmGet(h, path, cookie); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s, %s: %d", name, path, rec.Code)
			}
		}
	}
	// The session is not read from the address.
	if rec := dsmGet(h, "/api/v1/folders?_sid=SESSION-PARENT", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("a session in the address: %d", rec.Code)
	}
	// What needs no login still needs none.
	if rec := dsmGet(h, "/healthz", ""); rec.Code != http.StatusOK {
		t.Errorf("healthz: %d", rec.Code)
	}
}

func TestAnAdministratorMaySetThingsUpButNotLookAtThePhotos(t *testing.T) {
	runner, d := theDSM()
	h, _ := newDSMLibrary(t, runner, d)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/directories", nil)
	req.RemoteAddr = "127.0.0.1:50000"
	req.Header.Set("Cookie", "id=SESSION-ADMIN")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("an administrator: %d %s", rec.Code, rec.Body)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/admin/directories", nil)
	req.RemoteAddr = "127.0.0.1:50000"
	req.Header.Set("Cookie", "id=SESSION-GUEST")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a user who is not an administrator: %d", rec.Code)
	}
}

func TestADsmThatCannotBeAskedIsAnErrorAndNeverAnOpenDoor(t *testing.T) {
	runner, d := theDSM()
	h, _ := newDSMLibrary(t, runner, d)
	d.down = true
	rec := dsmGet(h, "/api/v1/folders", "id=SESSION-PARENT")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("rights that cannot be checked: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "private-family") {
		t.Fatalf("a folder was named: %s", rec.Body)
	}

	// authenticate.cgi that cannot run: 503, not "not logged in".
	broken, _ := theDSM()
	broken.err = http.ErrAbortHandler
	h2, _ := newDSMLibrary(t, broken, d)
	if rec := dsmGet(h2, "/api/v1/folders", "id=SESSION-PARENT"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("a login that cannot be checked: %d", rec.Code)
	}
}

func TestMeSaysWhoIsLoggedInAndNeverHandsBackTheSession(t *testing.T) {
	runner, d := theDSM()
	h, _ := newDSMLibrary(t, runner, d)
	rec := dsmGet(h, "/api/v1/me", "id=SESSION-ADMIN")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var me userJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if me.Name != "Admin" || !me.IsAdmin || strings.Join(me.Groups, ",") != "users,administrators" {
		t.Fatalf("%+v", me)
	}
	if strings.Contains(rec.Body.String(), "SESSION") || strings.Contains(rec.Body.String(), "TOKEN") {
		t.Fatalf("the answer holds the session: %s", rec.Body)
	}
	rec = dsmGet(h, "/api/v1/me", "id=SESSION-GUEST")
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil || me.IsAdmin || me.Name != "guest" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := dsmGet(h, "/api/v1/me", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("without a login: %d", rec.Code)
	}
}

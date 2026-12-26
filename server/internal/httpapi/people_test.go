package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/config"
	"github.com/Vandmollevej/PhotoPack/server/internal/facecv"
	"github.com/Vandmollevej/PhotoPack/server/internal/modelfetch"
	"github.com/Vandmollevej/PhotoPack/server/internal/people"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// Everything here is made up: faces are vectors of made-up numbers, and the "pictures" of faces are a few bytes.

func vecAt(dir, noise int, cos float64) [facecv.EmbeddingSize]float32 {
	var v [facecv.EmbeddingSize]float32
	v[dir] = float32(cos)
	v[noise] += float32(math.Sqrt(1 - cos*cos))
	return v
}

type fakeJob struct{ kicked int }

func (f *fakeJob) State(context.Context) people.State { return people.StateWorking }
func (f *fakeJob) Progress() map[string]people.Progress {
	return map[string]people.Progress{famID: {Total: 10, Done: 4}, pubID: {Total: 20, Done: 5}}
}
func (f *fakeJob) Kick() { f.kicked++ }

// fakeModels stands in for the fetching of the face models.
type fakeModels struct {
	status modelfetch.Status
	starts int
}

func (f *fakeModels) Status() modelfetch.Status { return f.status }
func (f *fakeModels) Start()                    { f.starts++ }

type peopleEnv struct {
	h      http.Handler
	svc    *people.Service
	job    *fakeJob
	models *fakeModels
	dir    string
	face map[string]string // the ids of the faces, by a short name
}

// newPeopleLibrary is the library of newLibrary with faces in it: person A (direction 0) in a photo of each folder, and
// person B (direction 1) in three photos of the private family folder only.
func newPeopleLibrary(t *testing.T) *peopleEnv {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, f := range []store.Folder{
		{ID: famID, Name: "private-family", RootPath: "/x/private-family"},
		{ID: pubID, Name: "public-photos", RootPath: "/x/public-photos"},
	} {
		if err := st.AddFolder(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	taken := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	mk := func(id, folder string, n int) store.Photo {
		return store.Photo{ID: id, FolderID: folder, RelPath: id + ".jpg", Media: "photo", TakenAt: taken.Add(time.Duration(n) * time.Hour), Width: 4, Height: 3}
	}
	if err := st.ReplaceFolderPhotos(ctx, famID, []store.Photo{mk(famPic, famID, 1), mk("p-family-2", famID, 2), mk("p-family-3", famID, 6)}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceFolderPhotos(ctx, pubID, []store.Photo{mk(pubPic, pubID, 3), mk("p-public-2", pubID, 4)}); err != nil {
		t.Fatal(err)
	}

	db, err := people.Open(filepath.Join(t.TempDir(), "faces.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := people.NewService(db)
	dir := t.TempDir()
	svc.SetCropDir(dir)

	env := &peopleEnv{
		svc: svc, job: &fakeJob{}, dir: dir, face: map[string]string{},
		models: &fakeModels{status: modelfetch.Status{State: modelfetch.Ready, Done: 100, Total: 100}},
	}
	record := func(photo, folder, key string, hours int, emb ...[facecv.EmbeddingSize]float32) {
		t.Helper()
		var fs []facecv.Face
		for _, e := range emb {
			fs = append(fs, facecv.Face{X: 10, Y: 10, W: 100, H: 100, Score: 0.9, Embedding: e})
		}
		ids, err := svc.Record(ctx, people.Recording{
			PhotoID: photo, FolderID: folder, Scope: "g", TakenAt: taken.Add(time.Duration(hours) * time.Hour), Size: 1, ModTime: taken, Width: 400, Height: 300, Faces: fs,
		})
		if err != nil {
			t.Fatal(err)
		}
		for i, id := range ids {
			env.face[key+string(rune('0'+i))] = id
			p := people.CropPath(dir, id)
			if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("not really a jpeg"), 0o640); err != nil {
				t.Fatal(err)
			}
		}
	}
	record(pubPic, pubID, "pub", 3, vecAt(0, 10, 0.95))                     // A, in the public folder
	record(famPic, famID, "fam", 1, vecAt(0, 11, 0.94), vecAt(1, 12, 0.95)) // A and B, in the private one
	record("p-family-2", famID, "fam2", 2, vecAt(1, 13, 0.93))              // B
	record("p-family-3", famID, "fam3", 6, vecAt(1, 14, 0.94))              // B

	all := access.Rights{Read: true, Upload: true, Delete: true, Share: true}
	env.h = New(config.Config{}, Deps{
		Store: st,
		Access: access.Fake{Grants: map[string]map[access.FolderID]access.Rights{
			"parent": {famID: all, pubID: all},
			"guest":  {pubID: {Read: true}},
		}},
		Auth: headerAuth{
			"parent": {ID: "parent", Name: "parent"},
			"guest":  {ID: "guest", Name: "guest"},
			"admin":  {ID: "admin", Name: "admin", Admin: true},
		},
		People: svc,
		Faces:  env.job,
		Models: env.models,
	}).Handler()
	return env
}

func peopleCall(h http.Handler, method, path, user, body string) *httptest.ResponseRecorder {
	var rd *bytes.Reader
	if body != "" {
		rd = bytes.NewReader([]byte(body))
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

type peopleList struct {
	Items      []personJSON `json:"items"`
	NextCursor string       `json:"next_cursor"`
}

func listPeopleAs(t *testing.T, h http.Handler, user, query string) peopleList {
	t.Helper()
	rec := peopleCall(h, http.MethodGet, "/api/v1/people"+query, user, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", user, rec.Code, rec.Body.String())
	}
	var out peopleList
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPeopleNeedsALoginAndAConfiguredServer(t *testing.T) {
	env := newPeopleLibrary(t)
	if rec := peopleCall(env.h, http.MethodGet, "/api/v1/people", "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a login: %d", rec.Code)
	}
	if rec := peopleCall(env.h, http.MethodGet, "/api/v1/people", "stranger", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("an unknown user: %d", rec.Code)
	}
	// A server without the face models answers that, and not "nothing".
	plain := New(config.Config{}, Deps{
		Store: nil, Access: access.Fake{}, Auth: headerAuth{"parent": {ID: "parent"}},
	}).Handler()
	if rec := peopleCall(plain, http.MethodGet, "/api/v1/people", "parent", ""); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("a server without a store: %d", rec.Code)
	}
}

// R31 over HTTP: the guest never sees the private family folder through the people either.
func TestTheGuestSeesNothingOfThePrivateFamilyThroughPeople(t *testing.T) {
	env := newPeopleLibrary(t)
	parent := listPeopleAs(t, env.h, "parent", "?filter=all&limit=10&min_photos=1")
	if len(parent.Items) != 2 {
		t.Fatalf("the parent sees %+v", parent.Items)
	}
	var a, b personJSON
	for _, p := range parent.Items {
		if p.Faces == 3 {
			b = p
		} else {
			a = p
		}
	}
	if a.ID == "" || a.Faces != 2 || a.Photos != 2 || b.ID == "" || b.Photos != 3 {
		t.Fatalf("people of the parent: %+v", parent.Items)
	}
	if a.CoverFace == nil || b.CoverFace == nil || a.Name != nil {
		t.Errorf("a group has a face to show and no name yet: %+v %+v", a, b)
	}

	guest := listPeopleAs(t, env.h, "guest", "?min_photos=1")
	if len(guest.Items) != 1 || guest.Items[0].ID != a.ID || guest.Items[0].Faces != 1 || guest.Items[0].Photos != 1 {
		t.Fatalf("the guest sees %+v", guest.Items)
	}
	// B does not exist for the guest: the same answer as for a person that was never there.
	hidden := peopleCall(env.h, http.MethodGet, "/api/v1/people/"+b.ID, "guest", "")
	missing := peopleCall(env.h, http.MethodGet, "/api/v1/people/does-not-exist", "guest", "")
	if hidden.Code != http.StatusNotFound || hidden.Body.String() != missing.Body.String() {
		t.Errorf("hidden person: %d %q, missing person: %d %q", hidden.Code, hidden.Body.String(), missing.Code, missing.Body.String())
	}
	if rec := peopleCall(env.h, http.MethodGet, "/api/v1/people/"+b.ID+"/photos", "guest", ""); rec.Code != http.StatusNotFound {
		t.Errorf("photos of a hidden person: %d", rec.Code)
	}
	// The faces: the guest gets the one in the public folder and not the ones in the private folder.
	if rec := peopleCall(env.h, http.MethodGet, "/api/v1/faces/"+env.face["pub0"]+"/crop", "guest", ""); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("a face in the public folder: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, key := range []string{"fam0", "fam1", "fam20", "fam30"} {
		id := env.face[key]
		if id == "" {
			continue
		}
		if rec := peopleCall(env.h, http.MethodGet, "/api/v1/faces/"+id+"/crop", "guest", ""); rec.Code != http.StatusNotFound {
			t.Errorf("the guest got the face %s of the private folder: %d", key, rec.Code)
		}
		if rec := peopleCall(env.h, http.MethodGet, "/api/v1/faces/"+id+"/crop", "parent", ""); rec.Code != http.StatusOK {
			t.Errorf("the parent must get the face %s: %d", key, rec.Code)
		}
		if rec := peopleCall(env.h, http.MethodPost, "/api/v1/faces/"+id+"/ignore", "guest", ""); rec.Code != http.StatusNotFound {
			t.Errorf("the guest must not ignore a face of the private folder: %d", rec.Code)
		}
	}
	// The administrator has been given no folder in DSM, and so sees no people.
	if got := listPeopleAs(t, env.h, "admin", ""); len(got.Items) != 0 {
		t.Errorf("the administrator sees %+v", got.Items)
	}
	// The photos of A are the photos in the folders that the user may read.
	rec := peopleCall(env.h, http.MethodGet, "/api/v1/people/"+a.ID+"/photos", "guest", "")
	var photos photoList
	if err := json.Unmarshal(rec.Body.Bytes(), &photos); err != nil || rec.Code != 200 || len(photos.Items) != 1 || photos.Items[0].FolderID != pubID {
		t.Errorf("photos of A for the guest: %d %s", rec.Code, rec.Body.String())
	}
	rec = peopleCall(env.h, http.MethodGet, "/api/v1/people/"+a.ID+"/photos", "parent", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &photos); err != nil || len(photos.Items) != 2 || photos.Items[0].ID != "p-public-1" {
		t.Errorf("photos of A for the parent (newest first): %d %s", rec.Code, rec.Body.String())
	}
}

func TestTheFacesOfAPersonFollowTheFoldersOfTheUser(t *testing.T) {
	env := newPeopleLibrary(t)
	type faceList struct {
		Items []struct {
			ID        string `json:"id"`
			PhotoID   string `json:"photo_id"`
			Confirmed bool   `json:"confirmed"`
		} `json:"items"`
		NextCursor string `json:"next_cursor"`
	}
	groups := listPeopleAs(t, env.h, "parent", "?min_photos=1")
	var a, b personJSON
	for _, p := range groups.Items {
		if p.Faces == 3 {
			b = p
		} else {
			a = p
		}
	}
	read := func(user, id, query string) (faceList, int) {
		rec := peopleCall(env.h, http.MethodGet, "/api/v1/people/"+id+"/faces"+query, user, "")
		var out faceList
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
		}
		return out, rec.Code
	}
	if got, code := read("parent", a.ID, ""); code != 200 || len(got.Items) != 2 {
		t.Errorf("the parent sees both faces of A: %d %+v", code, got)
	}
	if got, code := read("guest", a.ID, ""); code != 200 || len(got.Items) != 1 || got.Items[0].ID != env.face["pub0"] {
		t.Errorf("the guest sees only the face in the public folder: %d %+v", code, got)
	}
	if _, code := read("guest", b.ID, ""); code != http.StatusNotFound {
		t.Errorf("B is only in the private folder: %d", code)
	}
	if got, _ := read("parent", b.ID, "?limit=2"); len(got.Items) != 2 || got.NextCursor != "2" {
		t.Errorf("a page of two with a next page: %+v", got)
	}
	if got, _ := read("parent", b.ID, "?limit=2&cursor=2"); len(got.Items) != 1 || got.NextCursor != "" {
		t.Errorf("the last page: %+v", got)
	}
	if _, code := read("parent", b.ID, "?cursor=-1"); code != http.StatusBadRequest {
		t.Errorf("a bad cursor: %d", code)
	}
}

func TestFaceTrainingOverHttp(t *testing.T) {
	env := newPeopleLibrary(t)
	groups := listPeopleAs(t, env.h, "parent", "?min_photos=1")
	var a, b personJSON
	for _, p := range groups.Items {
		if p.Faces == 3 {
			b = p
		} else {
			a = p
		}
	}
	// The training asks about the biggest group first.
	rec := peopleCall(env.h, http.MethodGet, "/api/v1/people/training/next?limit=2", "parent", "")
	var next struct {
		Items []trainingJSON `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &next); err != nil || rec.Code != 200 || len(next.Items) != 2 {
		t.Fatalf("training: %d %s", rec.Code, rec.Body.String())
	}
	if next.Items[0].PersonID != b.ID || next.Items[0].Faces != 3 || len(next.Items[0].FaceIDs) == 0 || next.Items[0].Suggestions == nil {
		t.Errorf("the first question: %+v", next.Items[0])
	}
	if rec := peopleCall(env.h, http.MethodGet, "/api/v1/people/training/next?limit=99", "parent", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("limit 99: %d", rec.Code)
	}

	// The user names the group.
	for _, bad := range []string{`{"name":""}`, `{"name":"x","extra":1}`, `not json`} {
		if rec := peopleCall(env.h, http.MethodPost, "/api/v1/people/"+b.ID+"/name", "parent", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}
	rec = peopleCall(env.h, http.MethodPost, "/api/v1/people/"+b.ID+"/name", "parent", `{"name":"Bo"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), b.ID) {
		t.Fatalf("naming: %d %s", rec.Code, rec.Body.String())
	}
	one := peopleCall(env.h, http.MethodGet, "/api/v1/people/"+b.ID, "parent", "")
	var named personJSON
	if err := json.Unmarshal(one.Body.Bytes(), &named); err != nil || named.Name == nil || *named.Name != "Bo" {
		t.Fatalf("after naming: %s", one.Body.String())
	}
	if rec := peopleCall(env.h, http.MethodPost, "/api/v1/people/"+b.ID+"/name", "guest", `{"name":"Mallory"}`); rec.Code != http.StatusNotFound {
		t.Errorf("the guest naming a person of the private folder: %d", rec.Code)
	}
	// Merging, rejecting and skipping.
	if rec := peopleCall(env.h, http.MethodPost, "/api/v1/people/"+a.ID+"/reject", "parent", `{"person_id":"`+b.ID+`"}`); rec.Code != http.StatusOK {
		t.Errorf("reject: %d %s", rec.Code, rec.Body.String())
	}
	if rec := peopleCall(env.h, http.MethodPost, "/api/v1/people/"+a.ID+"/reject", "parent", `{}`); rec.Code != http.StatusBadRequest {
		t.Errorf("reject without a person: %d", rec.Code)
	}
	if rec := peopleCall(env.h, http.MethodPost, "/api/v1/people/"+a.ID+"/skip", "parent", ""); rec.Code != http.StatusOK {
		t.Errorf("skip: %d", rec.Code)
	}
	if rec := peopleCall(env.h, http.MethodPost, "/api/v1/people/"+a.ID+"/merge", "parent", `{"into":"`+b.ID+`"}`); rec.Code != http.StatusOK {
		t.Errorf("merge: %d %s", rec.Code, rec.Body.String())
	}
	if rec := peopleCall(env.h, http.MethodPost, "/api/v1/people/"+a.ID+"/merge", "parent", `{}`); rec.Code != http.StatusBadRequest {
		t.Errorf("merge without a target: %d", rec.Code)
	}
	after := listPeopleAs(t, env.h, "parent", "")
	if len(after.Items) != 1 || after.Items[0].Faces != 5 || after.Items[0].Name == nil || *after.Items[0].Name != "Bo" {
		t.Errorf("after merging: %+v", after.Items)
	}
	// A face is taken out and another is ignored.
	if rec := peopleCall(env.h, http.MethodPost, "/api/v1/faces/"+env.face["pub0"]+"/unassign", "parent", ""); rec.Code != http.StatusOK {
		t.Errorf("unassign: %d", rec.Code)
	}
	if rec := peopleCall(env.h, http.MethodPost, "/api/v1/faces/"+env.face["fam0"]+"/ignore", "parent", ""); rec.Code != http.StatusOK {
		t.Errorf("ignore: %d", rec.Code)
	}
	if rec := peopleCall(env.h, http.MethodPost, "/api/v1/faces/nothing/ignore", "parent", ""); rec.Code != http.StatusNotFound {
		t.Errorf("ignore of a missing face: %d", rec.Code)
	}
}

func TestPeopleStatusIsAboutTheFoldersOfTheUser(t *testing.T) {
	env := newPeopleLibrary(t)
	ctx := context.Background()
	for _, id := range []string{famID, pubID} {
		if err := env.svc.SetFolderMode(ctx, id, people.ModeGlobal); err != nil {
			t.Fatal(err)
		}
	}
	read := func(user string) peopleStatusJSON {
		rec := peopleCall(env.h, http.MethodGet, "/api/v1/people/status", user, "")
		var st peopleStatusJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || rec.Code != 200 {
			t.Fatalf("%s: %d %s", user, rec.Code, rec.Body.String())
		}
		return st
	}
	parent, guest, admin := read("parent"), read("guest"), read("admin")
	if parent.State != "working" || parent.PhotosTotal != 30 || parent.PhotosDone != 9 || parent.CanSetUp {
		t.Errorf("parent: %+v", parent)
	}
	if guest.PhotosTotal != 20 || guest.PhotosDone != 5 {
		t.Errorf("the guest is told only about the folder of the guest: %+v", guest)
	}
	if !admin.CanSetUp || admin.PhotosTotal != 0 {
		t.Errorf("admin: %+v", admin)
	}
}

func TestTheStatusSaysHowFarTheFaceModelsAre(t *testing.T) {
	env := newPeopleLibrary(t)
	read := func(user string) peopleStatusJSON {
		t.Helper()
		rec := peopleCall(env.h, http.MethodGet, "/api/v1/people/status", user, "")
		var st peopleStatusJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || rec.Code != 200 {
			t.Fatalf("%s: %d %s", user, rec.Code, rec.Body.String())
		}
		return st
	}
	if m := read("parent").Models; m.State != "ready" || m.Done != 100 || m.Total != 100 || m.Error != "" {
		t.Errorf("ready: %+v", m)
	}
	env.models.status = modelfetch.Status{State: modelfetch.Downloading, Done: 12_000_000, Total: 38_926_091}
	for _, user := range []string{"parent", "guest", "admin"} { // everyone sees how far it is
		if m := read(user).Models; m.State != "downloading" || m.Done != 12_000_000 || m.Total != 38_926_091 {
			t.Errorf("%s while downloading: %+v", user, m)
		}
	}
	env.models.status = modelfetch.Status{State: modelfetch.Failed, Done: 0, Total: 38_926_091, Error: "the download address cannot be reached"}
	rec := peopleCall(env.h, http.MethodGet, "/api/v1/people/status", "parent", "")
	if !strings.Contains(rec.Body.String(), `"models":{"state":"failed","done":0,"total":38926091,"error":"the download address cannot be reached"}`) {
		t.Errorf("failed: %s", rec.Body.String())
	}
	if m := read("admin").Models; m.State != "failed" || m.Error == "" {
		t.Errorf("failed: %+v", m)
	}
	// The administrator sees it among the settings too.
	var adm adminPeopleJSON
	rec = peopleCall(env.h, http.MethodGet, "/api/v1/admin/people", "admin", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &adm); err != nil || adm.Models.State != "failed" {
		t.Errorf("settings: %d %s", rec.Code, rec.Body.String())
	}
}

func TestSwitchingFaceRecognitionOnFetchesTheModels(t *testing.T) {
	env := newPeopleLibrary(t)
	env.models.status = modelfetch.Status{State: modelfetch.Missing, Total: 38_926_091}
	// Not on, so nothing is fetched (not for a change that only sets a mode, or switches it off).
	for _, body := range []string{`{"enabled":false}`, `{"paused":true}`, `{"all_folders":"off"}`} {
		if rec := peopleCall(env.h, http.MethodPut, "/api/v1/admin/people", "admin", body); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	if env.models.starts != 0 {
		t.Fatalf("the models were fetched for face recognition that is off (%d starts)", env.models.starts)
	}
	// The administrator switches it on: the fetching starts, and the answer already says how far it is.
	rec := peopleCall(env.h, http.MethodPut, "/api/v1/admin/people", "admin", `{"enabled":true,"all_folders":"global"}`)
	if rec.Code != http.StatusOK || env.models.starts != 1 {
		t.Fatalf("switching on: %d %s, %d starts", rec.Code, rec.Body.String(), env.models.starts)
	}
	var adm adminPeopleJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &adm); err != nil || adm.Models.State != "missing" || adm.Models.Total != 38_926_091 {
		t.Errorf("the answer: %s", rec.Body.String())
	}
	// "Try again" is the same request without the folders: it starts the fetching once more after a failure.
	env.models.status = modelfetch.Status{State: modelfetch.Failed, Error: "the download address cannot be reached"}
	if rec := peopleCall(env.h, http.MethodPut, "/api/v1/admin/people", "admin", `{"enabled":true}`); rec.Code != http.StatusOK || env.models.starts != 2 {
		t.Fatalf("trying again: %d, %d starts", rec.Code, env.models.starts)
	}
	// Only an administrator may start it.
	if rec := peopleCall(env.h, http.MethodPut, "/api/v1/admin/people", "parent", `{"enabled":true}`); rec.Code != http.StatusForbidden || env.models.starts != 2 {
		t.Errorf("a user who is not an administrator: %d, %d starts", rec.Code, env.models.starts)
	}
}

func TestOnlyAnAdministratorSetsFaceRecognitionUp(t *testing.T) {
	env := newPeopleLibrary(t)
	for _, user := range []string{"parent", "guest"} {
		if rec := peopleCall(env.h, http.MethodGet, "/api/v1/admin/people", user, ""); rec.Code != http.StatusForbidden {
			t.Errorf("%s reading the settings: %d", user, rec.Code)
		}
		if rec := peopleCall(env.h, http.MethodPut, "/api/v1/admin/people", user, `{"enabled":true}`); rec.Code != http.StatusForbidden {
			t.Errorf("%s changing the settings: %d", user, rec.Code)
		}
		if rec := peopleCall(env.h, http.MethodDelete, "/api/v1/admin/people/data", user, ""); rec.Code != http.StatusForbidden {
			t.Errorf("%s removing the faces: %d", user, rec.Code)
		}
	}
	ctx := context.Background()
	if on, _ := env.svc.Enabled(ctx); on {
		t.Fatal("it must be off until an administrator switches it on")
	}
	var st adminPeopleJSON
	rec := peopleCall(env.h, http.MethodGet, "/api/v1/admin/people", "admin", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || rec.Code != 200 || st.Enabled || len(st.Folders) != 2 || st.Folders[0].Mode != "off" {
		t.Fatalf("settings at the start: %d %s", rec.Code, rec.Body.String())
	}
	for _, bad := range []string{`{"all_folders":"everything"}`, `{"folders":[{"folder_id":"` + famID + `","mode":"x"}]}`, `{"folders":[{"folder_id":"nope","mode":"global"}]}`, `{"surprise":1}`} {
		if rec := peopleCall(env.h, http.MethodPut, "/api/v1/admin/people", "admin", bad); rec.Code == http.StatusOK {
			t.Errorf("%s was accepted", bad)
		}
	}
	rec = peopleCall(env.h, http.MethodPut, "/api/v1/admin/people", "admin", `{"enabled":true,"all_folders":"global"}`)
	st = adminPeopleJSON{}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || rec.Code != 200 || !st.Enabled || st.Folders[0].Mode != "global" || st.Folders[1].Mode != "global" {
		t.Fatalf("switching on: %d %s", rec.Code, rec.Body.String())
	}
	if env.job.kicked == 0 {
		t.Error("the background job must be told to look at once")
	}
	rec = peopleCall(env.h, http.MethodPut, "/api/v1/admin/people", "admin", `{"paused":true,"folders":[{"folder_id":"`+pubID+`","mode":"folder"}]}`)
	st = adminPeopleJSON{}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || !st.Paused {
		t.Fatalf("pausing: %d %s", rec.Code, rec.Body.String())
	}
	modes := map[string]string{}
	for _, f := range st.Folders {
		modes[f.FolderID] = f.Mode
	}
	if modes[pubID] != "folder" || modes[famID] != "global" {
		t.Errorf("modes: %v", modes)
	}
	// Taking everything away.
	if rec := peopleCall(env.h, http.MethodDelete, "/api/v1/admin/people/data", "admin", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("removing the faces: %d", rec.Code)
	}
	if got := listPeopleAs(t, env.h, "parent", ""); len(got.Items) != 0 {
		t.Errorf("after removing the faces: %+v", got.Items)
	}
	if on, _ := env.svc.Enabled(ctx); !on {
		t.Error("removing the faces keeps the settings")
	}
}

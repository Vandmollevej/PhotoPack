package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/config"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

func newPlain() http.Handler {
	return New(config.Config{Addr: "127.0.0.1:0", DataDir: "."}, Deps{}).Handler()
}

func get(h http.Handler, path string, user string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthz(t *testing.T) {
	rec := get(newPlain(), "/healthz", "")
	if rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Fatalf("unexpected response: %d %q", rec.Code, rec.Body.String())
	}
}

func TestInfo(t *testing.T) {
	rec := get(newPlain(), "/api/v1/info", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["name"] != "PhotoPack" || body["api"] != "v1" {
		t.Fatalf("unexpected body: %v", body)
	}
}

func TestNoIndexHeaderOnEveryResponse(t *testing.T) {
	for _, path := range []string{"/healthz", "/api/v1/info", "/api/v1/photos", "/does-not-exist"} {
		rec := get(newPlain(), path, "")
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s: X-Content-Type-Options = %q", path, got)
		}
		if got := rec.Header().Get("X-Robots-Tag"); got != "noindex, nofollow, noarchive" {
			t.Fatalf("%s: X-Robots-Tag = %q", path, got)
		}
	}
}

func TestOnlyGetIsAllowed(t *testing.T) {
	rec := httptest.NewRecorder()
	newPlain().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/healthz", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /healthz returned %d", rec.Code)
	}
}

func TestTheApiIsClosedUntilAuthenticationIsConfigured(t *testing.T) {
	for _, path := range []string{"/api/v1/folders", "/api/v1/photos", "/api/v1/photos/x"} {
		if rec := get(newPlain(), path, "parent"); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s returned %d without an authenticator", path, rec.Code)
		}
	}
}

// headerAuth is a test authenticator: the user comes from the X-Test-User header.
type headerAuth map[string]access.User

func (a headerAuth) Authenticate(r *http.Request) (access.User, error) {
	u, ok := a[r.Header.Get("X-Test-User")]
	if !ok {
		return access.User{}, errors.New("no such user")
	}
	return u, nil
}

const (
	famID  = "f-family"
	pubID  = "f-public"
	famPic = "p-family-1"
	pubPic = "p-public-1"
)

func newLibrary(t *testing.T) http.Handler {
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
	mk := func(id, folder, media string, n int) store.Photo {
		return store.Photo{ID: id, FolderID: folder, RelPath: id + ".jpg", Media: media, TakenAt: taken.Add(time.Duration(n) * time.Hour), Width: 4, Height: 3}
	}
	if err := st.ReplaceFolderPhotos(ctx, famID, []store.Photo{mk(famPic, famID, "photo", 1), mk("p-family-2", famID, "live", 2)}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceFolderPhotos(ctx, pubID, []store.Photo{mk(pubPic, pubID, "photo", 3), mk("p-public-2", pubID, "photo", 4), mk("p-public-3", pubID, "live", 5)}); err != nil {
		t.Fatal(err)
	}

	all := access.Rights{Read: true, Upload: true, Delete: true, Share: true}
	readOnly := access.Rights{Read: true}
	return New(config.Config{}, Deps{
		Store: st,
		Access: access.Fake{Grants: map[string]map[access.FolderID]access.Rights{
			"parent": {famID: all, pubID: all},
			"guest":  {pubID: readOnly},
			// The administrator has been given nothing.
		}},
		Auth: headerAuth{
			"parent": {ID: "parent", Name: "parent"},
			"guest":  {ID: "guest", Name: "guest"},
			"admin":  {ID: "admin", Name: "admin", Admin: true},
		},
	}).Handler()
}

type photoList struct {
	Items      []photoJSON `json:"items"`
	NextCursor string      `json:"next_cursor"`
}

func list(t *testing.T, h http.Handler, path, user string) (photoList, int) {
	t.Helper()
	rec := get(h, path, user)
	var out photoList
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return out, rec.Code
}

func TestUnknownCallerIsRejected(t *testing.T) {
	h := newLibrary(t)
	for _, user := range []string{"", "stranger"} {
		if rec := get(h, "/api/v1/photos", user); rec.Code != http.StatusUnauthorized {
			t.Fatalf("user %q: %d", user, rec.Code)
		}
	}
}

func TestGuestNeverSeesThePrivateFamilyFolder(t *testing.T) {
	h := newLibrary(t)

	rec := get(h, "/api/v1/folders", "guest")
	var folders []folderJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &folders); err != nil || len(folders) != 1 || folders[0].ID != pubID {
		t.Fatalf("guest folders: %s", rec.Body.String())
	}
	if folders[0].Rights.Upload || folders[0].Rights.Delete || folders[0].Rights.Share {
		t.Fatalf("guest got more than read: %+v", folders[0].Rights)
	}

	got, code := list(t, h, "/api/v1/photos", "guest")
	if code != 200 || len(got.Items) != 3 {
		t.Fatalf("guest photos: %d %+v", code, got)
	}
	for _, p := range got.Items {
		if p.FolderID != pubID {
			t.Fatalf("guest got a photo from %s", p.FolderID)
		}
	}

	// Asking for the private folder directly, or for one of its photos, looks exactly like asking for nothing.
	if _, code := list(t, h, "/api/v1/photos?folder_id="+famID, "guest"); code != http.StatusNotFound {
		t.Fatalf("folder_id=family returned %d", code)
	}
	if rec := get(h, "/api/v1/photos/"+famPic, "guest"); rec.Code != http.StatusNotFound {
		t.Fatalf("family photo returned %d", rec.Code)
	}
	missing := get(h, "/api/v1/photos/does-not-exist", "guest")
	hidden := get(h, "/api/v1/photos/"+famPic, "guest")
	if missing.Body.String() != hidden.Body.String() {
		t.Fatalf("a hidden photo must answer like a missing one:\n%s\n%s", missing.Body, hidden.Body)
	}
}

func TestAdministratorHasNoAutomaticAccess(t *testing.T) {
	h := newLibrary(t)
	got, code := list(t, h, "/api/v1/photos", "admin")
	if code != 200 || len(got.Items) != 0 {
		t.Fatalf("admin photos: %d %+v", code, got)
	}
	if rec := get(h, "/api/v1/photos/"+famPic, "admin"); rec.Code != http.StatusNotFound {
		t.Fatalf("admin read a private photo: %d", rec.Code)
	}
}

func TestParentSeesEverythingAndCanFilterAndPage(t *testing.T) {
	h := newLibrary(t)
	got, _ := list(t, h, "/api/v1/photos", "parent")
	if len(got.Items) != 5 || got.Items[0].ID != "p-public-3" {
		t.Fatalf("parent photos newest first: %+v", got.Items)
	}
	live, _ := list(t, h, "/api/v1/photos?media=live", "parent")
	if len(live.Items) != 2 {
		t.Fatalf("live photos: %+v", live.Items)
	}
	family, _ := list(t, h, "/api/v1/photos?folder_id="+famID, "parent")
	if len(family.Items) != 2 {
		t.Fatalf("family folder: %+v", family.Items)
	}

	page1, _ := list(t, h, "/api/v1/photos?limit=2", "parent")
	if len(page1.Items) != 2 || page1.NextCursor == "" {
		t.Fatalf("page 1: %+v", page1)
	}
	page2, _ := list(t, h, "/api/v1/photos?limit=2&cursor="+page1.NextCursor, "parent")
	page3, _ := list(t, h, "/api/v1/photos?limit=2&cursor="+page2.NextCursor, "parent")
	if len(page2.Items)+len(page3.Items) != 3 || page3.NextCursor != "" {
		t.Fatalf("pages: %+v %+v", page2, page3)
	}

	one := get(h, "/api/v1/photos/"+famPic, "parent")
	var p photoJSON
	if err := json.Unmarshal(one.Body.Bytes(), &p); err != nil || p.ID != famPic || p.Width != 4 {
		t.Fatalf("one photo: %d %s", one.Code, one.Body)
	}
}

func TestBadQueriesAreRefused(t *testing.T) {
	h := newLibrary(t)
	for _, q := range []string{"media=audio", "from=yesterday", "limit=0", "limit=9999", "limit=x", "cursor=nope"} {
		if rec := get(h, "/api/v1/photos?"+q, "parent"); rec.Code != http.StatusBadRequest {
			t.Errorf("%s returned %d", q, rec.Code)
		}
	}
}

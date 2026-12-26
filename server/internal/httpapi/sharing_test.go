package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/config"
	"github.com/Vandmollevej/PhotoPack/server/internal/shares"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

type fakeDirectory map[string][]string

func (d fakeDirectory) GroupsOf(name string) ([]string, error) {
	g, ok := d[strings.ToLower(name)]
	if !ok {
		return nil, errors.New("no such user")
	}
	return g, nil
}

func (d fakeDirectory) GroupExists(group string) bool { return group == "family" }

type sharing struct {
	t       *testing.T
	h       http.Handler
	now     time.Time
	library string
	secret  []byte // a picture in the private folder
}

func newSharing(t *testing.T) *sharing {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	f := &sharing{t: t, now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC), library: filepath.Join(root, "very-secret-place")}
	private := filepath.Join(root, "private")
	f.secret = jpegData(t, 33, 33)
	for p, data := range map[string][]byte{
		filepath.Join(f.library, "trip", "a.jpg"): jpegData(t, 40, 20),
		filepath.Join(f.library, "b.jpg"):         jpegData(t, 20, 40),
		filepath.Join(private, "p.jpg"):           f.secret,
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		// Read only: sharing never writes where the photos are.
		if err := os.WriteFile(p, data, 0o444); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(filepath.Join(root, "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	photo := func(id, folder, rel string) store.Photo {
		return store.Photo{ID: id, FolderID: folder, RelPath: rel, Media: "photo", TakenAt: f.now, ModTime: f.now}
	}
	for _, fo := range []struct {
		id, path string
		photos   []store.Photo
	}{
		{"lib", f.library, []store.Photo{photo("a", "lib", "trip/a.jpg"), photo("b", "lib", "b.jpg")}},
		{"priv", private, []store.Photo{photo("p", "priv", "p.jpg")}},
	} {
		if err := st.AddFolder(ctx, store.Folder{ID: fo.id, Name: "Folder " + fo.id, RootPath: fo.path}); err != nil {
			t.Fatal(err)
		}
		if err := st.ReplaceFolderPhotos(ctx, fo.id, fo.photos); err != nil {
			t.Fatal(err)
		}
	}
	directory := fakeDirectory{"owner": {"family"}, "friend": {"family"}, "reader": {"family"}, "stranger": {"others"}}
	svc, err := shares.New(st.DB(), shares.Options{Now: func() time.Time { return f.now }, GroupsOf: directory.GroupsOf})
	if err != nil {
		t.Fatal(err)
	}
	all := access.Rights{Read: true, Upload: true}
	auth := headerAuth{}
	for name, groups := range directory {
		auth[name] = access.User{ID: name, Name: name, Groups: groups}
	}
	auth["admin"] = access.User{ID: "admin", Name: "admin", Admin: true}
	f.h = New(config.Config{DataDir: filepath.Join(root, "data")}, Deps{
		Store: st, Shares: svc, Directory: directory, Auth: auth, Now: func() time.Time { return f.now },
		Access: shares.WithShareRight(access.Fake{Grants: map[string]map[access.FolderID]access.Rights{
			"owner":    {"lib": all, "priv": all},
			"reader":   {"lib": {Read: true}},
			"stranger": {},
		}}, svc),
	}).Handler()
	return f
}

// api sends a request as a logged in user.
func (f *sharing) api(method, target, user, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("X-Test-User", user)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

// visit is a person without an account.
func (f *sharing) visit(target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

func (f *sharing) unlock(path, password string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path+"/unlock", strings.NewReader(url.Values{"password": {password}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

// share makes a share and returns it, with the path of its page when it is a link.
func (f *sharing) share(user, body string) (shareJSON, string) {
	f.t.Helper()
	rec := f.api("POST", "/api/v1/shares", user, body)
	var out shareJSON
	if rec.Code != http.StatusCreated {
		f.t.Fatalf("share: %d %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		f.t.Fatal(err)
	}
	_, token, _ := strings.Cut(out.URL, "/photopack/s/")
	return out, "/s/" + token
}

func (f *sharing) status(rec *httptest.ResponseRecorder, want int, what string) {
	f.t.Helper()
	if rec.Code != want {
		f.t.Errorf("%s: %d, want %d: %.200s", what, rec.Code, want, rec.Body)
	}
}

func TestThePageOfALink(t *testing.T) {
	f := newSharing(t)
	sh, page := f.share("owner", `{"kind":"link","folder_id":"lib","recipients":["Aunt, +45 00 00 00 00"]}`)
	if sh.Title != "Folder lib" || sh.ItemCount != 2 || !strings.HasPrefix(sh.URL, "https://") {
		t.Fatalf("%+v", sh)
	}
	rec := f.visit(page)
	f.status(rec, 200, "page")
	for header, want := range map[string]string{
		"Referrer-Policy": "no-referrer", "X-Robots-Tag": "noindex, nofollow, noarchive", "Cache-Control": "no-store",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q", header, got)
		}
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "script") {
		t.Errorf("policy %q", csp)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `content="noindex`) || strings.Contains(body, "very-secret-place") || strings.Contains(body, "trip/") {
		t.Errorf("the page tells where the files are, or can be indexed:\n%s", body)
	}
	for _, target := range []string{page + "/items/a/thumb", page + "/items/a/file", page + "/download"} {
		r := f.visit(target)
		f.status(r, 200, target)
		for name, values := range r.Header() {
			if strings.Contains(strings.Join(values, " "), "trip") {
				t.Errorf("%s: header %s tells the path", target, name)
			}
		}
	}
	z := f.visit(page + "/download").Body.Bytes()
	files, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil || len(files.File) != 2 || strings.Contains(files.File[0].Name, "/") {
		t.Fatalf("zip: %v", err)
	}
	for _, name := range []string{"/logo.png", "/favicon.ico", "/apple-touch-icon.png"} {
		f.status(f.visit(page+name), 200, name)
	}
	// Nothing was written where the photos are.
	entries, _ := os.ReadDir(f.library)
	if len(entries) != 2 {
		t.Errorf("the folder was changed: %v", entries)
	}
}

func TestNothingOutsideTheShareCanBeFetched(t *testing.T) {
	f := newSharing(t)
	_, one := f.share("owner", `{"kind":"link","photo_ids":["a"]}`)
	_, folder := f.share("owner", `{"kind":"link","folder_id":"lib"}`)
	for _, page := range []string{one, folder} {
		for _, id := range []string{"p", "nope", "..", "%2e%2e%2fp"} {
			for _, kind := range []string{"thumb", "file"} {
				r := f.visit(page + "/items/" + id + "/" + kind)
				if r.Code == 200 || bytes.Contains(r.Body.Bytes(), f.secret) {
					t.Errorf("%s of %s was sent: %d", kind, id, r.Code)
				}
			}
		}
	}
	f.status(f.visit(one+"/items/b/file"), 404, "the other photo of the folder")
	for _, bad := range []string{"/s/x", "/s/" + strings.Repeat("A", 65), one[:len(one)-2] + "AA"} {
		f.status(f.visit(bad), 404, bad)
	}
}

func TestWhoMayShareWhat(t *testing.T) {
	f := newSharing(t)
	for _, c := range []struct {
		user, body string
		want       int
	}{
		{"reader", `{"kind":"link","folder_id":"lib"}`, 403},     // may read, not add, so not share
		{"reader", `{"kind":"link","folder_id":"priv"}`, 404},    // may not even know of it
		{"reader", `{"kind":"link","photo_ids":["p"]}`, 404},     //
		{"stranger", `{"kind":"link","photo_ids":["a"]}`, 404},   //
		{"admin", `{"kind":"link","folder_id":"lib"}`, 404},      // an administrator gets no photos
		{"owner", `{"kind":"link","photo_ids":["a","zz"]}`, 404}, //
		{"owner", `{"kind":"link","folder_id":"lib","expires_in_hours":0}`, 400},
		{"owner", `{"kind":"link","folder_id":"lib","expires_in_hours":9000}`, 400},
		{"owner", `{"kind":"link","folder_id":"lib","password":"abc"}`, 400},
		{"owner", `{"kind":"users","folder_id":"lib","user_ids":["stranger"]}`, 400},
		{"owner", `{"kind":"group","folder_id":"lib","group":"others"}`, 400},
	} {
		f.status(f.api("POST", "/api/v1/shares", c.user, c.body), c.want, c.user+" "+c.body)
	}
	// Without the JSON content type another web site could make the request.
	req := httptest.NewRequest("POST", "/api/v1/shares", strings.NewReader(`{"kind":"link","folder_id":"lib"}`))
	req.Header.Set("X-Test-User", "owner")
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	f.status(rec, 415, "no content type")

	// An administrator names who may share: the others no longer may, and their links stop.
	_, page := f.share("owner", `{"kind":"link","folder_id":"lib"}`)
	f.status(f.api("PUT", "/api/v1/admin/sharing/folders/lib", "owner", `{"users":["reader"]}`), 403, "not an admin")
	f.status(f.api("PUT", "/api/v1/admin/sharing/folders/lib", "admin", `{"users":["nobody"]}`), 400, "unknown user")
	f.status(f.api("PUT", "/api/v1/admin/sharing/folders/lib", "admin", `{"users":["reader"]}`), 204, "grant")
	f.share("reader", `{"kind":"link","folder_id":"lib"}`)
	f.status(f.api("POST", "/api/v1/shares", "owner", `{"kind":"link","folder_id":"lib"}`), 403, "no longer named")
	f.status(f.visit(page), 410, "the link of one who may no longer share")
}

func TestSharingWithAUserShowsExactlyWhatWasShared(t *testing.T) {
	f := newSharing(t)
	sh, _ := f.share("owner", `{"kind":"users","photo_ids":["p"],"user_ids":["friend"]}`)
	if sh.URL != "" {
		t.Fatal("a share with users has no link")
	}
	rec := f.api("GET", "/api/v1/shares?scope=with_me", "friend", "")
	if !strings.Contains(rec.Body.String(), sh.ID) {
		t.Fatalf("not listed: %s", rec.Body)
	}
	base := "/api/v1/shares/" + sh.ID
	f.status(f.api("GET", base+"/photos", "friend", ""), 200, "list")
	rec = f.api("GET", base+"/photos/p/original", "friend", "")
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), f.secret) {
		t.Fatalf("the shared photo: %d", rec.Code)
	}
	f.status(f.api("GET", base+"/photos/a/original", "friend", ""), 404, "a photo that is not shared")
	f.status(f.api("GET", "/api/v1/photos/p/original", "friend", ""), 404, "the library stays closed")
	for _, other := range []string{"reader", "stranger", "admin"} {
		f.status(f.api("GET", base+"/photos/p/original", other, ""), 404, other)
		f.status(f.api("PATCH", base, other, `{"expires_in_hours":1}`), 404, other+" change")
		f.status(f.api("DELETE", base, other, ""), 404, other+" stop")
	}
	f.status(f.api("DELETE", base, "friend", ""), 404, "a recipient cannot stop it")
	f.status(f.api("DELETE", base, "owner", ""), 204, "stop")
	f.status(f.api("GET", base+"/photos/p/original", "friend", ""), 404, "after it was stopped")
}

func TestStoppingExpiryAndOneDownload(t *testing.T) {
	f := newSharing(t)
	sh, page := f.share("owner", `{"kind":"link","folder_id":"lib","expires_in_hours":1}`)
	f.status(f.api("DELETE", "/api/v1/shares/"+sh.ID, "owner", ""), 204, "stop")
	for _, target := range []string{page, page + "/items/a/thumb", page + "/items/a/file", page + "/download"} {
		f.status(f.visit(target), 410, "stopped "+target)
	}
	rec := f.api("GET", "/api/v1/shares?state=dead", "owner", "")
	if !strings.Contains(rec.Body.String(), `"dead_reason":"stopped"`) || strings.Contains(rec.Body.String(), "/s/") {
		t.Errorf("dead list: %s", rec.Body)
	}
	f.status(f.api("DELETE", "/api/v1/shares/"+sh.ID, "owner", ""), 204, "remove")

	_, page = f.share("owner", `{"kind":"link","folder_id":"lib","expires_in_hours":1}`)
	f.now = f.now.Add(time.Hour)
	f.status(f.visit(page), 410, "expired")

	_, page = f.share("owner", `{"kind":"link","photo_ids":["a"],"one_time_download":true}`)
	f.status(f.visit(page), 200, "looking is not downloading")
	f.status(f.visit(page+"/items/a/file"), 200, "the one download")
	f.status(f.visit(page+"/items/a/file"), 410, "the second download")
	f.status(f.visit(page), 410, "the page afterwards")
}

func TestPasswordAndRateLimits(t *testing.T) {
	f := newSharing(t)
	sh, page := f.share("owner", `{"kind":"link","folder_id":"lib","password":"open sesame"}`)
	rec := f.visit(page)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `type="password"`) || strings.Contains(rec.Body.String(), "a.jpg") {
		t.Fatalf("locked page: %d %s", rec.Code, rec.Body)
	}
	for _, target := range []string{"/items/a/thumb", "/items/a/file", "/download"} {
		f.status(f.visit(page+target), 403, "locked "+target)
	}
	rec = f.unlock(page, "open sesame")
	f.status(rec, 303, "unlock")
	cookie := rec.Result().Cookies()[0]
	if !cookie.HttpOnly || !cookie.Secure || !strings.HasPrefix(cookie.Name, "__Host-") {
		t.Errorf("cookie %+v", cookie)
	}
	f.status(f.visit(page+"/items/a/file", cookie), 200, "unlocked")
	forged := *cookie
	forged.Value = "99999999999." + strings.Repeat("0", 64)
	f.status(f.visit(page+"/items/a/file", &forged), 403, "forged cookie")
	f.status(f.api("PATCH", "/api/v1/shares/"+sh.ID, "owner", `{"password":"another one"}`), 200, "new password")
	f.status(f.visit(page+"/items/a/file", cookie), 403, "the old cookie")

	for range 4 {
		f.status(f.unlock(page, "guess"), 200, "wrong")
	}
	f.status(f.unlock(page, "another one"), 429, "too many, even with the right one")
	f.now = f.now.Add(time.Hour)
	f.status(f.unlock(page, "another one"), 303, "later")

	for range 20 {
		f.status(f.visit("/s/"+strings.Repeat("B", 65)), 404, "guess")
	}
	f.status(f.visit(page), 429, "too many wrong links")
}

func TestPublicAddressOfNewLinks(t *testing.T) {
	f := newSharing(t)
	f.status(f.api("PUT", "/api/v1/admin/sharing", "admin", `{"public_url":"http://example.org"}`), 400, "not https")
	f.status(f.api("PUT", "/api/v1/admin/sharing", "admin", `{"public_url":"https://example.org/p/"}`), 204, "set")
	sh, _ := f.share("owner", `{"kind":"link","folder_id":"lib"}`)
	if !strings.HasPrefix(sh.URL, "https://example.org/p/s/") {
		t.Errorf("url %q", sh.URL)
	}
}

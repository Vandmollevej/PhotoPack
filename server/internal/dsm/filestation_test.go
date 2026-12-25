package dsm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// acl is what File Station says one user may do in one folder.
type acl struct{ Append, Del, Exec, Read, Write bool }

var (
	everything = acl{Append: true, Del: true, Exec: true, Read: true, Write: true}
	readOnly   = acl{Exec: true, Read: true}
)

// fakeDSM is DSM's web API, only the part that File Station's getinfo needs. perms[sid][virtual path] is what that
// session may do in that folder; a session that is not in the map is not logged in, and a folder that is not in the
// session's map is one that DSM does not show to that user.
type fakeDSM struct {
	t         *testing.T
	perms     map[string]map[string]acl
	realPaths map[string]string // virtual path -> real path
	calls     atomic.Int32
	last      *http.Request
	lastForm  map[string][]string
	status    int
	body      string
}

func (f *fakeDSM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.calls.Add(1)
	f.last = r
	if err := r.ParseForm(); err != nil {
		f.t.Errorf("the request is not a form: %v", err)
	}
	f.lastForm = r.PostForm
	if f.status != 0 {
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.body))
		return
	}
	if f.body != "" {
		_, _ = w.Write([]byte(f.body))
		return
	}
	if r.Method != http.MethodPost || r.URL.Path != "/webapi/entry.cgi" || r.URL.RawQuery != "" {
		f.t.Errorf("unexpected request: %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery)
	}
	form := r.PostForm
	if form.Get("api") != "SYNO.FileStation.List" || form.Get("method") != "getinfo" || form.Get("version") != "2" {
		_, _ = w.Write([]byte(`{"success":false,"error":{"code":102}}`))
		return
	}
	cookie, err := r.Cookie("id")
	perms, known := f.perms[""]
	if err == nil {
		perms, known = f.perms[cookie.Value]
	}
	if !known {
		_, _ = w.Write([]byte(`{"success":false,"error":{"code":119}}`))
		return
	}
	var paths []string
	if err := json.Unmarshal([]byte(form.Get("path")), &paths); err != nil || len(paths) != 1 {
		f.t.Errorf("path is a JSON list of one path: %q", form.Get("path"))
		return
	}
	var additional []string
	_ = json.Unmarshal([]byte(form.Get("additional")), &additional)
	if strings.Join(additional, ",") != "real_path,perm" {
		f.t.Errorf("additional: %q", form.Get("additional"))
	}
	a, shown := perms[paths[0]]
	if !shown {
		_, _ = w.Write([]byte(`{"success":true,"data":{"files":[{"code":408,"path":"` + paths[0] + `"}]}}`))
		return
	}
	out := map[string]any{"success": true, "data": map[string]any{"files": []any{map[string]any{
		"path": paths[0], "name": "x", "isdir": true,
		"additional": map[string]any{
			"real_path": f.realPaths[paths[0]],
			"perm":      map[string]any{"is_acl_mode": true, "posix": 777, "acl": map[string]bool{"append": a.Append, "del": a.Del, "exec": a.Exec, "read": a.Read, "write": a.Write}},
		},
	}}}}
	_ = json.NewEncoder(w).Encode(out)
}

type folders map[string]store.Folder

func (f folders) Folder(_ context.Context, id string) (store.Folder, error) {
	if x, ok := f[id]; ok {
		return x, nil
	}
	return store.Folder{}, store.ErrNotFound
}

func newDSM(t *testing.T) (*fakeDSM, *httptest.Server) {
	t.Helper()
	f := &fakeDSM{
		t: t,
		perms: map[string]map[string]acl{
			"SESSION-PETER": {"/photo": everything, "/photo/private-family": everything, "/photo/2024": everything},
			"SESSION-ANNA":  {"/photo": readOnly, "/photo/2024": readOnly},
			"SESSION-NONE":  {},
		},
		realPaths: map[string]string{"/photo": "/volume1/photo", "/photo/private-family": "/volume1/photo/private-family", "/photo/2024": "/volume1/photo/2024"},
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

var library = folders{
	"public":  {ID: "public", Name: "photo", RootPath: "/volume1/photo"},
	"family":  {ID: "family", Name: "private-family", RootPath: "/volume1/photo/private-family"},
	"year":    {ID: "year", Name: "2024", RootPath: "/volume1/photo/2024"},
	"outside": {ID: "outside", Name: "elsewhere", RootPath: "/mnt/usb/photo"},
	"moved":   {ID: "moved", Name: "2024", RootPath: "/volume2/photo/2024"},
}

func userWith(sid string) access.User {
	return access.User{ID: "u-" + sid, Name: sid, Session: access.Session{SID: sid, Token: "TOKEN-ABCD01", Address: "198.51.100.7"}}
}

func rights(t *testing.T, p *FileStation, sid, folder string) access.Rights {
	t.Helper()
	r, err := p.Rights(context.Background(), userWith(sid), access.FolderID(folder))
	if err != nil {
		t.Fatalf("%s in %s: %v", sid, folder, err)
	}
	return r
}

func TestTheRightsAreTheOnesDsmGivesTheLoggedInUser(t *testing.T) {
	_, srv := newDSM(t)
	p := NewFileStation(srv.URL, library, FileStationOptions{})

	if got := rights(t, p, "SESSION-PETER", "family"); got != (access.Rights{Read: true, Upload: true, Delete: true}) {
		t.Fatalf("the owner of the private folder: %+v", got)
	}
	if got := rights(t, p, "SESSION-ANNA", "year"); got != (access.Rights{Read: true}) {
		t.Fatalf("read only: %+v", got)
	}
}

func TestAFolderTheUserMayNotSeeGivesNoRightsAtAll(t *testing.T) {
	_, srv := newDSM(t)
	p := NewFileStation(srv.URL, library, FileStationOptions{})
	// Anna may read the share and the year folder, but DSM does not show her the private folder.
	if got := rights(t, p, "SESSION-ANNA", "family"); got != (access.Rights{}) {
		t.Fatalf("%+v", got)
	}
	// A session that DSM does not know is hidden from everything, and so is a user without any folder.
	for _, sid := range []string{"SESSION-NOBODY", "SESSION-NONE"} {
		if got := rights(t, p, sid, "public"); got != (access.Rights{}) {
			t.Fatalf("%s: %+v", sid, got)
		}
	}
}

func TestReadNeedsTheRightToListAndToEnterTheFolder(t *testing.T) {
	f, srv := newDSM(t)
	p := NewFileStation(srv.URL, library, FileStationOptions{})
	for name, a := range map[string]acl{
		"read without exec":     {Read: true, Write: true, Append: true, Del: true},
		"exec without read":     {Exec: true, Write: true, Append: true, Del: true},
		"write without reading": {Write: true, Append: true, Del: true},
	} {
		f.perms["SESSION-X"] = map[string]acl{"/photo": a}
		if got := rights(t, p, "SESSION-X", "public"); got != (access.Rights{}) {
			t.Errorf("%s: %+v", name, got)
		}
		delete(p.cache, "SESSION-X\x00public")
	}
}

func TestUploadNeedsBothWriteAndAppendAndDeleteNeedsDelete(t *testing.T) {
	f, srv := newDSM(t)
	p := NewFileStation(srv.URL, library, FileStationOptions{})
	cases := map[string]struct {
		acl  acl
		want access.Rights
	}{
		"write only":  {acl{Exec: true, Read: true, Write: true}, access.Rights{Read: true}},
		"append only": {acl{Exec: true, Read: true, Append: true}, access.Rights{Read: true}},
		"both":        {acl{Exec: true, Read: true, Write: true, Append: true}, access.Rights{Read: true, Upload: true}},
		"delete only": {acl{Exec: true, Read: true, Del: true}, access.Rights{Read: true, Delete: true}},
	}
	for name, c := range cases {
		f.perms["SESSION-X"] = map[string]acl{"/photo": c.acl}
		delete(p.cache, "SESSION-X\x00public")
		if got := rights(t, p, "SESSION-X", "public"); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestShareIsNeverGivenByDsm(t *testing.T) {
	_, srv := newDSM(t)
	p := NewFileStation(srv.URL, library, FileStationOptions{})
	if got := rights(t, p, "SESSION-PETER", "public"); got.Share {
		t.Fatal("DSM has no such right and PhotoPack's own is not built")
	}
}

func TestTheQuestionIsAFormWithTheSessionInHeadersAndNeverInTheAddress(t *testing.T) {
	f, srv := newDSM(t)
	p := NewFileStation(srv.URL, library, FileStationOptions{})
	rights(t, p, "SESSION-PETER", "year")
	r := f.last
	if r.Method != http.MethodPost || r.URL.RawQuery != "" || strings.Contains(r.URL.String(), "SESSION") {
		t.Fatalf("%s %s", r.Method, r.URL)
	}
	if c, _ := r.Cookie("id"); c == nil || c.Value != "SESSION-PETER" {
		t.Fatalf("cookie: %v", r.Header.Get("Cookie"))
	}
	if r.Header.Get("X-SYNO-TOKEN") != "TOKEN-ABCD01" || r.Header.Get("X-Real-IP") != "198.51.100.7" {
		t.Fatalf("headers: %v", r.Header)
	}
	if got := f.lastForm["path"][0]; got != `["/photo/2024"]` {
		t.Fatalf("the path File Station knows the folder by: %s", got)
	}
}

func TestOnlyTheFolderThatWasAskedForIsBelieved(t *testing.T) {
	f, srv := newDSM(t)
	p := NewFileStation(srv.URL, library, FileStationOptions{})
	// DSM answers with the rights of another folder than the one that was attached.
	f.realPaths["/photo/2024"] = "/volume1/photo/2023"
	if got := rights(t, p, "SESSION-PETER", "year"); got != (access.Rights{}) {
		t.Fatalf("%+v", got)
	}
}

func TestFoldersOutsideTheSharedFoldersOfDsmAreNeverShown(t *testing.T) {
	f, srv := newDSM(t)
	p := NewFileStation(srv.URL, library, FileStationOptions{})
	for _, id := range []string{"outside", "moved", "no-such-folder"} {
		if got := rights(t, p, "SESSION-PETER", id); got != (access.Rights{}) {
			t.Errorf("%s: %+v", id, got)
		}
	}
	if n := f.calls.Load(); n != 1 { // only /volume2/photo/2024 has a path that File Station could know
		t.Fatalf("DSM was asked %d times", n)
	}
}

func TestTheRightsDsmGaveAreBelievedForAWhileAndThenAskedAgain(t *testing.T) {
	f, srv := newDSM(t)
	c := &clock{time.Unix(1000, 0)}
	p := NewFileStation(srv.URL, library, FileStationOptions{Now: c.Now})
	for i := 0; i < 50; i++ {
		rights(t, p, "SESSION-PETER", "year")
	}
	rights(t, p, "SESSION-ANNA", "year") // another session is another question
	rights(t, p, "SESSION-PETER", "family")
	if n := f.calls.Load(); n != 3 {
		t.Fatalf("DSM was asked %d times", n)
	}
	// When Peter loses the right in DSM, it shows after the lifetime.
	delete(f.perms["SESSION-PETER"], "/photo/2024")
	c.now = c.now.Add(16 * time.Second)
	if got := rights(t, p, "SESSION-PETER", "year"); got != (access.Rights{}) {
		t.Fatalf("%+v", got)
	}
}

func TestADsmThatCannotBeReachedIsAnErrorAndNotAHiddenFolder(t *testing.T) {
	f, srv := newDSM(t)
	p := NewFileStation(srv.URL, library, FileStationOptions{})
	for name, set := range map[string]func(){
		"HTTP 500":            func() { f.status, f.body = 500, "oops" },
		"HTTP 302":            func() { f.status, f.body = 302, "" },
		"not JSON":            func() { f.status, f.body = 0, "<html>" },
		"an API that is gone": func() { f.status, f.body = 0, `{"success":false,"error":{"code":102}}` },
	} {
		f.status, f.body = 0, ""
		set()
		delete(p.cache, "SESSION-PETER\x00year")
		if _, err := p.Rights(context.Background(), userWith("SESSION-PETER"), "year"); err == nil {
			t.Errorf("%s was not an error", name)
		}
	}
	srv.Close()
	delete(p.cache, "SESSION-PETER\x00year")
	if _, err := p.Rights(context.Background(), userWith("SESSION-PETER"), "year"); err == nil {
		t.Error("a DSM that is down was not an error")
	}
}

func TestAnAnswerThatDsmGivesForASessionThatDoesNotCountIsNoRights(t *testing.T) {
	f, srv := newDSM(t)
	p := NewFileStation(srv.URL, library, FileStationOptions{})
	for _, code := range []string{"105", "106", "107", "119", "150"} {
		f.status, f.body = 0, `{"success":false,"error":{"code":`+code+`}}`
		delete(p.cache, "SESSION-PETER\x00year")
		if got := rights(t, p, "SESSION-PETER", "year"); got != (access.Rights{}) {
			t.Errorf("error %s: %+v", code, got)
		}
	}
	// Several folders, or none, in the answer to a question about one: nothing is believed.
	for _, body := range []string{`{"success":true,"data":{"files":[]}}`, `{"success":true,"data":{}}`} {
		f.body = body
		delete(p.cache, "SESSION-PETER\x00year")
		if got := rights(t, p, "SESSION-PETER", "year"); got != (access.Rights{}) {
			t.Errorf("%s: %+v", body, got)
		}
	}
}

func TestAUserWithoutASessionHasNoRights(t *testing.T) {
	f, srv := newDSM(t)
	p := NewFileStation(srv.URL, library, FileStationOptions{})
	r, err := p.Rights(context.Background(), access.User{ID: "x", Name: "x"}, "year")
	if err != nil || r != (access.Rights{}) || f.calls.Load() != 0 {
		t.Fatalf("%+v %v %d", r, err, f.calls.Load())
	}
}

func TestTheFileStationPathOfARealPath(t *testing.T) {
	for real, want := range map[string]string{
		"/volume1/photo":             "/photo",
		"/volume2/photo/2024/trip":   "/photo/2024/trip",
		"/volume12/share/a":          "/share/a",
		"/volume1/photo/../photo/x/": "/photo/x",
	} {
		if got, ok := fileStationPath(real); !ok || got != want {
			t.Errorf("%s: %q %v, want %q", real, got, ok, want)
		}
	}
	for _, real := range []string{"/volume1", "/volume1/", "/volumeUSB1/x", "/mnt/usb/photo", "photo", "", "/volume1/../etc/passwd"} {
		if got, ok := fileStationPath(real); ok {
			t.Errorf("%q gave %q", real, got)
		}
	}
}

func TestThePickedErrorsAreTheOnesOfTheGuide(t *testing.T) {
	// 105 no permission, 106 time-out, 107 replaced by another login, 119 unknown session, 150 another address.
	for _, code := range []int{105, 106, 107, 119, 150} {
		if !sessionErrors[code] {
			t.Errorf("%d", code)
		}
	}
	for _, code := range []int{100, 101, 102, 103, 104, 114, 408} {
		if sessionErrors[code] {
			t.Errorf("%d is a wrong question, not a session that does not count", code)
		}
	}
}

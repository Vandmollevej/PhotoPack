package people

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/facecv"
)

// Everything here is made up. A "face" is a vector that is built from the unit vectors of 128 directions, so the cosine
// between two faces is exactly what a test says; no photo and no real face data is used anywhere.

// unit makes a face from coefficients on the directions e0, e1, e2, ... and makes it length one.
func unit(coef ...float64) [facecv.EmbeddingSize]float32 {
	var v [facecv.EmbeddingSize]float32
	var n float64
	for _, c := range coef {
		n += c * c
	}
	n = math.Sqrt(n)
	for i, c := range coef {
		v[i] = float32(c / n)
	}
	return v
}

// at makes a face that has the given cosine with direction d, and is otherwise in the direction e(noise).
func at(d, noise int, cos float64) [facecv.EmbeddingSize]float32 {
	coef := make([]float64, max(d, noise)+1)
	coef[d] = cos
	coef[noise] += math.Sqrt(1 - cos*cos)
	return unit(coef...)
}

// near makes a face that has cosine 0.40 with direction 0 (the first person), and is otherwise in direction 1: a second
// person who is alike the first, but not alike enough to be taken for the same. i gives every face its own small noise.
func near(i int) [facecv.EmbeddingSize]float32 {
	coef := make([]float64, 51+i)
	coef[0], coef[1], coef[50+i] = 0.40, 0.904, 0.15
	return unit(coef...)
}

func face(emb [facecv.EmbeddingSize]float32) facecv.Face {
	return facecv.Face{X: 100, Y: 100, W: 200, H: 200, Score: 0.95, Embedding: emb}
}

type env struct {
	t    *testing.T
	svc  *Service
	n    int
	base time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "faces.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := NewService(db)
	svc.SetCropDir(filepath.Join(t.TempDir(), "faces"))
	return &env{t: t, svc: svc, base: time.Date(2025, 5, 1, 12, 0, 0, 0, time.UTC)}
}

// record stores one photo with the given faces in a folder, and returns the ids of the faces.
func (e *env) record(folder, scope string, faces ...[facecv.EmbeddingSize]float32) []string {
	e.t.Helper()
	e.n++
	var fs []facecv.Face
	for _, emb := range faces {
		fs = append(fs, face(emb))
	}
	ids, err := e.svc.Record(context.Background(), Recording{
		PhotoID: "photo-" + string(rune('a'+e.n/26)) + string(rune('a'+e.n%26)), FolderID: folder, Scope: scope,
		TakenAt: e.base.Add(time.Duration(e.n) * time.Hour), Size: 1000, ModTime: e.base,
		Width: 1000, Height: 800, Faces: fs,
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return ids
}

func (e *env) people(readable []string, filter string) []Person {
	e.t.Helper()
	got, err := e.svc.People(context.Background(), readable, PeopleQuery{Filter: filter, MinPhotos: 1})
	if err != nil {
		e.t.Fatal(err)
	}
	return got
}

var (
	ctx   = context.Background()
	open  = []string{"open"}
	both  = []string{"open", "private"}
	priv  = []string{"private"}
	nobod = []string(nil)
)

func TestFacesOfOnePersonAreGroupedAndOthersAreApart(t *testing.T) {
	e := newEnv(t)
	// Three photos of person A (direction 0) and two of person B (direction 1), each face a little different.
	e.record("open", "g", at(0, 10, 0.95))
	e.record("open", "g", at(0, 11, 0.93), at(1, 12, 0.94))
	e.record("open", "g", at(0, 13, 0.96))
	e.record("open", "g", at(1, 14, 0.92))

	got := e.people(open, "")
	if len(got) != 2 {
		t.Fatalf("got %d groups, want 2: %+v", len(got), got)
	}
	if got[0].Faces != 3 || got[0].Photos != 3 || got[1].Faces != 2 {
		t.Errorf("groups of %d and %d faces, want 3 and 2", got[0].Faces, got[1].Faces)
	}
	for _, p := range got {
		if p.Name != "" || p.CoverFace == "" {
			t.Errorf("a group has no name yet and has a face to show: %+v", p)
		}
	}
}

// R31: what the user may not read does not exist for the user, also not through people.
func TestAUserSeesOnlyWhatTheFoldersOfTheUserShow(t *testing.T) {
	e := newEnv(t)
	// Person A is in both folders (two photos); person B only in the private folder (three photos).
	e.record("open", "g", at(0, 10, 0.95))
	e.record("private", "g", at(0, 11, 0.94), at(1, 12, 0.95))
	e.record("private", "g", at(1, 13, 0.93))
	e.record("private", "g", at(1, 14, 0.94))
	all := e.people(both, "")
	if len(all) != 2 {
		t.Fatalf("with both folders: %d groups, want 2", len(all))
	}
	var a, b Person
	for _, p := range all {
		if p.Faces == 3 {
			b = p
		} else {
			a = p
		}
	}
	if a.ID == "" || a.Faces != 2 || b.ID == "" || b.Photos != 3 {
		t.Fatalf("groups: %+v", all)
	}
	// Name both as the owner of the private folder.
	if _, err := e.svc.Name(ctx, both, "owner", a.ID, "Anna"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Name(ctx, both, "owner", b.ID, "Secret Bo"); err != nil {
		t.Fatal(err)
	}

	// A guest who can read only the open folder sees Anna with the one photo that is open, and never Bo.
	guest := e.people(open, "")
	if len(guest) != 1 || guest[0].Name != "Anna" || guest[0].Faces != 1 || guest[0].Photos != 1 {
		t.Fatalf("the guest sees %+v", guest)
	}
	if _, err := e.svc.Person(ctx, open, b.ID); err != ErrNotFound {
		t.Errorf("a person that lives only in the private folder must not exist for the guest: %v", err)
	}
	if _, _, err := e.svc.PersonPhotos(ctx, open, b.ID, "", 10); err != ErrNotFound {
		t.Errorf("the photos of that person must not exist either: %v", err)
	}
	refs, _, err := e.svc.PersonPhotos(ctx, open, a.ID, "", 10)
	if err != nil || len(refs) != 1 {
		t.Fatalf("the guest may see the one open photo of Anna: %v %v", refs, err)
	}
	// The faces of the private folder cannot be fetched by the guest, but can by the owner.
	var privateFace string
	if err := e.svc.db.db.QueryRowContext(ctx, `SELECT id FROM faces WHERE folder_id = 'private' LIMIT 1`).Scan(&privateFace); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.VisibleFace(ctx, open, privateFace); err != ErrNotFound {
		t.Errorf("a face in the private folder must not exist for the guest: %v", err)
	}
	if _, err := e.svc.VisibleFace(ctx, priv, privateFace); err != nil {
		t.Errorf("the owner may fetch it: %v", err)
	}
	// Nobody who can read no folder sees anything, and cannot change anything.
	if got := e.people(nobod, ""); len(got) != 0 {
		t.Errorf("a user with no folder sees %+v", got)
	}
	if _, err := e.svc.Name(ctx, nobod, "nobody", a.ID, "Eve"); err != ErrNotFound {
		t.Errorf("a user with no folder must not be able to name a person: %v", err)
	}
	if _, err := e.svc.Name(ctx, open, "guest", b.ID, "Mallory"); err != ErrNotFound {
		t.Errorf("the guest must not be able to name a person that is only in the private folder: %v", err)
	}
	if err := e.svc.Ignore(ctx, open, "guest", privateFace); err != ErrNotFound {
		t.Errorf("the guest must not be able to act on a private face: %v", err)
	}
	if err := e.svc.Unassign(ctx, open, "guest", privateFace); err != ErrNotFound {
		t.Errorf("the guest must not be able to act on a private face: %v", err)
	}
	faces, photos, _, err := e.svc.Counts(ctx, open)
	if err != nil || faces != 1 || photos != 1 {
		t.Errorf("the guest's counts: %d faces, %d photos, %v", faces, photos, err)
	}

	// A face in the open folder that is like Bo, but not enough to be taken for him, is asked about. The guest is never told
	// "is this Secret Bo?", because the guest cannot see him. The owner is.
	e.record("open", "g", at(1, 20, 0.40))
	items, err := e.svc.Training(ctx, open, 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("the guest is asked about the one new group: %+v %v", items, err)
	}
	for _, it := range items {
		for _, sg := range it.Suggest {
			if sg.Name == "Secret Bo" {
				t.Errorf("the name of a person from the private folder was suggested to the guest")
			}
		}
	}
	items, err = e.svc.Training(ctx, both, 10)
	if err != nil {
		t.Fatal(err)
	}
	asked := false
	for _, it := range items {
		for _, sg := range it.Suggest {
			asked = asked || sg.Name == "Secret Bo"
		}
	}
	if !asked {
		t.Errorf("the owner must be asked \"is this Secret Bo?\": %+v", items)
	}
}

func TestNamingOneGroupTeachesTheOthers(t *testing.T) {
	e := newEnv(t)
	// Person X lives in direction 0. Person Y is alike X (cosine 0.40): apart from X, but alike enough to be asked about.
	for i := 0; i < 3; i++ {
		e.record("open", "g", at(0, 10+i, 0.95))
	}
	for i := 0; i < 3; i++ {
		e.record("open", "g", near(i))
	}
	if got := e.people(open, ""); len(got) != 2 {
		t.Fatalf("X and Y must be two groups, got %d", len(got))
	}
	// Before any answer, a new face like Y joins Y's group, not X.
	e.record("open", "g", near(3))
	groups := e.people(open, "")
	if len(groups) != 2 || groups[0].Faces+groups[1].Faces != 7 {
		t.Fatalf("groups: %+v", groups)
	}
	var gx, gy Person
	for _, g := range groups {
		if g.Faces == 3 {
			gx = g
		} else {
			gy = g
		}
	}
	if gx.ID == "" || gy.Faces != 4 {
		t.Fatalf("groups: %+v", groups)
	}

	// The user names X.
	if _, err := e.svc.Name(ctx, open, "u", gx.ID, "Xena"); err != nil {
		t.Fatal(err)
	}
	// Y is now asked about, and Xena is suggested, because the two are alike enough.
	items, err := e.svc.Training(ctx, open, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].PersonID != gy.ID || items[0].FaceCnt != 4 {
		t.Fatalf("training: %+v", items)
	}
	if len(items[0].Suggest) != 1 || items[0].Suggest[0].Name != "Xena" || items[0].Suggest[0].Similarity < 0.36 {
		t.Fatalf("suggestions: %+v", items[0].Suggest)
	}
	if len(items[0].Faces) != 4 {
		t.Errorf("the group is shown by its faces: %v", items[0].Faces)
	}
	// The user says: yes, Y is Xena.
	if err := e.svc.Merge(ctx, open, "u", gy.ID, gx.ID); err != nil {
		t.Fatal(err)
	}
	got := e.people(open, "")
	if len(got) != 1 || got[0].Name != "Xena" || got[0].Faces != 7 {
		t.Fatalf("after the answer: %+v", got)
	}
	// What the user said is learned: a new face like Y is placed in Xena without anybody asking.
	e.record("open", "g", near(4))
	got = e.people(open, "")
	if len(got) != 1 || got[0].Faces != 8 {
		t.Fatalf("a new face like Y must go to Xena: %+v", got)
	}
}

func TestADifferentAnswerIsRemembered(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 3; i++ {
		e.record("open", "g", at(0, 10+i, 0.95))
	}
	for i := 0; i < 3; i++ {
		e.record("open", "g", near(i))
	}
	groups := e.people(open, "")
	if len(groups) != 2 {
		t.Fatalf("got %+v", groups)
	}
	var gx, gy Person
	for _, g := range groups {
		if g.Faces == 3 && gx.ID == "" {
			gx = g
		} else {
			gy = g
		}
	}
	if gx.ID == gy.ID || gy.ID == "" {
		t.Fatalf("groups: %+v", groups)
	}
	if _, err := e.svc.Name(ctx, open, "u", gx.ID, "Xena"); err != nil {
		t.Fatal(err)
	}
	items, _ := e.svc.Training(ctx, open, 5)
	if len(items) != 1 || len(items[0].Suggest) == 0 {
		t.Fatalf("the group must be asked about, with a suggestion: %+v", items)
	}
	// No, it is not Xena.
	if err := e.svc.Reject(ctx, open, "u", items[0].PersonID, gx.ID); err != nil {
		t.Fatal(err)
	}
	items, _ = e.svc.Training(ctx, open, 5)
	if len(items) != 1 || len(items[0].Suggest) != 0 {
		t.Errorf("Xena must not be suggested again: %+v", items)
	}
	// Naming X again (the learning runs after every answer) does not join them.
	if _, err := e.svc.Name(ctx, open, "u", gx.ID, "Xena"); err != nil {
		t.Fatal(err)
	}
	if got := e.people(open, ""); len(got) != 2 {
		t.Errorf("a group that was rejected must stay apart: %+v", got)
	}
}

func TestTheSameNameJoinsPeopleAndNamesAreChecked(t *testing.T) {
	e := newEnv(t)
	e.record("open", "g", at(0, 10, 0.95))
	e.record("open", "g", at(1, 11, 0.95))
	got := e.people(open, "")
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	r1, err := e.svc.Name(ctx, open, "u", got[0].ID, "  Anna   Lund ")
	if err != nil || r1.MergedInto != "" {
		t.Fatalf("%+v %v", r1, err)
	}
	r2, err := e.svc.Name(ctx, open, "u", got[1].ID, "anna lund")
	if err != nil || r2.MergedInto != got[0].ID || r2.PersonID != got[0].ID {
		t.Fatalf("the same name (capital letters do not count) must join the two: %+v %v", r2, err)
	}
	all := e.people(open, "")
	if len(all) != 1 || all[0].Name != "Anna Lund" || all[0].Faces != 2 {
		t.Fatalf("after naming: %+v", all)
	}
	for _, bad := range []string{"", "   ", "tab\there", strings.Repeat("x", 81)} {
		if _, err := e.svc.Name(ctx, open, "u", all[0].ID, bad); err != ErrBadName {
			t.Errorf("the name %q must be refused: %v", bad, err)
		}
	}
}

func TestAWrongFaceCanBeTakenOutAndIgnored(t *testing.T) {
	e := newEnv(t)
	var ids []string
	for i := 0; i < 3; i++ {
		ids = append(ids, e.record("open", "g", at(0, 10+i, 0.95))...)
	}
	g := e.people(open, "")
	if len(g) != 1 || g[0].Faces != 3 {
		t.Fatalf("got %+v", g)
	}
	if _, err := e.svc.Name(ctx, open, "u", g[0].ID, "Anna"); err != nil {
		t.Fatal(err)
	}
	// The user says that the third face is not Anna: it leaves, into a group of its own, and does not come back.
	if err := e.svc.Unassign(ctx, open, "u", ids[2]); err != nil {
		t.Fatal(err)
	}
	all := e.people(open, "")
	if len(all) != 2 {
		t.Fatalf("after taking a face out: %+v", all)
	}
	for _, p := range all {
		if p.Name == "Anna" && p.Faces != 2 {
			t.Errorf("Anna must have two faces now: %+v", p)
		}
		if p.Name == "" && p.Faces != 1 {
			t.Errorf("the face that left is alone: %+v", p)
		}
	}
	// And a face that is not a face at all can be ignored: it is gone from every list.
	if err := e.svc.Ignore(ctx, open, "u", ids[2]); err != nil {
		t.Fatal(err)
	}
	if got := e.people(open, ""); len(got) != 1 || got[0].Faces != 2 {
		t.Errorf("after ignoring: %+v", got)
	}
	if _, err := e.svc.VisibleFace(ctx, open, ids[2]); err != ErrNotFound {
		t.Errorf("an ignored face must not be shown: %v", err)
	}
}

func TestSkippedGroupsComeBackAfterADay(t *testing.T) {
	e := newEnv(t)
	e.record("open", "g", at(0, 10, 0.95))
	g := e.people(open, "")[0]
	if err := e.svc.Skip(ctx, open, g.ID); err != nil {
		t.Fatal(err)
	}
	if items, _ := e.svc.Training(ctx, open, 5); len(items) != 0 {
		t.Errorf("a skipped group must not be asked about now: %+v", items)
	}
	e.svc.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if items, _ := e.svc.Training(ctx, open, 5); len(items) != 1 {
		t.Errorf("a skipped group comes back after a day: %+v", items)
	}
}

func TestFragmentsAreJoined(t *testing.T) {
	e := newEnv(t)
	f1 := unit(1)
	f2 := unit(0.45, math.Sqrt(1-0.45*0.45)) // cosine 0.45 with f1: a group of its own
	e.record("open", "g", f1)
	e.record("open", "g", f2)
	if len(e.people(open, "")) != 2 {
		t.Fatal("f1 and f2 must start as two groups")
	}
	// A face between them: it joins one of the two, and the two groups are then alike enough to be one.
	f3 := unit(1+0.45, math.Sqrt(1-0.45*0.45))
	e.record("open", "g", f3)
	if err := e.svc.Consolidate(ctx); err != nil {
		t.Fatal(err)
	}
	got := e.people(open, "")
	if len(got) != 1 || got[0].Faces != 3 {
		t.Fatalf("after joining: %+v", got)
	}
}

func TestFoldersThatKeepTheirPeopleDoNotMix(t *testing.T) {
	e := newEnv(t)
	// The same person in a global folder and in a folder that keeps its people to itself.
	e.record("open", "g", at(0, 10, 0.95))
	e.record("private", "f:private", at(0, 11, 0.95))
	e.record("private", "f:private", at(0, 12, 0.95))
	got := e.people(both, "")
	if len(got) != 2 {
		t.Fatalf("two groups were expected, one for each scope: %+v", got)
	}
	// Two people of different scopes cannot be made one.
	if err := e.svc.Merge(ctx, both, "u", got[0].ID, got[1].ID); err != ErrOtherScope {
		t.Errorf("merging across scopes: %v", err)
	}
}

func TestChangingTheModeOfAFolderStartsOver(t *testing.T) {
	e := newEnv(t)
	if err := e.svc.SetFolderMode(ctx, "open", ModeGlobal); err != nil {
		t.Fatal(err)
	}
	ids := e.record("open", "g", at(0, 10, 0.95))
	if modes, _ := e.svc.FolderModes(ctx); modes["open"] != ModeGlobal {
		t.Fatalf("modes %v", modes)
	}
	if err := e.svc.SetFolderMode(ctx, "open", ""); err != nil {
		t.Fatal(err)
	}
	if modes, _ := e.svc.FolderModes(ctx); len(modes) != 0 {
		t.Errorf("a folder that is off has no mode: %v", modes)
	}
	if got := e.people(open, ""); len(got) != 0 {
		t.Errorf("turning a folder off deletes what was found in it: %+v", got)
	}
	if _, err := e.svc.db.Face(ctx, ids[0]); err != ErrNotFound {
		t.Errorf("the face is gone: %v", err)
	}
	if err := e.svc.SetFolderMode(ctx, "open", "nonsense"); err == nil {
		t.Error("a mode that does not exist was accepted")
	}
}

func TestAPhotoThatIsReadAgainKeepsWhatTheUserSaid(t *testing.T) {
	e := newEnv(t)
	ids := e.record("open", "g", at(0, 10, 0.95))
	g := e.people(open, "")[0]
	if _, err := e.svc.Name(ctx, open, "u", g.ID, "Anna"); err != nil {
		t.Fatal(err)
	}
	// The same photo is read again (the file changed, or a new model): same place, new numbers.
	f, err := e.svc.db.Face(ctx, ids[0])
	if err != nil || f.State != StateConfirmed {
		t.Fatalf("the face was confirmed by naming: %+v %v", f, err)
	}
	_, err = e.svc.Record(ctx, Recording{
		PhotoID: f.PhotoID, FolderID: "open", Scope: "g", TakenAt: f.TakenAt, Size: 1000, ModTime: e.base,
		Width: 1000, Height: 800, Faces: []facecv.Face{face(at(0, 30, 0.9))},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := e.people(open, "")
	if len(got) != 1 || got[0].Name != "Anna" || got[0].Faces != 1 {
		t.Fatalf("the answer must survive a new reading: %+v", got)
	}
}

func TestPhotosThatAreGoneAreForgotten(t *testing.T) {
	e := newEnv(t)
	e.record("open", "g", at(0, 10, 0.95))
	e.record("open", "g", at(0, 11, 0.95))
	var photo string
	if err := e.svc.db.db.QueryRowContext(ctx, `SELECT photo_id FROM faces LIMIT 1`).Scan(&photo); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Forget(ctx, []string{photo}); err != nil {
		t.Fatal(err)
	}
	if got := e.people(open, ""); len(got) != 1 || got[0].Faces != 1 {
		t.Errorf("after forgetting a photo: %+v", got)
	}
	done, _ := e.svc.analyzedPhotos(ctx, "open")
	if _, ok := done[photo]; ok || len(done) != 1 {
		t.Errorf("the photo must be unnoted: %v", done)
	}
}

func TestPersonPhotosArePagedNewestFirst(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 5; i++ {
		e.record("open", "g", at(0, 10+i, 0.95))
	}
	g := e.people(open, "")[0]
	first, next, err := e.svc.PersonPhotos(ctx, open, g.ID, "", 2)
	if err != nil || len(first) != 2 || next == "" {
		t.Fatalf("first page: %v %q %v", first, next, err)
	}
	second, next2, err := e.svc.PersonPhotos(ctx, open, g.ID, next, 2)
	if err != nil || len(second) != 2 || next2 == "" {
		t.Fatalf("second page: %v %q %v", second, next2, err)
	}
	third, next3, err := e.svc.PersonPhotos(ctx, open, g.ID, next2, 2)
	if err != nil || len(third) != 1 || next3 != "" {
		t.Fatalf("third page: %v %q %v", third, next3, err)
	}
	if !first[0].TakenAt.After(first[1].TakenAt) || !first[1].TakenAt.After(second[0].TakenAt) || !second[1].TakenAt.After(third[0].TakenAt) {
		t.Errorf("the photos must come newest first: %v %v %v", first, second, third)
	}
	if _, _, err := e.svc.PersonPhotos(ctx, open, g.ID, "!!not a cursor", 2); err == nil {
		t.Error("a bad cursor was accepted")
	}
}

func TestTheFacesOfAPersonArePagedAndFollowTheFolders(t *testing.T) {
	e := newEnv(t)
	// Person A has three faces in the open folder and two in the private one.
	for i := 0; i < 3; i++ {
		e.record("open", "g", at(0, 10+i, 0.95))
	}
	for i := 0; i < 2; i++ {
		e.record("private", "g", at(0, 20+i, 0.95))
	}
	a := e.people(both, "")[0]
	if _, err := e.svc.Name(ctx, both, "u", a.ID, "Anna"); err != nil { // the best faces are confirmed, and come first
		t.Fatal(err)
	}
	all, err := e.svc.PersonFaces(ctx, both, a.ID, 0, 100)
	if err != nil || len(all) != 5 || !all[0].Confirmed {
		t.Fatalf("all faces: %v %v", all, err)
	}
	guest, err := e.svc.PersonFaces(ctx, open, a.ID, 0, 100)
	if err != nil || len(guest) != 3 {
		t.Fatalf("the guest sees only the faces of the open folder: %v %v", guest, err)
	}
	page, err := e.svc.PersonFaces(ctx, both, a.ID, 4, 100)
	if err != nil || len(page) != 1 {
		t.Fatalf("the last page: %v %v", page, err)
	}
	if _, err := e.svc.PersonFaces(ctx, nobod, a.ID, 0, 10); err != ErrNotFound {
		t.Errorf("a user with no folder: %v", err)
	}
	// A face that is taken out is no longer one of the person's.
	if err := e.svc.Unassign(ctx, both, "u", all[4].ID); err != nil {
		t.Fatal(err)
	}
	left, _ := e.svc.PersonFaces(ctx, both, a.ID, 0, 100)
	if len(left) != 4 {
		t.Errorf("after taking one out: %v", left)
	}
}

func TestTheListOfPeopleCanBeFilteredAndPaged(t *testing.T) {
	e := newEnv(t)
	// Direction 0: five photos. Direction 1: one photo. Direction 2: three photos.
	for i := 0; i < 5; i++ {
		e.record("open", "g", at(0, 10+i, 0.95))
	}
	e.record("open", "g", at(1, 20, 0.95))
	for i := 0; i < 3; i++ {
		e.record("open", "g", at(2, 30+i, 0.95))
	}
	named, _ := e.svc.People(ctx, open, PeopleQuery{Filter: "all"}) // groups of three photos or more
	if len(named) != 2 || named[0].Photos != 5 || named[1].Photos != 3 {
		t.Errorf("the default list: %+v", named)
	}
	if _, err := e.svc.Name(ctx, open, "u", named[1].ID, "Cleo"); err != nil {
		t.Fatal(err)
	}
	all, _ := e.svc.People(ctx, open, PeopleQuery{MinPhotos: 1})
	if len(all) != 3 || all[0].Name != "Cleo" {
		t.Errorf("a named person comes first: %+v", all)
	}
	if got, _ := e.svc.People(ctx, open, PeopleQuery{Filter: "named", MinPhotos: 1}); len(got) != 1 {
		t.Errorf("named: %+v", got)
	}
	if got, _ := e.svc.People(ctx, open, PeopleQuery{Filter: "unnamed", MinPhotos: 1}); len(got) != 2 {
		t.Errorf("unnamed: %+v", got)
	}
	if got, _ := e.svc.People(ctx, open, PeopleQuery{MinPhotos: 1, Limit: 1, Offset: 1}); len(got) != 1 || got[0].ID != all[1].ID {
		t.Errorf("a page: %+v", got)
	}
}

func TestSettingsAndWipe(t *testing.T) {
	e := newEnv(t)
	if on, _ := e.svc.Enabled(ctx); on {
		t.Fatal("face recognition must be off until an administrator switches it on")
	}
	if err := e.svc.SetEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetPaused(ctx, true); err != nil {
		t.Fatal(err)
	}
	if on, _ := e.svc.Enabled(ctx); !on {
		t.Error("enabled")
	}
	if p, _ := e.svc.Paused(ctx); !p {
		t.Error("paused")
	}
	e.record("open", "g", at(0, 10, 0.95))
	if err := e.svc.Wipe(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.people(open, ""); len(got) != 0 {
		t.Errorf("after the wipe: %+v", got)
	}
	if on, _ := e.svc.Enabled(ctx); !on {
		t.Error("the settings stay after a wipe")
	}
	// A new face after the wipe starts a new group (the profiles were forgotten too).
	e.record("open", "g", at(0, 10, 0.95))
	if got := e.people(open, ""); len(got) != 1 || got[0].Faces != 1 {
		t.Errorf("after the wipe and a new face: %+v", got)
	}
}

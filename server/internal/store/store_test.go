package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func day(n int) time.Time { return time.Date(2025, 1, n, 12, 0, 0, 0, time.UTC) }

func photo(id, folder string, taken time.Time, media string) Photo {
	return Photo{ID: id, FolderID: folder, RelPath: id + ".jpg", Media: media, TakenAt: taken, ModTime: taken}
}

func TestFoldersAndListing(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	for _, f := range []Folder{{ID: "f1", Name: "Holiday", RootPath: "/x/holiday"}, {ID: "f2", Name: "Family", RootPath: "/x/family"}} {
		if err := s.AddFolder(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	folders, err := s.Folders(ctx)
	if err != nil || len(folders) != 2 || folders[0].Name != "Family" {
		t.Fatalf("folders: %+v, %v", folders, err)
	}

	if err := s.ReplaceFolderPhotos(ctx, "f1", []Photo{photo("a", "f1", day(1), "photo"), photo("b", "f1", day(3), "live"), photo("c", "f1", day(2), "video")}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceFolderPhotos(ctx, "f2", []Photo{photo("d", "f2", day(4), "photo")}); err != nil {
		t.Fatal(err)
	}

	ids := func(ps []Photo) []string {
		var out []string
		for _, p := range ps {
			out = append(out, p.ID)
		}
		return out
	}

	got, _, err := s.ListPhotos(ctx, Query{FolderIDs: []string{"f1", "f2"}})
	if err != nil || len(got) != 4 || ids(got)[0] != "d" || ids(got)[3] != "a" {
		t.Fatalf("all: %v, %v", ids(got), err)
	}
	// Only the folders in the query are searched: the other folder never leaks.
	got, _, _ = s.ListPhotos(ctx, Query{FolderIDs: []string{"f1"}})
	if len(got) != 3 {
		t.Fatalf("f1 only: %v", ids(got))
	}
	if got, _, _ := s.ListPhotos(ctx, Query{}); len(got) != 0 {
		t.Fatalf("no folders must give no photos, got %v", ids(got))
	}
	got, _, _ = s.ListPhotos(ctx, Query{FolderIDs: []string{"f1", "f2"}, Media: "live"})
	if len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("live: %v", ids(got))
	}
	got, _, _ = s.ListPhotos(ctx, Query{FolderIDs: []string{"f1", "f2"}, From: day(2), To: day(4)})
	if len(got) != 2 {
		t.Fatalf("period: %v", ids(got))
	}
}

func TestPaging(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if err := s.AddFolder(ctx, Folder{ID: "f", Name: "F", RootPath: "/x"}); err != nil {
		t.Fatal(err)
	}
	var items []Photo
	for i := 1; i <= 7; i++ {
		items = append(items, photo(string(rune('a'+i)), "f", day(i), "photo"))
	}
	// Two photos taken in the same second must still page correctly.
	items = append(items, photo("z1", "f", day(7), "photo"))
	if err := s.ReplaceFolderPhotos(ctx, "f", items); err != nil {
		t.Fatal(err)
	}
	var seen []string
	cursor := ""
	for pages := 0; pages < 10; pages++ {
		got, next, err := s.ListPhotos(ctx, Query{FolderIDs: []string{"f"}, Limit: 3, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range got {
			seen = append(seen, p.ID)
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) != 8 {
		t.Fatalf("saw %v", seen)
	}
	uniq := map[string]bool{}
	for _, id := range seen {
		uniq[id] = true
	}
	if len(uniq) != 8 {
		t.Fatalf("duplicates in %v", seen)
	}
	if _, _, err := s.ListPhotos(ctx, Query{FolderIDs: []string{"f"}, Cursor: "not-a-cursor"}); !errors.Is(err, ErrBadCursor) {
		t.Fatalf("bad cursor: %v", err)
	}
}

func TestReplaceRemovesVanishedPhotos(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if err := s.AddFolder(ctx, Folder{ID: "f", Name: "F", RootPath: "/x"}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceFolderPhotos(ctx, "f", []Photo{photo("a", "f", day(1), "photo"), photo("b", "f", day(2), "photo")}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceFolderPhotos(ctx, "f", []Photo{photo("b", "f", day(2), "photo")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PhotoByID(ctx, "a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a should be gone: %v", err)
	}
	if _, err := s.PhotoByID(ctx, "b"); err != nil {
		t.Fatal(err)
	}
}

func TestTheSameFolderCannotBeAttachedTwice(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if err := s.AddFolder(ctx, Folder{ID: "f1", Name: "One", RootPath: "/x/photo"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddFolder(ctx, Folder{ID: "f2", Name: "Two", RootPath: "/x/photo"}); !errors.Is(err, ErrExists) {
		t.Fatalf("a second folder at the same place: %v", err)
	}
	if err := s.AddFolder(ctx, Folder{ID: "f2", Name: "Two", RootPath: "/x/other"}); err != nil {
		t.Fatalf("another place is fine: %v", err)
	}
}

func TestFolderPhotosAreFoundByPathAndMetaIsKept(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if err := s.AddFolder(ctx, Folder{ID: "f", Name: "F", RootPath: "/x"}); err != nil {
		t.Fatal(err)
	}
	live := photo("a", "f", day(1), "live")
	live.VideoPath = "a.mov"
	live.Width, live.Height, live.Size = 40, 20, 1234
	if err := s.ReplaceFolderPhotos(ctx, "f", []Photo{live, photo("b", "f", day(2), "photo")}); err != nil {
		t.Fatal(err)
	}
	got, err := s.FolderPhotos(ctx, "f")
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	a := got["a.jpg"]
	if a.VideoPath != "a.mov" || a.Width != 40 || a.Height != 20 || a.Size != 1234 || !a.ModTime.Equal(day(1)) {
		t.Fatalf("the details are kept: %+v", a)
	}
	if other, _ := s.FolderPhotos(ctx, "nope"); len(other) != 0 {
		t.Fatalf("another folder has nothing: %v", other)
	}

	if v, err := s.Meta(ctx, "index_version"); err != nil || v != "" {
		t.Fatalf("a setting that was never written: %q %v", v, err)
	}
	for _, v := range []string{"1", "2"} {
		if err := s.SetMeta(ctx, "index_version", v); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.Meta(ctx, "index_version"); got != v {
			t.Fatalf("wrote %q, read %q", v, got)
		}
	}
}

func TestSavePhotosAddsAndUpdatesButNeverRemoves(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	for _, f := range []Folder{{ID: "f1", Name: "A", RootPath: "/x/a"}, {ID: "f2", Name: "B", RootPath: "/x/b"}} {
		if err := s.AddFolder(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SavePhotos(ctx, nil); err != nil {
		t.Fatalf("nothing to save is fine: %v", err)
	}
	if err := s.SavePhotos(ctx, []Photo{photo("a", "f1", day(1), "photo"), photo("b", "f1", day(2), "photo"), photo("c", "f2", day(3), "photo")}); err != nil {
		t.Fatal(err)
	}
	// Later, another batch: one item has changed and one is new. What was saved before does not go away.
	changed := photo("b", "f1", day(5), "live")
	changed.Width, changed.Height = 40, 30
	if err := s.SavePhotos(ctx, []Photo{changed, photo("d", "f1", day(4), "photo")}); err != nil {
		t.Fatal(err)
	}
	got, err := s.FolderPhotos(ctx, "f1")
	if err != nil || len(got) != 3 {
		t.Fatalf("f1: %v %v", got, err)
	}
	if p := got["b.jpg"]; p.Media != "live" || p.Width != 40 || !p.TakenAt.Equal(day(5)) {
		t.Fatalf("a changed item is updated: %+v", p)
	}
	if n, _ := s.CountPhotos(ctx, "f2"); n != 1 {
		t.Fatalf("the other folder is not touched: %d", n)
	}
}

func TestRemoveOtherPhotosRemovesTheFilesThatAreGoneAndNothingElse(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	for _, f := range []Folder{{ID: "f1", Name: "A", RootPath: "/x/a"}, {ID: "f2", Name: "B", RootPath: "/x/b"}} {
		if err := s.AddFolder(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SavePhotos(ctx, []Photo{photo("a", "f1", day(1), "photo"), photo("b", "f1", day(2), "photo"), photo("c", "f1", day(3), "photo"), photo("d", "f2", day(4), "photo")}); err != nil {
		t.Fatal(err)
	}
	removed, err := s.RemoveOtherPhotos(ctx, "f1", map[string]struct{}{"a": {}, "c": {}})
	if err != nil || removed != 1 {
		t.Fatalf("one file is gone: %d %v", removed, err)
	}
	got, _ := s.FolderPhotos(ctx, "f1")
	if _, ok := got["b.jpg"]; ok || len(got) != 2 {
		t.Fatalf("b is gone, a and c stay: %v", got)
	}
	if n, _ := s.CountPhotos(ctx, "f2"); n != 1 {
		t.Fatalf("the other folder is not touched: %d", n)
	}
	// Saying that nothing is kept empties that folder, and only that folder.
	if removed, err := s.RemoveOtherPhotos(ctx, "f1", nil); err != nil || removed != 2 {
		t.Fatalf("everything of f1 goes: %d %v", removed, err)
	}
	if n, _ := s.CountPhotos(ctx, "f2"); n != 1 {
		t.Fatalf("the other folder is still not touched: %d", n)
	}
}

func TestListingWorksWhileAScanKeepsSaving(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if err := s.AddFolder(ctx, Folder{ID: "f1", Name: "A", RootPath: "/x/a"}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	var readErr error
	wg.Add(1)
	go func() { // the one that lists photos, as the app does while the first reading goes on
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			if _, _, err := s.ListPhotos(ctx, Query{FolderIDs: []string{"f1"}, Limit: 50}); err != nil {
				readErr = err
				return
			}
		}
	}()
	for batch := 0; batch < 30; batch++ {
		var items []Photo
		for i := 0; i < 20; i++ {
			items = append(items, photo(fmt.Sprintf("p%02d-%02d", batch, i), "f1", day(1+i%28), "photo"))
		}
		if err := s.SavePhotos(ctx, items); err != nil {
			t.Fatal(err)
		}
	}
	close(done)
	wg.Wait()
	if readErr != nil {
		t.Fatalf("listing while saving: %v", readErr)
	}
	if n, _ := s.CountPhotos(ctx, "f1"); n != 600 {
		t.Fatalf("all batches are in: %d", n)
	}
}

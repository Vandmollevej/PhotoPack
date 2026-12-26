package folders

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

// layout creates, below a temporary folder:
//
//	volume1/photo/2024/            an ordinary share with a sub-folder
//	volume1/private-family/        a second share
//	volume1/@eaDir/                a system folder of the volume
//	volume1/photo/@eaDir/          a system folder inside a share
//	volume1/photo/.hidden/         a hidden folder
//	volume1/notes.txt              a file
//	volume1/leak                   a link to ../outside
//	volume1/photo/inner-leak       a link to ../../outside
//	volume1/photo/inner-ok         a link to 2024 (stays inside)
//	outside/                       a folder that is in no allowed root
//	data/                          the package's own data folder
func layout(t *testing.T) (tmp string, roots []string) {
	t.Helper()
	tmp = t.TempDir()
	mk := func(p ...string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(append([]string{tmp}, p...)...), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mk("volume1", "photo", "2024")
	mk("volume1", "private-family")
	mk("volume1", "@eaDir")
	mk("volume1", "photo", "@eaDir")
	mk("volume1", "photo", ".hidden")
	mk("outside")
	mk("data")
	if err := os.WriteFile(filepath.Join(tmp, "volume1", "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(tmp, name)); err != nil {
			t.Fatal(err)
		}
	}
	link(filepath.Join(tmp, "outside"), "volume1/leak")
	link(filepath.Join(tmp, "outside"), "volume1/photo/inner-leak")
	link(filepath.Join(tmp, "volume1", "photo", "2024"), "volume1/photo/inner-ok")
	return tmp, []string{filepath.Join(tmp, "volume1"), filepath.Join(tmp, "volume2-that-does-not-exist")}
}

func TestResolve(t *testing.T) {
	tmp, roots := layout(t)
	v1 := filepath.Join(tmp, "volume1")
	real, _ := filepath.EvalSymlinks(v1) // the temporary folder itself may be reached through a link
	for _, tc := range []struct {
		name string
		dir  string
		want error
		real string // the expected real path, when it is accepted
	}{
		{"a share", filepath.Join(v1, "photo"), nil, filepath.Join(real, "photo")},
		{"a folder in a share", filepath.Join(v1, "photo", "2024"), nil, filepath.Join(real, "photo", "2024")},
		{"a path with dots is cleaned first", filepath.Join(v1, "photo", "..", "private-family"), nil, filepath.Join(real, "private-family")},
		{"a link that stays inside is followed", filepath.Join(v1, "photo", "inner-ok"), nil, filepath.Join(real, "photo", "2024")},
		{"the whole volume", v1, ErrNotAllowed, ""},
		{"outside every root", filepath.Join(tmp, "outside"), ErrNotAllowed, ""},
		{"dots that climb out of the root", filepath.Join(v1, "..", "outside"), ErrNotAllowed, ""},
		{"a link that leaves the root", filepath.Join(v1, "leak"), ErrNotAllowed, ""},
		{"a link inside a share that leaves the root", filepath.Join(v1, "photo", "inner-leak"), ErrNotAllowed, ""},
		{"a system folder of the volume", filepath.Join(v1, "@eaDir"), ErrNotAllowed, ""},
		{"a system folder inside a share", filepath.Join(v1, "photo", "@eaDir"), ErrNotAllowed, ""},
		{"a file", filepath.Join(v1, "notes.txt"), ErrNotAllowed, ""},
		{"a folder that is not there", filepath.Join(v1, "nope"), ErrNotFound, ""},
		{"a relative path", "volume1/photo", ErrNotAllowed, ""},
		{"an empty path", "", ErrNotAllowed, ""},
		{"a path with a zero byte", v1 + "/photo\x00x", ErrNotAllowed, ""},
		{"the data folder, which is outside the roots", filepath.Join(tmp, "data"), ErrNotAllowed, ""},
	} {
		got, err := Resolve(tc.dir, roots, filepath.Join(tmp, "data"))
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: error %v, want %v", tc.name, err, tc.want)
			continue
		}
		if tc.want == nil && got != tc.real {
			t.Errorf("%s: real path %q, want %q", tc.name, got, tc.real)
		}
	}
}

func TestResolveRefusesAFolderThatHoldsAForbiddenPlace(t *testing.T) {
	tmp, roots := layout(t)
	// The data folder lies inside the share "photo", and so the whole share may not be attached.
	inside := filepath.Join(tmp, "volume1", "photo", "package-data")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(filepath.Join(tmp, "volume1", "photo"), roots, inside); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("a share that holds the data folder: %v", err)
	}
	if _, err := Resolve(filepath.Join(tmp, "volume1", "private-family"), roots, inside); err != nil {
		t.Fatalf("another share is fine: %v", err)
	}
}

func TestBrowse(t *testing.T) {
	tmp, roots := layout(t)
	v1 := filepath.Join(tmp, "volume1")
	real, _ := filepath.EvalSymlinks(v1)

	// Nothing given: the roots that exist on this NAS.
	_, names, err := Browse("", roots)
	if err != nil || !reflect.DeepEqual(names, []string{real}) {
		t.Fatalf("roots: %v, %v", names, err)
	}

	// A root: the shares, without files, links, system folders and hidden folders.
	got, names, err := Browse(v1, roots)
	if err != nil || got != real || !reflect.DeepEqual(names, []string{"photo", "private-family"}) {
		t.Fatalf("volume: %q %v %v", got, names, err)
	}

	// A share: its folders, again without links to folders and without system and hidden ones.
	_, names, err = Browse(filepath.Join(v1, "photo"), roots)
	if err != nil || !reflect.DeepEqual(names, []string{"2024"}) {
		t.Fatalf("share: %v, %v", names, err)
	}

	for name, dir := range map[string]string{
		"outside the roots": filepath.Join(tmp, "outside"),
		"a link out":        filepath.Join(v1, "leak"),
		"a file":            filepath.Join(v1, "notes.txt"),
		"a relative path":   "volume1",
	} {
		if _, _, err := Browse(dir, roots); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := Browse(filepath.Join(v1, "nope"), roots); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing folder: %v", err)
	}
}

func TestResolveSaysWhenPhotoPackMayNotReadTheFolder(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file permissions do not stop this user")
	}
	tmp, roots := layout(t)
	locked := filepath.Join(tmp, "volume1", "private-family")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	if _, err := Resolve(locked, roots); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("attaching: %v", err)
	}
	if _, _, err := Browse(locked, roots); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("browsing: %v", err)
	}
	// The ordinary share next to it is not affected.
	if _, err := Resolve(filepath.Join(tmp, "volume1", "photo"), roots); err != nil {
		t.Fatalf("an ordinary share: %v", err)
	}
}

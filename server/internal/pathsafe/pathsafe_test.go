package pathsafe

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// layout creates:
//
//	<tmp>/library/holiday/a.jpg
//	<tmp>/library-evil/secret.txt          (a sibling whose name starts like the root)
//	<tmp>/outside/secret.txt
//	<tmp>/library/leak.jpg   -> ../outside/secret.txt   (symlink to a file outside)
//	<tmp>/library/linkdir    -> ../outside               (symlink to a folder outside)
//	<tmp>/library/inside     -> holiday                  (symlink that stays inside)
func layout(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(tmp, "library", "holiday"), 0o755))
	must(os.MkdirAll(filepath.Join(tmp, "library-evil"), 0o755))
	must(os.MkdirAll(filepath.Join(tmp, "outside"), 0o755))
	must(os.WriteFile(filepath.Join(tmp, "library", "holiday", "a.jpg"), []byte("photo"), 0o644))
	must(os.WriteFile(filepath.Join(tmp, "library-evil", "secret.txt"), []byte("evil"), 0o644))
	must(os.WriteFile(filepath.Join(tmp, "outside", "secret.txt"), []byte("secret"), 0o644))
	must(os.Symlink("../outside/secret.txt", filepath.Join(tmp, "library", "leak.jpg")))
	must(os.Symlink("../outside", filepath.Join(tmp, "library", "linkdir")))
	must(os.Symlink("holiday", filepath.Join(tmp, "library", "inside")))
	return filepath.Join(tmp, "library")
}

func TestOpensFilesInsideTheRoot(t *testing.T) {
	root := layout(t)
	for _, rel := range []string{"holiday/a.jpg", "inside/a.jpg"} {
		f, err := Open(root, rel)
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		b, _ := io.ReadAll(f)
		f.Close()
		if string(b) != "photo" {
			t.Fatalf("%s: read %q", rel, b)
		}
	}
}

func TestRefusesEverythingThatLeavesTheRoot(t *testing.T) {
	root := layout(t)
	for _, rel := range []string{
		"../outside/secret.txt",
		"holiday/../../outside/secret.txt",
		"../library-evil/secret.txt",
		"/etc/passwd",
		"leak.jpg",
		"linkdir/secret.txt",
		"holiday/a.jpg\x00.png",
		"",
		".",
	} {
		f, err := Open(root, rel)
		if err == nil {
			f.Close()
			t.Fatalf("%q was opened", rel)
		}
		if !errors.Is(err, ErrOutside) {
			t.Fatalf("%q: want ErrOutside, got %v", rel, err)
		}
	}
}

func TestMissingFileIsNotReportedAsOutside(t *testing.T) {
	root := layout(t)
	_, err := Open(root, "holiday/missing.jpg")
	if err == nil || errors.Is(err, ErrOutside) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCheckListableSaysWhetherAFolderCanBeListed(t *testing.T) {
	tmp := t.TempDir()
	if err := CheckListable(tmp); err != nil {
		t.Fatalf("an empty folder is fine: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "a.jpg"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CheckListable(tmp); err != nil {
		t.Fatalf("a folder with files is fine: %v", err)
	}
	if err := CheckListable(filepath.Join(tmp, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a folder that is not there: %v", err)
	}
}

func TestCheckListableSeesAFolderThatMayNotBeRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file permissions do not stop this user")
	}
	dir := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.jpg"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if err := CheckListable(dir); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("a folder that may not be read must be an error, not an empty folder: %v", err)
	}
}

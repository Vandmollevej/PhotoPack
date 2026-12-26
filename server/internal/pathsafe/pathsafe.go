// Package pathsafe opens files inside an attached folder without ever leaving it.
package pathsafe

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrOutside is returned for any path that would leave the attached folder.
var ErrOutside = errors.New("path is outside the attached folder")

// CheckListable returns an error when the folder cannot be listed, for example because the user that the program runs
// as may not read it. A folder like that would otherwise look empty. It asks for one name only, so a big folder costs
// nothing, and an empty folder is fine.
func CheckListable(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// Open opens rel (a relative, slash-separated path) inside rootDir for reading.
//
// It refuses absolute paths, ".." segments and NUL bytes, and it refuses symlinks that point outside rootDir,
// because the lookup goes through os.Root, which never resolves a path outside the root.
func Open(rootDir, rel string) (*os.File, error) {
	if !fs.ValidPath(rel) || rel == "." || strings.ContainsRune(rel, 0) {
		return nil, ErrOutside
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		if strings.Contains(err.Error(), "escapes") {
			return nil, ErrOutside
		}
		return nil, err
	}
	return f, nil
}

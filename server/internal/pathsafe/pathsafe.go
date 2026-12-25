// Package pathsafe opens files inside an attached folder without ever leaving it.
package pathsafe

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrOutside is returned for any path that would leave the attached folder.
var ErrOutside = errors.New("path is outside the attached folder")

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

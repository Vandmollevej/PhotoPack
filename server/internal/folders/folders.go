// Package folders decides which folders on the NAS may be attached to PhotoPack, and lists the folders one can
// choose from. Only an administrator ever gets here, but the rules are strict all the same.
package folders

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Vandmollevej/PhotoPack/server/internal/pathsafe"
)

var (
	// ErrNotFound means there is no such folder.
	ErrNotFound = errors.New("no such folder")
	// ErrNotAllowed means the folder exists, but may not be attached or listed.
	ErrNotAllowed = errors.New("this folder may not be attached")
	// ErrUnreadable means the folder exists and may be attached, but the user that PhotoPack runs as is not allowed to
	// read it. On a Synology that is the package user PhotoPack, which needs read access to the shared folder.
	ErrUnreadable = errors.New("PhotoPack may not read this folder")
)

// maxEntries keeps one answer from growing without limit in a folder with a huge number of sub-folders.
const maxEntries = 2000

// contains reports whether inner is outer itself or lies inside it.
func contains(outer, inner string) bool {
	rel, err := filepath.Rel(outer, inner)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// insideRoots returns the path of dir below the allowed root that holds it ("." for the root itself).
// Roots and dir must already have their symbolic links resolved.
func insideRoots(dir string, roots []string) (string, bool) {
	for _, root := range roots {
		real, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue // this root does not exist on this NAS
		}
		if contains(real, dir) {
			rel, _ := filepath.Rel(real, dir)
			return rel, true
		}
	}
	return "", false
}

// system is true for the folders Synology and PhotoPack keep for themselves (@eaDir, @appstore, #recycle, ...).
func system(name string) bool {
	return strings.HasPrefix(name, "@") || strings.HasPrefix(name, "#")
}

func realDir(dir string) (string, error) {
	if dir == "" || strings.ContainsRune(dir, 0) || !filepath.IsAbs(dir) {
		return "", ErrNotAllowed
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(dir))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", ErrNotFound
		}
		return "", err
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", ErrNotAllowed
	}
	return real, nil
}

// Resolve checks that dir may be attached and returns its real path, with every symbolic link resolved. The
// folder must lie inside one of the allowed roots but not be one (a whole volume is never attached), and no
// part of its path may be a system folder. A folder that holds, or lies inside, one of the forbidden places
// (the package's own data folder, for example) is refused.
func Resolve(dir string, roots []string, forbidden ...string) (string, error) {
	real, err := realDir(dir)
	if err != nil {
		return "", err
	}
	rel, ok := insideRoots(real, roots)
	if !ok || rel == "." {
		return "", ErrNotAllowed
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if system(part) {
			return "", ErrNotAllowed
		}
	}
	for _, place := range forbidden {
		if place == "" {
			continue
		}
		if p, err := filepath.EvalSymlinks(place); err == nil && (contains(real, p) || contains(p, real)) {
			return "", ErrNotAllowed
		}
	}
	// A folder that PhotoPack may not read would be attached and then look empty, so it is said now.
	if err := pathsafe.CheckListable(real); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return "", ErrUnreadable
		}
		return "", err
	}
	return real, nil
}

// Browse lists the folders one can choose from. An empty dir lists the allowed roots that exist on this NAS.
// Otherwise it lists the sub-folders of dir, which must be an allowed root or lie inside one. It returns the
// real path of dir and the names of the folders in it, without hidden and system folders and without links.
func Browse(dir string, roots []string) (string, []string, error) {
	if dir == "" {
		var found []string
		for _, root := range roots {
			if real, err := filepath.EvalSymlinks(root); err == nil {
				found = append(found, real)
			}
		}
		sort.Strings(found)
		return "", found, nil
	}
	real, err := realDir(dir)
	if err != nil {
		return "", nil, err
	}
	if _, ok := insideRoots(real, roots); !ok {
		return "", nil, ErrNotAllowed
	}
	entries, err := os.ReadDir(real)
	if errors.Is(err, fs.ErrPermission) {
		return "", nil, ErrUnreadable
	}
	if err != nil {
		return "", nil, err
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") || system(name) { // IsDir is false for a link to a folder
			continue
		}
		names = append(names, name)
		if len(names) >= maxEntries {
			break
		}
	}
	sort.Strings(names)
	return real, names, nil
}

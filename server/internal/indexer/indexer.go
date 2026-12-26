// Package indexer reads an attached folder, only for reading, and builds the list of its photos.
package indexer

import (
	"context"
	"crypto/sha1" // only to make a stable id from folder and path, not for security
	"encoding/hex"
	"errors"
	"image"
	_ "image/gif"  // register the decoders that image.DecodeConfig needs
	_ "image/jpeg" // register the decoders that image.DecodeConfig needs
	_ "image/png"  // register the decoders that image.DecodeConfig needs
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/exif"
	"github.com/Vandmollevej/PhotoPack/server/internal/media"
	"github.com/Vandmollevej/PhotoPack/server/internal/pathsafe"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// Version changes whenever the scanner starts to read more, or something different, from the files. An index
// that was made with another version is read again in full, instead of trusting what it holds.
const Version = 1

// Scan walks root and returns the photos in it, grouped so a Live Photo is one item.
// Hidden folders and Synology's system folders (@eaDir, #recycle and so on) are skipped, and symlinks are
// neither followed nor indexed, so the scan can never leave the folder.
func Scan(folderID, root string) ([]store.Photo, error) {
	return ScanWith(context.Background(), folderID, root, nil)
}

// ScanWith is Scan that can be stopped, and that does not read a file again when it has not changed: known holds
// what an earlier scan found, by relative path, and an item with the same size and modification time (and the
// same kind) keeps its date and size from there.
//
// It returns an error when the folder itself cannot be read. An empty folder is not an error.
func ScanWith(ctx context.Context, folderID, root string, known map[string]store.Photo) ([]store.Photo, error) {
	r, err := ScanReport(ctx, folderID, root, known)
	if err != nil {
		return nil, err
	}
	return r.Items, nil
}

// Report is what a scan found, and how much work it took.
type Report struct {
	Items      []store.Photo
	Read       int // new or changed items, which were read from the file
	Reused     int // unchanged items, which were not read again: they keep what the earlier scan found
	Unreadable int // sub-folders that could not be read, so what is in them is missing from Items
}

// ScanReport is ScanWith that also says how much it had to read. A folder that the program may not list is an error,
// and not an empty folder: on a Synology that means the package user has no read access to the shared folder.
func ScanReport(ctx context.Context, folderID, root string, known map[string]store.Photo) (Report, error) {
	if info, err := os.Stat(root); err != nil {
		return Report{}, err
	} else if !info.IsDir() {
		return Report{}, errors.New("not a folder: " + root)
	}
	if err := pathsafe.CheckListable(root); err != nil {
		return Report{}, err
	}
	var report Report
	var paths []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if err != nil { // something unreadable: skip it and carry on
			if d != nil && d.IsDir() {
				report.Unreadable++
				return fs.SkipDir
			}
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != root && skipDir(name) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(name, ".") { // also skips symlinks
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		paths = append(paths, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return Report{}, err
	}

	items := media.Group(paths)
	out := make([]store.Photo, 0, len(items))
	for i, it := range items {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return Report{}, err
			}
		}
		p := store.Photo{ID: id(folderID, primary(it)), FolderID: folderID, RelPath: primary(it)}
		switch {
		case it.Kind == media.Video:
			p.Media = "video"
		case it.Live:
			p.Media = "live"
			p.VideoPath = it.Video
		default:
			p.Media = "photo"
		}
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(p.RelPath)))
		if err != nil {
			continue
		}
		p.Size = info.Size()
		p.ModTime = info.ModTime().UTC().Truncate(time.Second) // the index keeps whole seconds
		p.TakenAt = p.ModTime
		if k, ok := known[p.RelPath]; ok && k.Size == p.Size && k.ModTime.Equal(p.ModTime) && k.Media == p.Media && k.VideoPath == p.VideoPath {
			p.TakenAt, p.Width, p.Height = k.TakenAt, k.Width, k.Height
			report.Reused++
		} else {
			report.Read++
			if p.Media != "video" {
				readPhotoDetails(root, &p)
			}
		}
		out = append(out, p)
	}
	report.Items = out
	return report, nil
}

func primary(it media.Item) string {
	if it.Still != "" {
		return it.Still
	}
	return it.Video
}

func id(folderID, rel string) string {
	sum := sha1.Sum([]byte(folderID + "\x00" + rel))
	return hex.EncodeToString(sum[:16])
}

func skipDir(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "@") || strings.HasPrefix(name, "#")
}

// readPhotoDetails fills in the size of the picture and the moment it was taken, when the file tells.
func readPhotoDetails(root string, p *store.Photo) {
	f, err := pathsafe.Open(root, p.RelPath)
	if err != nil {
		return
	}
	defer f.Close()
	if cfg, _, err := image.DecodeConfig(f); err == nil {
		p.Width, p.Height = cfg.Width, cfg.Height
	}
	ext := strings.ToLower(path.Ext(p.RelPath))
	if ext == ".jpg" || ext == ".jpeg" {
		if info, err := f.Stat(); err == nil {
			if x, ok := exif.Read(f, info.Size()); ok {
				if !x.TakenAt.IsZero() {
					p.TakenAt = x.TakenAt
				}
				// A picture that is stored on its side is shown upright, so its width and height swap.
				if x.Orientation >= 5 {
					p.Width, p.Height = p.Height, p.Width
				}
			}
		}
	}
}

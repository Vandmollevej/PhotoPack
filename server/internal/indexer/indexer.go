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
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/exif"
	"github.com/Vandmollevej/PhotoPack/server/internal/media"
	"github.com/Vandmollevej/PhotoPack/server/internal/pathsafe"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// Version changes whenever the scanner starts to read more, or something different, from the files. An index
// that was made with another version is read again in full, instead of trusting what it holds.
//
//	1  the date and the orientation of JPEG files
//	2  the position (GPS) of JPEG, HEIC and TIFF files, and the date and orientation of HEIC and TIFF files too
const Version = 2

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

// ScanReport is ScanWith that also says how much it had to read, and that returns the items sorted by path. A folder
// that the program may not list is an error, and not an empty folder: on a Synology that means the package user has
// no read access to the shared folder.
func ScanReport(ctx context.Context, folderID, root string, known map[string]store.Photo) (Report, error) {
	var items []store.Photo
	found, err := ScanStream(ctx, folderID, root, known, Options{All: true}, func(batch []store.Photo, _ Progress) error {
		items = append(items, batch...)
		return nil
	})
	if err != nil {
		return Report{}, err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].RelPath < items[j].RelPath })
	return Report{Items: items, Read: found.Read, Reused: found.Reused, Unreadable: found.Unreadable}, nil
}

// Options tune how a streaming scan hands over what it finds.
type Options struct {
	BatchSize int           // how many items to hand over at a time (default 100)
	Every     time.Duration // and how long to wait at most before handing over, or saying how far it has come (default 2 seconds)
	All       bool          // hand over the unchanged items too, and not only the new and changed ones
}

// Progress is how far a scan has come.
type Progress struct {
	Items      int // items found so far
	Read       int // of those, new or changed ones, which were read from the file
	Reused     int // and unchanged ones, which were not read again
	Unreadable int // sub-folders that could not be read
}

// Found is what a finished streaming scan leaves behind.
type Found struct {
	Progress                     // the totals
	IDs      map[string]struct{} // the id of every item that is on disk, changed or not
}

// ScanStream reads root one folder at a time, its own files first and then its sub-folders in name order, and hands
// over what it finds a little at a time: the new and changed items (all items with Options.All), together with how far
// it has come. The caller can save each batch at once, and so list photos while a big folder is still being read. A
// batch can be empty: that only says how far the scan has come.
//
// It does not read a file again when it has not changed (see ScanWith), and it never leaves root: hidden folders and
// Synology's system folders are skipped, and links are neither followed nor indexed. It returns an error when the folder
// itself cannot be read, when emit returns an error, or when ctx ends. An empty folder is not an error.
func ScanStream(ctx context.Context, folderID, root string, known map[string]store.Photo, opt Options, emit func(batch []store.Photo, p Progress) error) (Found, error) {
	if info, err := os.Stat(root); err != nil {
		return Found{}, err
	} else if !info.IsDir() {
		return Found{}, errors.New("not a folder: " + root)
	}
	if err := pathsafe.CheckListable(root); err != nil {
		return Found{}, err
	}
	if opt.BatchSize <= 0 {
		opt.BatchSize = 100
	}
	if opt.Every <= 0 {
		opt.Every = 2 * time.Second
	}
	s := &streamer{ctx: ctx, folderID: folderID, root: root, known: known, opt: opt, emit: emit, ids: map[string]struct{}{}, last: time.Now()}
	if err := s.walk(""); err != nil {
		return Found{}, err
	}
	if err := s.flush(); err != nil {
		return Found{}, err
	}
	return Found{Progress: s.p, IDs: s.ids}, nil
}

type streamer struct {
	ctx      context.Context
	folderID string
	root     string
	known    map[string]store.Photo
	opt      Options
	emit     func([]store.Photo, Progress) error
	p        Progress
	ids      map[string]struct{}
	batch    []store.Photo
	last     time.Time // when something was last handed over
	n        int       // items looked at, so the context is looked at now and then
}

// walk reads the folder rel (slash-separated, "" for the root): its own files first, then each sub-folder.
func (s *streamer) walk(rel string) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(filepath.Join(s.root, filepath.FromSlash(rel)))
	if err != nil {
		if rel == "" {
			return err
		}
		s.p.Unreadable++ // something unreadable: skip it and carry on
		return nil
	}
	var files, dirs []string
	for _, e := range entries { // sorted by name
		name := e.Name()
		switch {
		case e.IsDir():
			if !skipDir(name) {
				dirs = append(dirs, path.Join(rel, name))
			}
		case e.Type().IsRegular() && !strings.HasPrefix(name, "."): // a link is not a regular file, so it is skipped
			files = append(files, path.Join(rel, name))
		}
	}
	if err := s.items(media.Group(files)); err != nil {
		return err
	}
	for _, d := range dirs {
		if err := s.walk(d); err != nil {
			return err
		}
	}
	return nil
}

func (s *streamer) items(items []media.Item) error {
	for _, it := range items {
		s.n++
		if s.n%256 == 0 {
			if err := s.ctx.Err(); err != nil {
				return err
			}
		}
		p := store.Photo{ID: id(s.folderID, primary(it)), FolderID: s.folderID, RelPath: primary(it)}
		switch {
		case it.Kind == media.Video:
			p.Media = "video"
		case it.Live:
			p.Media = "live"
			p.VideoPath = it.Video
		default:
			p.Media = "photo"
		}
		info, err := os.Lstat(filepath.Join(s.root, filepath.FromSlash(p.RelPath)))
		if err != nil {
			continue
		}
		p.Size = info.Size()
		p.ModTime = info.ModTime().UTC().Truncate(time.Second) // the index keeps whole seconds
		p.TakenAt = p.ModTime
		s.ids[p.ID] = struct{}{}
		s.p.Items++
		if k, ok := s.known[p.RelPath]; ok && k.Size == p.Size && k.ModTime.Equal(p.ModTime) && k.Media == p.Media && k.VideoPath == p.VideoPath {
			p.TakenAt, p.Width, p.Height = k.TakenAt, k.Width, k.Height
			s.p.Reused++
			if s.opt.All {
				s.batch = append(s.batch, p)
			}
		} else {
			s.p.Read++
			if p.Media != "video" {
				readPhotoDetails(s.root, &p)
			}
			s.batch = append(s.batch, p)
		}
		if len(s.batch) >= s.opt.BatchSize || time.Since(s.last) >= s.opt.Every {
			if err := s.flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

// flush hands over what is waiting, and how far the scan has come.
func (s *streamer) flush() error {
	batch := s.batch
	s.batch = nil
	s.last = time.Now()
	return s.emit(batch, s.p)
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

// exifExt are the kinds of file whose EXIF data is read (see package exif).
var exifExt = map[string]bool{
	".jpg": true, ".jpeg": true, ".heic": true, ".heif": true, ".tif": true, ".tiff": true, ".dng": true,
}

// readPhotoDetails fills in the size of the picture, the moment it was taken and where, when the file tells.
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
	if exifExt[ext] {
		if info, err := f.Stat(); err == nil {
			if x, ok := exif.Read(f, info.Size()); ok {
				if !x.TakenAt.IsZero() {
					p.TakenAt = x.TakenAt
				}
				if x.HasPosition {
					p.HasPosition, p.Latitude, p.Longitude = true, x.Latitude, x.Longitude
				}
				// A picture that is stored on its side is shown upright, so its width and height swap.
				if x.Orientation >= 5 {
					p.Width, p.Height = p.Height, p.Width
				}
			}
		}
	}
}

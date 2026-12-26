// Package filewrite writes a position into a photo file of an attached folder. It is the only part of PhotoPack that ever
// changes a file there, and it does as little as it can: it changes the EXIF segment of a JPEG file, and nothing else of it.
//
// The file is never changed in place. A new file is made next to it with the new content, read back and compared, and only
// then put in the place of the old one, with the same modification time and permissions, so that a failure at any moment
// leaves the old file as it was. The way to the file goes through os.Root, so that no link can take a write out of the
// attached folder. The new file belongs to the user that PhotoPack runs as, and its access rights are those that DSM gives a
// new file in the folder.
package filewrite

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/exif"
)

// The reasons a file is not written. Each is one plain sentence for whoever reads the answer of the server.
var (
	// ErrNotSupported is returned for a file that is not a JPEG file: HEIC, TIFF, PNG and the others are not written.
	ErrNotSupported = errors.New("only JPEG files can be written")
	// ErrNoAccess is returned when PhotoPack may not write in the folder of the file (DSM decides that).
	ErrNoAccess = errors.New("PhotoPack has no write access to this folder")
	// ErrTooBig is returned for a file of more than 64 megabytes.
	ErrTooBig = errors.New("the file is too big")
	// ErrChanged is returned when the file changed while it was being written, or has changed since it was written.
	ErrChanged = errors.New("the file changed")
	// ErrFailed is returned when what was written could not be checked.
	ErrFailed = errors.New("the file could not be written")
)

const maxFile = 64 << 20

// Backup is what is needed to take a write back: the EXIF segment that the file had.
type Backup struct {
	Segment exif.Segment
}

// afterCheck is called once the new file is written and checked and the old one has not been touched. A test uses it to change
// the old file at that moment.
var afterCheck func()

func openRoot(dir string) (*os.Root, error) { return os.OpenRoot(dir) }

// SetPosition writes the position (in degrees: north and east are positive) into the EXIF data of the JPEG file rel (a
// relative, slash-separated path) inside dir. It returns what the file had, so that [Restore] can take the change back.
func SetPosition(dir, rel string, lat, lon float64) (Backup, error) {
	var back Backup
	err := rewrite(dir, rel, func(old []byte) ([]byte, error) {
		out, before, err := exif.SetPosition(old, lat, lon)
		if errors.Is(err, exif.ErrNotJPEG) {
			return nil, ErrNotSupported
		}
		back = Backup{Segment: before}
		return out, err
	})
	return back, err
}

// Restore gives the file back what [SetPosition] found in it. The file must still have the position that was written; if it
// has been changed by somebody else since, nothing is done and ErrChanged is returned.
func Restore(dir, rel string, back Backup, lat, lon float64) error {
	return rewrite(dir, rel, func(old []byte) ([]byte, error) {
		out, err := exif.RestoreSegment(old, back.Segment, lat, lon)
		if errors.Is(err, exif.ErrNotChanged) {
			return nil, ErrChanged
		}
		if errors.Is(err, exif.ErrNotJPEG) {
			return nil, ErrNotSupported
		}
		return out, err
	})
}

func rewrite(dir, rel string, change func(old []byte) ([]byte, error)) (err error) {
	if !fs.ValidPath(rel) || rel == "." || strings.ContainsRune(rel, 0) {
		return errors.New("path is outside the attached folder")
	}
	ext := strings.ToLower(path.Ext(rel))
	if ext != ".jpg" && ext != ".jpeg" {
		return ErrNotSupported
	}
	root, err := openRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	name := filepath.FromSlash(rel)

	f, err := root.Open(name)
	if err != nil {
		return mapAccess(err)
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return ErrNotSupported
	}
	if info.Size() > maxFile {
		f.Close()
		return ErrTooBig
	}
	old, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	f.Close()
	if err != nil {
		return err
	}
	if int64(len(old)) != info.Size() {
		return ErrChanged
	}

	fresh, err := change(old)
	if err != nil {
		return err
	}

	// The new file is made next to the old one: a name that starts with a dot is not a photo, and the scanner does not look at it.
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(name), ".photopack-"+hex.EncodeToString(suffix[:])+".tmp")
	tf, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return mapAccess(err)
	}
	defer func() {
		if err != nil {
			root.Remove(tmp)
		}
	}()
	if _, err = tf.Write(fresh); err != nil {
		tf.Close()
		return mapAccess(err)
	}
	if err = tf.Sync(); err != nil {
		tf.Close()
		return mapAccess(err)
	}
	if err = tf.Close(); err != nil {
		return mapAccess(err)
	}

	// What is on the disk must be what was meant.
	check, err := root.Open(tmp)
	if err != nil {
		return err
	}
	onDisk, err := io.ReadAll(io.LimitReader(check, maxFile+1))
	check.Close()
	if err != nil {
		return err
	}
	if !bytes.Equal(onDisk, fresh) {
		return ErrFailed
	}

	if afterCheck != nil {
		afterCheck()
	}
	// The old file must be the one that was read.
	now, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if now.Size() != info.Size() || !now.ModTime().Equal(info.ModTime()) {
		return ErrChanged
	}
	_ = root.Chmod(tmp, info.Mode().Perm()) // the same permissions, whatever the umask of the program is
	if err = root.Chtimes(tmp, time.Now(), info.ModTime()); err != nil {
		return mapAccess(err)
	}
	if err = root.Rename(tmp, name); err != nil {
		return mapAccess(err)
	}
	return nil
}

// mapAccess turns a refusal of the file system into ErrNoAccess.
func mapAccess(err error) error {
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, os.ErrPermission) {
		return ErrNoAccess
	}
	var pe *fs.PathError
	if errors.As(err, &pe) && strings.Contains(strings.ToLower(pe.Err.Error()), "read-only") {
		return ErrNoAccess
	}
	return err
}

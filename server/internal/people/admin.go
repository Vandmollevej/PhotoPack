package people

import (
	"context"
	"os"
)

// The settings that an administrator makes (stored in the database of faces).
const (
	keyEnabled = "enabled"
	keyPaused  = "paused"
)

// SetCropDir tells the service where the small pictures of faces are kept, so they are removed with their faces.
func (s *Service) SetCropDir(dir string) { s.cropDir = dir }

// CropDir is where the small pictures of faces are kept ("" when they are not).
func (s *Service) CropDir() string { return s.cropDir }

// removeCrops deletes the small pictures of faces that are gone. It is best effort: a picture that stays is only wasted room.
func (s *Service) removeCrops(faceIDs ...string) {
	if s.cropDir == "" {
		return
	}
	for _, id := range faceIDs {
		_ = os.Remove(CropPath(s.cropDir, id))
	}
}

// Enabled tells whether an administrator has switched face recognition on. It is off until then, because faces are
// biometric data.
func (s *Service) Enabled(ctx context.Context) (bool, error) {
	v, err := s.db.Setting(ctx, keyEnabled)
	return v == "1", err
}

// SetEnabled switches face recognition on or off. Switching it off keeps what was found (use Wipe to remove it).
func (s *Service) SetEnabled(ctx context.Context, on bool) error {
	return s.db.SetSetting(ctx, keyEnabled, boolText(on))
}

// Paused tells whether the reading of photos is paused.
func (s *Service) Paused(ctx context.Context) (bool, error) {
	v, err := s.db.Setting(ctx, keyPaused)
	return v == "1", err
}

// SetPaused pauses or resumes the reading of photos.
func (s *Service) SetPaused(ctx context.Context, paused bool) error {
	return s.db.SetSetting(ctx, keyPaused, boolText(paused))
}

func boolText(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// FolderModes returns the mode of every folder that is on, by folder id.
func (s *Service) FolderModes(ctx context.Context) (map[string]string, error) {
	return s.db.FolderModes(ctx)
}

// SetFolderMode sets the mode of a folder (ModeGlobal, ModeFolder, or "" for off). Whatever was found in the folder is
// removed, and found again under the new mode.
func (s *Service) SetFolderMode(ctx context.Context, folderID, mode string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.db.QueryContext(ctx, `SELECT id FROM faces WHERE folder_id = ?`, folderID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if err := s.db.SetFolderMode(ctx, folderID, mode); err != nil {
		return err
	}
	s.ix.built = false
	s.removeCrops(ids...)
	return nil
}

// Wipe removes everything that was found: faces, people, names, answers and the small pictures. The settings stay.
func (s *Service) Wipe(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{`DELETE FROM rejections`, `DELETE FROM faces`, `DELETE FROM people`, `DELETE FROM analyzed`, `DELETE FROM decisions`} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.ix = newIndex()
	s.dirty = map[string]bool{}
	if s.cropDir != "" {
		_ = os.RemoveAll(s.cropDir)
	}
	return nil
}

type analyzedRow struct {
	size, mtime int64
	model       int
}

// analyzedPhotos says which photos of a folder were read, and how.
func (s *Service) analyzedPhotos(ctx context.Context, folderID string) (map[string]analyzedRow, error) {
	rows, err := s.db.db.QueryContext(ctx, `SELECT photo_id, size, mtime, model_version FROM analyzed WHERE folder_id = ?`, folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]analyzedRow{}
	for rows.Next() {
		var id string
		var r analyzedRow
		if err := rows.Scan(&id, &r.size, &r.mtime, &r.model); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}

// Counts says how many faces, photos with faces and people the user can see.
func (s *Service) Counts(ctx context.Context, readable []string) (faces, photos, persons int, err error) {
	if len(readable) == 0 {
		return 0, 0, 0, nil
	}
	in, args := inList(readable)
	err = s.db.db.QueryRowContext(ctx,
		`SELECT COUNT(*), COUNT(DISTINCT photo_id), COUNT(DISTINCT person_id) FROM faces WHERE folder_id IN `+in+` AND state != '`+StateIgnored+`'`, args...).
		Scan(&faces, &photos, &persons)
	return faces, photos, persons, err
}

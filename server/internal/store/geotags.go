package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// What can be done to the place of a photo.
const (
	// PlaceSet gives the photos a country and, if wanted, a place in it and a position.
	PlaceSet = "set"
	// PlaceClear says that the photos have no place, whatever their files say.
	PlaceClear = "clear"
	// PlaceReset takes back what was given: the photos are where their files say.
	PlaceReset = "reset"
)

// ErrAlreadyUndone is returned when a change of places has been undone before.
var ErrAlreadyUndone = errors.New("already undone")

// PlaceEdit is a change of the place of photos, as one batch.
type PlaceEdit struct {
	UserID  string
	Action  string // PlaceSet, PlaceClear or PlaceReset
	Country string // for PlaceSet: ISO 3166-1 alpha-2, in upper case
	Place   string // for PlaceSet: the name of a place in the country, or ""
	// Latitude and Longitude, for PlaceSet, are where the place is, in degrees: the photos are then at that position (and it
	// may be written into their files). Both or neither.
	Latitude, Longitude *float64
	PhotoID             []string
}

func nullableFloat(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

const upsertOverride = `
INSERT INTO geotag_override(photo_id, kind, country, place, lat, lon, batch_id, user_id, set_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(photo_id) DO UPDATE SET kind = excluded.kind, country = excluded.country, place = excluded.place,
  lat = excluded.lat, lon = excluded.lon, batch_id = excluded.batch_id, user_id = excluded.user_id, set_at = excluded.set_at`

// EditPlaces changes the place of photos and notes what each had before, in one transaction, and returns the number of
// the batch. The caller has checked that the user may change them. Nothing is written to the files of the photos.
func (s *Store) EditPlaces(ctx context.Context, e PlaceEdit) (string, error) {
	if e.Action != PlaceSet && e.Action != PlaceClear && e.Action != PlaceReset {
		return "", errors.New("unknown change of places")
	}
	if (e.Latitude == nil) != (e.Longitude == nil) || (e.Latitude != nil && e.Action != PlaceSet) {
		return "", errors.New("a position is for a place that is given, and needs a latitude and a longitude")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	batch := NewID()
	if _, err := tx.ExecContext(ctx, `INSERT INTO geotag_batch(id, user_id, at, action, country, place) VALUES(?, ?, ?, ?, ?, ?)`,
		batch, e.UserID, time.Now().Unix(), e.Action, nullable(e.Country), nullable(e.Place)); err != nil {
		return "", err
	}
	note, err := tx.PrepareContext(ctx, `
INSERT INTO geotag_batch_item(batch_id, photo_id, before_kind, before_country, before_place, before_batch_id, before_lat, before_lon)
SELECT ?, ?, kind, country, place, batch_id, lat, lon FROM geotag_override WHERE photo_id = ?
UNION ALL SELECT ?, ?, NULL, NULL, NULL, NULL, NULL, NULL WHERE NOT EXISTS (SELECT 1 FROM geotag_override WHERE photo_id = ?)`)
	if err != nil {
		return "", err
	}
	defer note.Close()
	var apply *sql.Stmt
	if e.Action == PlaceReset {
		apply, err = tx.PrepareContext(ctx, `DELETE FROM geotag_override WHERE photo_id = ?`)
	} else {
		apply, err = tx.PrepareContext(ctx, upsertOverride)
	}
	if err != nil {
		return "", err
	}
	defer apply.Close()

	now := time.Now().Unix()
	for _, id := range e.PhotoID {
		if _, err := note.ExecContext(ctx, batch, id, id, batch, id, id); err != nil {
			return "", err
		}
		switch e.Action {
		case PlaceReset:
			_, err = apply.ExecContext(ctx, id)
		case PlaceClear:
			_, err = apply.ExecContext(ctx, id, "none", nil, nil, nil, nil, batch, e.UserID, now)
		default:
			_, err = apply.ExecContext(ctx, id, "set", nullable(e.Country), nullable(e.Place),
				nullableFloat(e.Latitude), nullableFloat(e.Longitude), batch, e.UserID, now)
		}
		if err != nil {
			return "", err
		}
	}
	return batch, tx.Commit()
}

// UndoPlaces takes back a change of places: every photo that still has the place that the change gave it gets back what it
// had before. A photo that was changed again since is left as it is. Only the user who made the change can undo it, and
// only once. allowed, if it is not nil, holds the photos that the user may still change the place of (see PlaceBatchPhotos).
// It returns the photos that got their place back, and how many were left as they were.
func (s *Store) UndoPlaces(ctx context.Context, userID, batch string, allowed map[string]bool) (restored []string, skipped int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()

	var owner, action string
	var undone int
	err = tx.QueryRowContext(ctx, `SELECT user_id, undone, action FROM geotag_batch WHERE id = ?`, batch).Scan(&owner, &undone, &action)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != userID) {
		return nil, 0, ErrNotFound // somebody else's change does not exist for this user
	}
	if err != nil {
		return nil, 0, err
	}
	if undone != 0 {
		return nil, 0, ErrAlreadyUndone
	}

	type item struct {
		photo, kind, country, place, batch sql.NullString
		lat, lon                           sql.NullFloat64
	}
	rows, err := tx.QueryContext(ctx, `
SELECT photo_id, before_kind, before_country, before_place, before_batch_id, before_lat, before_lon
FROM geotag_batch_item WHERE batch_id = ?`, batch)
	if err != nil {
		return nil, 0, err
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.photo, &it.kind, &it.country, &it.place, &it.batch, &it.lat, &it.lon); err != nil {
			rows.Close()
			return nil, 0, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, err
	}
	rows.Close()

	now := time.Now().Unix()
	for _, it := range items {
		var current sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT batch_id FROM geotag_override WHERE photo_id = ?`, it.photo.String).Scan(&current)
		hasOverride := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, 0, err
		}
		// The photo is only given back what it had if it still has what this change gave it. A reset leaves no override,
		// so a photo that has none is still as this change left it.
		stillAsLeft := (hasOverride && current.String == batch) || (!hasOverride && action == PlaceReset)
		if !stillAsLeft || (allowed != nil && !allowed[it.photo.String]) {
			skipped++
			continue
		}
		if !it.kind.Valid { // there was nothing before
			_, err = tx.ExecContext(ctx, `DELETE FROM geotag_override WHERE photo_id = ?`, it.photo.String)
		} else {
			var lat, lon any
			if it.lat.Valid && it.lon.Valid {
				lat, lon = it.lat.Float64, it.lon.Float64
			}
			_, err = tx.ExecContext(ctx, upsertOverride,
				it.photo.String, it.kind.String, nullable(it.country.String), nullable(it.place.String), lat, lon,
				it.batch.String, userID, now)
		}
		if err != nil {
			return nil, 0, err
		}
		restored = append(restored, it.photo.String)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE geotag_batch SET undone = 1 WHERE id = ?`, batch); err != nil {
		return nil, 0, err
	}
	return restored, skipped, tx.Commit()
}

// PlaceBatchPhotos returns the photos of a change of places, so that the caller can check which of them the user may still
// change before undoing it. It is ErrNotFound for a change that does not exist or that another user made.
func (s *Store) PlaceBatchPhotos(ctx context.Context, userID, batch string) ([]string, error) {
	var owner string
	err := s.db.QueryRowContext(ctx, `SELECT user_id FROM geotag_batch WHERE id = ?`, batch).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != userID) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT photo_id FROM geotag_batch_item WHERE batch_id = ?`, batch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// FileBackup is what a photo file had before a position was written into it: the EXIF segment (see package exif), and the
// position that was written, so that the file can be given back what it had if it still has that position.
type FileBackup struct {
	PhotoID             string
	HadExif             bool
	Segment             []byte
	Latitude, Longitude float64
}

// SaveFileBackup notes what a photo file had before a position was written into it, in the change with the given number.
func (s *Store) SaveFileBackup(ctx context.Context, batch string, b FileBackup) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO geotag_file_backup(batch_id, photo_id, had_exif, segment, lat, lon) VALUES(?, ?, ?, ?, ?, ?)
ON CONFLICT(batch_id, photo_id) DO UPDATE SET had_exif = excluded.had_exif, segment = excluded.segment, lat = excluded.lat, lon = excluded.lon`,
		batch, b.PhotoID, b.HadExif, b.Segment, b.Latitude, b.Longitude)
	return err
}

// FileBackups returns what the files of a change had before, by photo.
func (s *Store) FileBackups(ctx context.Context, batch string) (map[string]FileBackup, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT photo_id, had_exif, segment, lat, lon FROM geotag_file_backup WHERE batch_id = ?`, batch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]FileBackup{}
	for rows.Next() {
		var b FileBackup
		if err := rows.Scan(&b.PhotoID, &b.HadExif, &b.Segment, &b.Latitude, &b.Longitude); err != nil {
			return nil, err
		}
		out[b.PhotoID] = b
	}
	return out, rows.Err()
}

// DeleteFileBackup forgets what a file had, when the file has been given it back.
func (s *Store) DeleteFileBackup(ctx context.Context, batch, photoID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM geotag_file_backup WHERE batch_id = ? AND photo_id = ?`, batch, photoID)
	return err
}

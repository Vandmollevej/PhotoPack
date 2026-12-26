package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// What can be done to the place of a photo.
const (
	// PlaceSet gives the photos a country and, if wanted, a place in it.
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
	PhotoID []string
}

// EditPlaces changes the place of photos and notes what each had before, in one transaction, and returns the number of
// the batch. The caller has checked that the user may change them. Nothing is written to the files of the photos.
func (s *Store) EditPlaces(ctx context.Context, e PlaceEdit) (string, error) {
	if e.Action != PlaceSet && e.Action != PlaceClear && e.Action != PlaceReset {
		return "", errors.New("unknown change of places")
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
INSERT INTO geotag_batch_item(batch_id, photo_id, before_kind, before_country, before_place, before_batch_id)
SELECT ?, ?, kind, country, place, batch_id FROM geotag_override WHERE photo_id = ?
UNION ALL SELECT ?, ?, NULL, NULL, NULL, NULL WHERE NOT EXISTS (SELECT 1 FROM geotag_override WHERE photo_id = ?)`)
	if err != nil {
		return "", err
	}
	defer note.Close()
	var apply *sql.Stmt
	switch e.Action {
	case PlaceReset:
		apply, err = tx.PrepareContext(ctx, `DELETE FROM geotag_override WHERE photo_id = ?`)
	default:
		apply, err = tx.PrepareContext(ctx, `
INSERT INTO geotag_override(photo_id, kind, country, place, batch_id, user_id, set_at) VALUES(?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(photo_id) DO UPDATE SET kind = excluded.kind, country = excluded.country, place = excluded.place,
  batch_id = excluded.batch_id, user_id = excluded.user_id, set_at = excluded.set_at`)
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
			_, err = apply.ExecContext(ctx, id, "none", nil, nil, batch, e.UserID, now)
		default:
			_, err = apply.ExecContext(ctx, id, "set", nullable(e.Country), nullable(e.Place), batch, e.UserID, now)
		}
		if err != nil {
			return "", err
		}
	}
	return batch, tx.Commit()
}

// UndoPlaces takes back a change of places: every photo that still has the place that the change gave it gets back what it
// had before. A photo that was changed again since is left as it is. Only the user who made the change can undo it, and
// only once. allowed, if it is not nil, holds the photos that the user may still change the place of (see PlaceBatchPhotos). It
// returns how many photos got their place back, and how many were left as they were.
func (s *Store) UndoPlaces(ctx context.Context, userID, batch string, allowed map[string]bool) (restored, skipped int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	var owner, action string
	var undone int
	err = tx.QueryRowContext(ctx, `SELECT user_id, undone, action FROM geotag_batch WHERE id = ?`, batch).Scan(&owner, &undone, &action)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != userID) {
		return 0, 0, ErrNotFound // somebody else's change does not exist for this user
	}
	if err != nil {
		return 0, 0, err
	}
	if undone != 0 {
		return 0, 0, ErrAlreadyUndone
	}

	type item struct {
		photo, kind, country, place, batch sql.NullString
	}
	rows, err := tx.QueryContext(ctx, `
SELECT photo_id, before_kind, before_country, before_place, before_batch_id FROM geotag_batch_item WHERE batch_id = ?`, batch)
	if err != nil {
		return 0, 0, err
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.photo, &it.kind, &it.country, &it.place, &it.batch); err != nil {
			rows.Close()
			return 0, 0, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, 0, err
	}
	rows.Close()

	now := time.Now().Unix()
	for _, it := range items {
		var current sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT batch_id FROM geotag_override WHERE photo_id = ?`, it.photo.String).Scan(&current)
		hasOverride := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, 0, err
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
			_, err = tx.ExecContext(ctx, `
INSERT INTO geotag_override(photo_id, kind, country, place, batch_id, user_id, set_at) VALUES(?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(photo_id) DO UPDATE SET kind = excluded.kind, country = excluded.country, place = excluded.place,
  batch_id = excluded.batch_id, user_id = excluded.user_id, set_at = excluded.set_at`,
				it.photo.String, it.kind.String, nullable(it.country.String), nullable(it.place.String), it.batch.String, userID, now)
		}
		if err != nil {
			return 0, 0, err
		}
		restored++
	}
	if _, err := tx.ExecContext(ctx, `UPDATE geotag_batch SET undone = 1 WHERE id = ?`, batch); err != nil {
		return 0, 0, err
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

package store

import (
	"context"
	"database/sql"
	"strings"
)

// geoSchema holds what is known about where photos were taken. It is kept in a table of its own: the scanner replaces
// the rows of `photos` when it reads a folder, and what the files say about the place is saved after that, only for the
// photos it had to read.
//
// A row exists only for a photo whose file has a position. The columns country and place are what the offline lookup
// made of that position (see package geo); geo_version says which version of the lookup data made them, so that a new
// version can be run over the positions again without reading a single file.
const geoSchema = `
CREATE TABLE IF NOT EXISTS photo_geo(
  photo_id TEXT PRIMARY KEY REFERENCES photos(id) ON DELETE CASCADE,
  lat REAL NOT NULL,
  lon REAL NOT NULL,
  country TEXT,
  place TEXT,
  geo_version INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS photo_geo_country ON photo_geo(country, place);

-- A place that a person gave a photo, in place of what its file says (the file itself is never touched). kind is 'set' (the
-- country and the place of the row) or 'none' (the photo has no place). It has no foreign key to the photos: a photo that is
-- missing from the index for a while (a folder that could not be read) must still have its place when it is back.
CREATE TABLE IF NOT EXISTS geotag_override(
  photo_id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK(kind IN ('set', 'none')),
  country TEXT,
  place TEXT,
  lat REAL,
  lon REAL,
  batch_id TEXT NOT NULL,
  user_id TEXT NOT NULL,
  set_at INTEGER NOT NULL
);
-- Every change of places is a batch, with what each photo had before, so that it can be undone.
CREATE TABLE IF NOT EXISTS geotag_batch(
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  at INTEGER NOT NULL,
  action TEXT NOT NULL,
  country TEXT,
  place TEXT,
  undone INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS geotag_batch_item(
  batch_id TEXT NOT NULL REFERENCES geotag_batch(id) ON DELETE CASCADE,
  photo_id TEXT NOT NULL,
  before_kind TEXT,
  before_country TEXT,
  before_place TEXT,
  before_batch_id TEXT,
  before_lat REAL,
  before_lon REAL,
  PRIMARY KEY(batch_id, photo_id)
);
-- What the file of a photo had before a position was written into it, so that the file can be given back what it had.
CREATE TABLE IF NOT EXISTS geotag_file_backup(
  batch_id TEXT NOT NULL REFERENCES geotag_batch(id) ON DELETE CASCADE,
  photo_id TEXT NOT NULL,
  had_exif INTEGER NOT NULL,
  segment BLOB,
  lat REAL NOT NULL,
  lon REAL NOT NULL,
  PRIMARY KEY(batch_id, photo_id)
);
`

// geoView is made after the tables, and made again each time the index is opened.
const geoView = `
-- photo_place is where each photo is, as PhotoPack says it: what a person gave it, or else what its file says. Everything
-- that lists photos by place reads it, and nothing else, so that what decides the place is in one spot. A photo that was
-- given a place has no position here (the position of the file may be somewhere else). The view is made again each time the
-- index is opened.
DROP VIEW IF EXISTS photo_place;
CREATE VIEW photo_place AS
SELECT o.photo_id AS photo_id,
       CASE o.kind WHEN 'set' THEN o.country END AS country,
       CASE o.kind WHEN 'set' THEN o.place END AS place,
       CASE o.kind WHEN 'set' THEN o.lat END AS lat,
       CASE o.kind WHEN 'set' THEN o.lon END AS lon
FROM geotag_override o
UNION ALL
SELECT g.photo_id, g.country, g.place, g.lat, g.lon
FROM photo_geo g
WHERE NOT EXISTS (SELECT 1 FROM geotag_override o WHERE o.photo_id = g.photo_id);
`

// Position is where a photo was taken, as its file says, in degrees (north and east are positive).
type Position struct {
	PhotoID             string
	Latitude, Longitude float64
}

// SavePositions notes where each of the given photos was taken. They are the photos that have just been read from
// their files (new ones and changed ones): a photo with a position gets it saved, and a photo without one loses any
// position it had, because the file has changed. The photos must already be in the index.
//
// When the position is the same as the one that was saved, the place that the lookup made of it is kept; a new position
// has no place until the lookup has been run over it.
func (s *Store) SavePositions(ctx context.Context, read []Photo) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	save, err := tx.PrepareContext(ctx, `
INSERT INTO photo_geo(photo_id, lat, lon) VALUES(?, ?, ?)
ON CONFLICT(photo_id) DO UPDATE SET
  country = CASE WHEN lat = excluded.lat AND lon = excluded.lon THEN country END,
  place = CASE WHEN lat = excluded.lat AND lon = excluded.lon THEN place END,
  geo_version = CASE WHEN lat = excluded.lat AND lon = excluded.lon THEN geo_version ELSE 0 END,
  lat = excluded.lat, lon = excluded.lon`)
	if err != nil {
		return err
	}
	defer save.Close()
	drop, err := tx.PrepareContext(ctx, `DELETE FROM photo_geo WHERE photo_id = ?`)
	if err != nil {
		return err
	}
	defer drop.Close()

	for _, p := range read {
		if p.HasPosition {
			_, err = save.ExecContext(ctx, p.ID, p.Latitude, p.Longitude)
		} else {
			_, err = drop.ExecContext(ctx, p.ID)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Positions returns where the given photos were taken, by photo id. A photo whose file has no position is not in the map.
func (s *Store) Positions(ctx context.Context, photoIDs []string) (map[string]Position, error) {
	out := make(map[string]Position, len(photoIDs))
	for start := 0; start < len(photoIDs); start += sqlBatch {
		batch := photoIDs[start:min(start+sqlBatch, len(photoIDs))]
		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}
		rows, err := s.db.QueryContext(ctx,
			`SELECT photo_id, lat, lon FROM photo_geo WHERE photo_id IN (`+placeholders(len(batch))+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var p Position
			if err := rows.Scan(&p.PhotoID, &p.Latitude, &p.Longitude); err != nil {
				rows.Close()
				return nil, err
			}
			out[p.PhotoID] = p
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// sqlBatch is how many ids go into one query: far below the limit of SQLite on the number of values in a query.
const sqlBatch = 500

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// migrateGeo adds the columns that tables from an earlier version of the index lack. The tables are made again with
// them in a new index, so this only does something for an index that an earlier version made.
func migrateGeo(db *sql.DB) error {
	for _, c := range []struct{ table, column, typ string }{
		{"geotag_override", "lat", "REAL"},
		{"geotag_override", "lon", "REAL"},
		{"geotag_batch_item", "before_lat", "REAL"},
		{"geotag_batch_item", "before_lon", "REAL"},
	} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, c.table, c.column).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := db.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.column + ` ` + c.typ); err != nil {
				return err
			}
		}
	}
	return nil
}

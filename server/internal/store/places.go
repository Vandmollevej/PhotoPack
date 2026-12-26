package store

import (
	"context"
	"database/sql"
	"time"
)

// Located is the place that the lookup made of the position of a photo.
type Located struct {
	PhotoID string
	Country string // ISO 3166-1 alpha-2, or "" when the position is in no country
	City    string // or "" when there is no city near
}

// PositionsToLookUp returns up to limit positions that have no place from the lookup of the given version: the place was
// never made, or it was made by another version of the data.
func (s *Store) PositionsToLookUp(ctx context.Context, version, limit int) ([]Position, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT photo_id, lat, lon FROM photo_geo WHERE geo_version <> ? LIMIT ?`, version, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Position
	for rows.Next() {
		var p Position
		if err := rows.Scan(&p.PhotoID, &p.Latitude, &p.Longitude); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SavePlaces saves what the lookup of the given version made of positions. A position that is in no country is saved too,
// with no country, so that it is not looked up again until the version changes.
func (s *Store) SavePlaces(ctx context.Context, version int, found []Located) error {
	if len(found) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `UPDATE photo_geo SET country = ?, place = ?, geo_version = ? WHERE photo_id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, f := range found {
		if _, err := stmt.ExecContext(ctx, nullable(f.Country), nullable(f.City), version, f.PhotoID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// PhotoPlace is where a photo is, as PhotoPack says it.
type PhotoPlace struct {
	PhotoID string
	Country string // ISO 3166-1 alpha-2, or "" for no country
	Place   string // the city, or "" for none
	// HasPosition says that the position of the photo is known, and Latitude and Longitude are then where it was taken.
	HasPosition         bool
	Latitude, Longitude float64
}

// PlacesOf returns where the given photos are, by photo id. A photo that has no place and no position is not in the map.
func (s *Store) PlacesOf(ctx context.Context, photoIDs []string) (map[string]PhotoPlace, error) {
	out := make(map[string]PhotoPlace, len(photoIDs))
	for start := 0; start < len(photoIDs); start += sqlBatch {
		batch := photoIDs[start:min(start+sqlBatch, len(photoIDs))]
		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}
		rows, err := s.db.QueryContext(ctx,
			`SELECT photo_id, country, place, lat, lon FROM photo_place WHERE photo_id IN (`+placeholders(len(batch))+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var p PhotoPlace
			var country, place sql.NullString
			var lat, lon sql.NullFloat64
			if err := rows.Scan(&p.PhotoID, &country, &place, &lat, &lon); err != nil {
				rows.Close()
				return nil, err
			}
			p.Country, p.Place = country.String, place.String
			p.HasPosition, p.Latitude, p.Longitude = lat.Valid && lon.Valid, lat.Float64, lon.Float64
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

// PlaceGroup is how many photos are in one place, and when they were taken.
type PlaceGroup struct {
	Country     string // "" for the photos that have no place at all
	Place       string // "" for the photos of the country that are in no particular place
	Count       int
	First, Last time.Time // the oldest and the newest photo
}

// PlaceGroups counts the photos of the given folders by country and place, in a period (From is included and To is
// excluded; zero means open). A photo that has no place is counted with Country "".
func (s *Store) PlaceGroups(ctx context.Context, folderIDs []string, from, to time.Time) ([]PlaceGroup, error) {
	if len(folderIDs) == 0 {
		return nil, nil
	}
	where := []string{"photos.folder_id IN (" + placeholders(len(folderIDs)) + ")"}
	args := make([]any, 0, len(folderIDs)+2)
	for _, id := range folderIDs {
		args = append(args, id)
	}
	if !from.IsZero() {
		where = append(where, "photos.taken_at >= ?")
		args = append(args, from.Unix())
	}
	if !to.IsZero() {
		where = append(where, "photos.taken_at < ?")
		args = append(args, to.Unix())
	}
	query := `SELECT photo_place.country, photo_place.place, COUNT(*), MIN(photos.taken_at), MAX(photos.taken_at)
FROM photos LEFT JOIN photo_place ON photo_place.photo_id = photos.id
WHERE ` + joinAnd(where) + `
GROUP BY photo_place.country, photo_place.place`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PlaceGroup
	for rows.Next() {
		var g PlaceGroup
		var country, place sql.NullString
		var first, last int64
		if err := rows.Scan(&country, &place, &g.Count, &first, &last); err != nil {
			return nil, err
		}
		g.Country, g.Place = country.String, place.String
		g.First, g.Last = time.Unix(first, 0).UTC(), time.Unix(last, 0).UTC()
		out = append(out, g)
	}
	return out, rows.Err()
}

func joinAnd(parts []string) string {
	out := parts[0]
	for _, p := range parts[1:] {
		out += " AND " + p
	}
	return out
}

// Package store keeps the photo index in SQLite (pure Go, no CGO).
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // the SQLite driver
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// ErrExists is returned when a folder at the same place is already attached.
var ErrExists = errors.New("already attached")

// Folder is an attached folder. RootPath is where it lives on disk.
type Folder struct {
	ID        string
	Name      string
	RootPath  string
	CreatedAt time.Time
}

// Photo is one indexed item: a photo, a video, or a Live Photo.
type Photo struct {
	ID        string
	FolderID  string
	RelPath   string // the still image, or the video of a video item
	VideoPath string // the video part of a Live Photo
	Media     string // photo, live or video
	TakenAt   time.Time
	Width     int
	Height    int
	Size      int64
	ModTime   time.Time

	// HasPosition says that the file tells where it was taken (GPS in its EXIF data), and Latitude and Longitude are
	// then in degrees (north and east are positive). The scanner fills them in. They are kept apart from the other
	// columns of the photo: SavePositions stores them, ReplaceFolderPhotos does not.
	HasPosition         bool
	Latitude, Longitude float64
}

// Query selects photos, newest first.
// FolderIDs must list the folders the caller may read; an empty list returns nothing.
type Query struct {
	FolderIDs []string
	Media     string    // photo, live or video; empty means all
	From, To  time.Time // From is included and To is excluded; zero means open
	Cursor    string    // from the previous page
	Limit     int       // 1..500, default 100

	// Only the photos in a country (ISO 3166-1 alpha-2) and, with Place, in a place in that country; or, with NoPlace,
	// only the photos that are in no country. NoPlace and Country are not used together.
	Country, Place string
	NoPlace        bool
}

// Store is the photo index.
type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS folders(
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  root_path TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS photos(
  id TEXT PRIMARY KEY,
  folder_id TEXT NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
  rel_path TEXT NOT NULL,
  video_path TEXT,
  media TEXT NOT NULL,
  taken_at INTEGER NOT NULL,
  width INTEGER NOT NULL DEFAULT 0,
  height INTEGER NOT NULL DEFAULT 0,
  size INTEGER NOT NULL DEFAULT 0,
  mtime INTEGER NOT NULL DEFAULT 0,
  UNIQUE(folder_id, rel_path)
);
CREATE INDEX IF NOT EXISTS photos_taken ON photos(taken_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS photos_folder ON photos(folder_id, taken_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS folders_root ON folders(root_path);
CREATE TABLE IF NOT EXISTS meta(
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
`

// Open opens (and creates) the database file at path. It uses a write-ahead log, so that listing photos does not wait
// for a scan that is saving what it finds, and the other way round. The index can always be made again from the
// folders, so a commit that a power cut takes (synchronous NORMAL) costs nothing but a repeated reading.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	steps := []func() error{
		func() error { _, err := db.Exec(schema); return err },
		func() error { _, err := db.Exec(geoSchema); return err },
		func() error { return migrateGeo(db) },
		func() error { _, err := db.Exec(geoView); return err },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			db.Close()
			return nil, fmt.Errorf("create schema: %w", err)
		}
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// NewID returns a random identifier.
func NewID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// AddFolder attaches a folder.
func (s *Store) AddFolder(ctx context.Context, f Folder) error {
	if f.CreatedAt.IsZero() {
		f.CreatedAt = time.Now()
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO folders(id, name, root_path, created_at) VALUES(?, ?, ?, ?)`,
		f.ID, f.Name, f.RootPath, f.CreatedAt.Unix())
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: folders.root_path") {
		return ErrExists
	}
	return err
}

// FolderPhotos returns every indexed photo of a folder, by relative path. A scan uses it to leave alone the
// files that have not changed.
func (s *Store) FolderPhotos(ctx context.Context, folderID string) (map[string]Photo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+photoColumns+` FROM photos WHERE folder_id = ?`, folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Photo{}
	for rows.Next() {
		p, err := scanPhoto(rows)
		if err != nil {
			return nil, err
		}
		out[p.RelPath] = p
	}
	return out, rows.Err()
}

// Meta reads a stored setting. It returns "" when the setting was never written.
func (s *Store) Meta(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetMeta stores a setting.
func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// Folders lists the attached folders by name.
func (s *Store) Folders(ctx context.Context) ([]Folder, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, root_path, created_at FROM folders ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Folder
	for rows.Next() {
		var f Folder
		var created int64
		if err := rows.Scan(&f.ID, &f.Name, &f.RootPath, &created); err != nil {
			return nil, err
		}
		f.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, f)
	}
	return out, rows.Err()
}

// Folder returns one attached folder.
func (s *Store) Folder(ctx context.Context, id string) (Folder, error) {
	var f Folder
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT id, name, root_path, created_at FROM folders WHERE id = ?`, id).
		Scan(&f.ID, &f.Name, &f.RootPath, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Folder{}, ErrNotFound
	}
	if err != nil {
		return Folder{}, err
	}
	f.CreatedAt = time.Unix(created, 0).UTC()
	return f, nil
}

const upsertPhoto = `
INSERT INTO photos(id, folder_id, rel_path, video_path, media, taken_at, width, height, size, mtime)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  rel_path = excluded.rel_path, video_path = excluded.video_path, media = excluded.media,
  taken_at = excluded.taken_at, width = excluded.width, height = excluded.height,
  size = excluded.size, mtime = excluded.mtime`

// saveInTx adds or updates items. Each goes in the folder that folderID names, or, when that is empty, in the one that
// the item itself says.
func saveInTx(ctx context.Context, tx *sql.Tx, folderID string, items []Photo) error {
	stmt, err := tx.PrepareContext(ctx, upsertPhoto)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, p := range items {
		var video any
		if p.VideoPath != "" {
			video = p.VideoPath
		}
		fid := folderID
		if fid == "" {
			fid = p.FolderID
		}
		if _, err := stmt.ExecContext(ctx, p.ID, fid, p.RelPath, video, p.Media, p.TakenAt.Unix(), p.Width, p.Height, p.Size, p.ModTime.Unix()); err != nil {
			return err
		}
	}
	return nil
}

// removeOtherInTx removes the items of a folder that keep does not say yes to. It returns how many it removed.
func removeOtherInTx(ctx context.Context, tx *sql.Tx, folderID string, keep func(id string) bool) (int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM photos WHERE folder_id = ?`, folderID)
	if err != nil {
		return 0, err
	}
	var stale []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		if !keep(id) {
			stale = append(stale, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	for _, id := range stale {
		if _, err := tx.ExecContext(ctx, `DELETE FROM photos WHERE id = ?`, id); err != nil {
			return 0, err
		}
	}
	return len(stale), nil
}

// SavePhotos adds new items and updates changed ones, in one transaction, and removes nothing. A scan hands over what
// it finds a few items at a time, so that photos can be listed while a big folder is still being read.
func (s *Store) SavePhotos(ctx context.Context, items []Photo) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := saveInTx(ctx, tx, "", items); err != nil {
		return err
	}
	return tx.Commit()
}

// RemoveOtherPhotos removes the items of a folder whose ids are not in keep: the files that are no longer there. It
// returns how many it removed. A scan calls it when it has read the whole folder, and not before.
func (s *Store) RemoveOtherPhotos(ctx context.Context, folderID string, keep map[string]struct{}) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n, err := removeOtherInTx(ctx, tx, folderID, func(id string) bool { _, ok := keep[id]; return ok })
	if err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

// ReplaceFolderPhotos makes the index of a folder match items: new items are added, changed ones updated and
// items that are no longer on disk are removed, all in one transaction.
func (s *Store) ReplaceFolderPhotos(ctx context.Context, folderID string, items []Photo) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := saveInTx(ctx, tx, folderID, items); err != nil {
		return err
	}
	keep := make(map[string]bool, len(items))
	for _, p := range items {
		keep[p.ID] = true
	}
	if _, err := removeOtherInTx(ctx, tx, folderID, func(id string) bool { return keep[id] }); err != nil {
		return err
	}
	return tx.Commit()
}

const photoColumns = `id, folder_id, rel_path, video_path, media, taken_at, width, height, size, mtime`

func scanPhoto(sc interface{ Scan(...any) error }) (Photo, error) {
	var p Photo
	var video sql.NullString
	var taken, mtime int64
	if err := sc.Scan(&p.ID, &p.FolderID, &p.RelPath, &video, &p.Media, &taken, &p.Width, &p.Height, &p.Size, &mtime); err != nil {
		return Photo{}, err
	}
	p.VideoPath = video.String
	p.TakenAt = time.Unix(taken, 0).UTC()
	p.ModTime = time.Unix(mtime, 0).UTC()
	return p, nil
}

// PhotoByID returns one photo.
func (s *Store) PhotoByID(ctx context.Context, id string) (Photo, error) {
	p, err := scanPhoto(s.db.QueryRowContext(ctx, `SELECT `+photoColumns+` FROM photos WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Photo{}, ErrNotFound
	}
	return p, err
}

// ListPhotos returns one page of photos, newest first, and the cursor of the next page ("" at the end).
func (s *Store) ListPhotos(ctx context.Context, q Query) ([]Photo, string, error) {
	if len(q.FolderIDs) == 0 {
		return nil, "", nil
	}
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	where := []string{"folder_id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(q.FolderIDs)), ",") + ")"}
	args := make([]any, 0, len(q.FolderIDs)+8)
	for _, id := range q.FolderIDs {
		args = append(args, id)
	}
	if q.Media != "" {
		where = append(where, "media = ?")
		args = append(args, q.Media)
	}
	if !q.From.IsZero() {
		where = append(where, "taken_at >= ?")
		args = append(args, q.From.Unix())
	}
	if !q.To.IsZero() {
		where = append(where, "taken_at < ?")
		args = append(args, q.To.Unix())
	}
	from := "photos"
	if q.Country != "" || q.NoPlace {
		from = "photos LEFT JOIN photo_place ON photo_place.photo_id = photos.id"
		if q.NoPlace {
			where = append(where, "photo_place.country IS NULL")
		} else {
			where = append(where, "photo_place.country = ?")
			args = append(args, q.Country)
			if q.Place != "" {
				where = append(where, "photo_place.place = ?")
				args = append(args, q.Place)
			}
		}
	}
	if q.Cursor != "" {
		at, id, err := decodeCursor(q.Cursor)
		if err != nil {
			return nil, "", err
		}
		where = append(where, "(taken_at < ? OR (taken_at = ? AND id < ?))")
		args = append(args, at, at, id)
	}
	args = append(args, limit+1)

	rows, err := s.db.QueryContext(ctx,
		`SELECT `+photoColumns+` FROM `+from+` WHERE `+strings.Join(where, " AND ")+` ORDER BY taken_at DESC, id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []Photo
	for rows.Next() {
		p, err := scanPhoto(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[len(out)-1]
		next = encodeCursor(last.TakenAt.Unix(), last.ID)
	}
	return out, next, nil
}

func encodeCursor(takenAt int64, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(takenAt, 10) + "|" + id))
}

// ErrBadCursor is returned for a cursor that this server did not hand out.
var ErrBadCursor = errors.New("bad cursor")

func decodeCursor(c string) (int64, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return 0, "", ErrBadCursor
	}
	at, id, ok := strings.Cut(string(raw), "|")
	if !ok || id == "" {
		return 0, "", ErrBadCursor
	}
	n, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return 0, "", ErrBadCursor
	}
	return n, id, nil
}

// CountPhotos tells how many items of a folder are in the index.
func (s *Store) CountPhotos(ctx context.Context, folderID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM photos WHERE folder_id = ?`, folderID).Scan(&n)
	return n, err
}

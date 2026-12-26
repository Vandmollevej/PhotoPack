// Package people keeps the faces that were found in the photos, groups them into people, and learns from what the users
// say (requirement R47 of the owner; see docs/PEOPLE-AND-FACE-TRAINING-ANALYSIS-AND-DESIGN.md).
//
// Faces are biometric data. They live only in the database of this package, a file of its own in the data folder of the
// package on the NAS, and in the small pictures of the faces next to it. They are never written to a log, never sent
// anywhere, and every question is answered only from the folders that the asking user may read (see Service).
package people

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	_ "modernc.org/sqlite" // the SQLite driver

	"github.com/Vandmollevej/PhotoPack/server/internal/facecv"
)

// ErrNotFound is returned for a person or a face that does not exist, or that the asking user may not see.
var ErrNotFound = errors.New("not found")

// Folder modes. A folder that has no mode is off: no face is looked for in it.
const (
	// ModeGlobal puts the faces of the folder among all the other faces of global folders: one person is one person in
	// every such folder.
	ModeGlobal = "global"
	// ModeFolder keeps the people of the folder to the folder: they are never matched with those of another folder.
	ModeFolder = "folder"
)

// The state of a face.
const (
	StateAuto      = "auto"      // the program placed it
	StateConfirmed = "confirmed" // a user said who it is
	StateIgnored   = "ignored"   // a user said that it is not a face, or not to look at it
)

const schema = `
CREATE TABLE IF NOT EXISTS settings(
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS folder_modes(
  folder_id TEXT PRIMARY KEY,
  mode TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS people(
  id TEXT PRIMARY KEY,
  scope TEXT NOT NULL,
  name TEXT,
  created_at INTEGER NOT NULL,
  skipped_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS faces(
  id TEXT PRIMARY KEY,
  photo_id TEXT NOT NULL,
  folder_id TEXT NOT NULL,
  scope TEXT NOT NULL,
  taken_at INTEGER NOT NULL,
  x REAL NOT NULL, y REAL NOT NULL, w REAL NOT NULL, h REAL NOT NULL,
  score REAL NOT NULL,
  size_px REAL NOT NULL,
  emb BLOB NOT NULL,
  person_id TEXT REFERENCES people(id) ON DELETE SET NULL,
  state TEXT NOT NULL DEFAULT 'auto'
);
CREATE INDEX IF NOT EXISTS faces_photo ON faces(photo_id);
CREATE INDEX IF NOT EXISTS faces_person ON faces(person_id, folder_id);
CREATE INDEX IF NOT EXISTS faces_folder ON faces(folder_id, state);
CREATE TABLE IF NOT EXISTS analyzed(
  photo_id TEXT PRIMARY KEY,
  folder_id TEXT NOT NULL,
  size INTEGER NOT NULL,
  mtime INTEGER NOT NULL,
  model_version INTEGER NOT NULL,
  face_count INTEGER NOT NULL,
  error TEXT NOT NULL DEFAULT '',
  at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS analyzed_folder ON analyzed(folder_id);
CREATE TABLE IF NOT EXISTS rejections(
  face_id TEXT NOT NULL,
  person_id TEXT NOT NULL,
  PRIMARY KEY(face_id, person_id)
);
CREATE TABLE IF NOT EXISTS decisions(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  at INTEGER NOT NULL,
  user TEXT NOT NULL,
  kind TEXT NOT NULL,
  face_id TEXT,
  person_id TEXT,
  detail TEXT
);
`

// DB is the database of faces.
type DB struct {
	db *sql.DB
}

// Open opens (and creates) the database file at path.
func Open(path string) (*DB, error) {
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	return &DB{db: db}, nil
}

// Close closes the database.
func (d *DB) Close() error { return d.db.Close() }

// Face is one stored face.
type Face struct {
	ID       string
	PhotoID  string
	FolderID string
	Scope    string
	TakenAt  time.Time
	X, Y     float64 // the box, as fractions of the upright picture
	W, H     float64
	Score    float64
	SizePx   float64
	Emb      [facecv.EmbeddingSize]float32
	PersonID string // "" when the face is in no group
	State    string
}

func encodeEmb(e *[facecv.EmbeddingSize]float32) []byte {
	b := make([]byte, 4*facecv.EmbeddingSize)
	for i, v := range e {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	return b
}

func decodeEmb(b []byte) ([facecv.EmbeddingSize]float32, error) {
	var e [facecv.EmbeddingSize]float32
	if len(b) != 4*facecv.EmbeddingSize {
		return e, errors.New("a stored face has a description of the wrong size")
	}
	for i := range e {
		e[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return e, nil
}

// execer is what a transaction and the database both are.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func insertFace(ctx context.Context, x execer, f Face) error {
	var person any
	if f.PersonID != "" {
		person = f.PersonID
	}
	_, err := x.ExecContext(ctx, `
INSERT INTO faces(id, photo_id, folder_id, scope, taken_at, x, y, w, h, score, size_px, emb, person_id, state)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.ID, f.PhotoID, f.FolderID, f.Scope, f.TakenAt.Unix(), f.X, f.Y, f.W, f.H, f.Score, f.SizePx, encodeEmb(&f.Emb), person, f.State)
	return err
}

const faceColumns = `id, photo_id, folder_id, scope, taken_at, x, y, w, h, score, size_px, emb, person_id, state`

func scanFace(sc interface{ Scan(...any) error }) (Face, error) {
	var f Face
	var taken int64
	var emb []byte
	var person sql.NullString
	if err := sc.Scan(&f.ID, &f.PhotoID, &f.FolderID, &f.Scope, &taken, &f.X, &f.Y, &f.W, &f.H, &f.Score, &f.SizePx, &emb, &person, &f.State); err != nil {
		return Face{}, err
	}
	f.TakenAt = time.Unix(taken, 0).UTC()
	f.PersonID = person.String
	var err error
	f.Emb, err = decodeEmb(emb)
	return f, err
}

// Face returns one face.
func (d *DB) Face(ctx context.Context, id string) (Face, error) {
	f, err := scanFace(d.db.QueryRowContext(ctx, `SELECT `+faceColumns+` FROM faces WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Face{}, ErrNotFound
	}
	return f, err
}

// Setting reads a stored setting ("" when it was never written).
func (d *DB) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := d.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetSetting stores a setting.
func (d *DB) SetSetting(ctx context.Context, key, value string) error {
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// FolderModes returns the mode of every folder that is not off, by folder id.
func (d *DB) FolderModes(ctx context.Context) (map[string]string, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT folder_id, mode FROM folder_modes`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, mode string
		if err := rows.Scan(&id, &mode); err != nil {
			return nil, err
		}
		out[id] = mode
	}
	return out, rows.Err()
}

// scopeFor is the group of faces that a folder in a mode belongs to: faces are only compared with faces of their own scope.
func scopeFor(folderID, mode string) string {
	if mode == ModeFolder {
		return "f:" + folderID
	}
	return "g"
}

// SetFolderMode sets the mode of a folder: ModeGlobal, ModeFolder, or "" for off. Turning a folder off deletes what was
// found in it. Changing between global and folder only moves the faces of the folder to their new scope and groups
// them again from nothing: they leave the people that they were in, and answers that the users gave about them are kept
// as long as the person is in the new scope (otherwise the faces are unnamed again).
func (d *DB) SetFolderMode(ctx context.Context, folderID, mode string) error {
	if mode != "" && mode != ModeGlobal && mode != ModeFolder {
		return fmt.Errorf("the mode must be %q, %q or empty", ModeGlobal, ModeFolder)
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old string
	err = tx.QueryRowContext(ctx, `SELECT mode FROM folder_modes WHERE folder_id = ?`, folderID).Scan(&old)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if old == mode {
		return nil
	}
	if mode == "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM folder_modes WHERE folder_id = ?`, folderID); err != nil {
			return err
		}
	} else if _, err := tx.ExecContext(ctx,
		`INSERT INTO folder_modes(folder_id, mode) VALUES(?, ?) ON CONFLICT(folder_id) DO UPDATE SET mode = excluded.mode`, folderID, mode); err != nil {
		return err
	}
	// Whatever was found in the folder before is found again under the new rule: a change of mode starts over for this folder.
	if err := deleteFolderFaces(ctx, tx, folderID); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteFolderFaces removes the faces of a folder, the record of what was read, and the people that are left empty.
func deleteFolderFaces(ctx context.Context, x execer, folderID string) error {
	for _, q := range []string{
		`DELETE FROM rejections WHERE face_id IN (SELECT id FROM faces WHERE folder_id = ?)`,
		`DELETE FROM faces WHERE folder_id = ?`,
		`DELETE FROM analyzed WHERE folder_id = ?`,
	} {
		if _, err := x.ExecContext(ctx, q, folderID); err != nil {
			return err
		}
	}
	_, err := x.ExecContext(ctx, `DELETE FROM people WHERE NOT EXISTS (SELECT 1 FROM faces WHERE faces.person_id = people.id)`)
	return err
}

// inList makes the placeholders of an IN list and the arguments for it.
func inList(ids []string) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")", args
}

func (d *DB) log(ctx context.Context, x execer, user, kind, faceID, personID, detail string) error {
	_, err := x.ExecContext(ctx, `INSERT INTO decisions(at, user, kind, face_id, person_id, detail) VALUES(?, ?, ?, ?, ?, ?)`,
		time.Now().Unix(), user, kind, nullIfEmpty(faceID), nullIfEmpty(personID), detail)
	return err
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Package shares keeps what is shared and with whom: links for people without an account, and shares with other DSM
// users. It also holds PhotoPack's own right to share, which DSM does not have.
//
// The secret part of a link is never stored, only its hash. The password of a link is stored as a slow hash.
package shares

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// maxLivePerOwner keeps one account from filling the database.
const maxLivePerOwner = 500

// Kind says who a share is for.
type Kind string

// The kinds of a share.
const (
	KindLink  Kind = "link"  // anyone who has the link
	KindUsers Kind = "users" // named DSM users
	KindGroup Kind = "group" // the members of a DSM group
)

// Reason says why a share no longer works; "" means that it does.
type Reason string

// The reasons.
const (
	Expired    Reason = "expired"
	Stopped    Reason = "stopped"
	Used       Reason = "used"
	LostAccess Reason = "lost_access"
)

var (
	// ErrNotFound is returned for a share that does not exist, and for a token that opens nothing.
	ErrNotFound = errors.New("no such share")
	// ErrEnded is returned when a share that no longer works is changed.
	ErrEnded = errors.New("the share has ended")
	// ErrTooMany is returned when an account has too many working shares.
	ErrTooMany = errors.New("too many shares")
)

// Share is one share.
type Share struct {
	ID         string
	OwnerID    string
	OwnerName  string
	OwnerLocal bool // the owner was in the NAS's own user list when the share was made
	Kind       Kind
	Title      string
	FolderID   string // set when a whole folder is shared; otherwise the share lists photos
	OneTime    bool
	CreatedAt  time.Time
	ExpiresAt  time.Time
	RevokedAt  time.Time // zero while it is not stopped
	Revoked    Reason
	UsedAt     time.Time // when the one download of a one-time link began
	OpenedAt   time.Time
	Downloads  int
	Invited    []string // names, mail addresses or phone numbers that the owner noted
	Users      []string // DSM users it is shared with, in lower case
	Groups     []string // DSM groups it is shared with, in lower case

	PasswordHash string
}

// Ended says why the share no longer works at now, or "".
func (s Share) Ended(now time.Time) Reason {
	switch {
	case !s.RevokedAt.IsZero():
		return s.Revoked
	case s.OneTime && !s.UsedAt.IsZero():
		return Used
	case !now.Before(s.ExpiresAt):
		return Expired
	}
	return ""
}

// SharedWith reports whether the share names this user, or a group of the user.
func (s Share) SharedWith(userID string, groups []string) bool {
	if slices.Contains(s.Users, strings.ToLower(userID)) {
		return true
	}
	return slices.ContainsFunc(groups, func(g string) bool { return slices.Contains(s.Groups, strings.ToLower(g)) })
}

// Options are the settings of a Service. Zero values mean the defaults.
type Options struct {
	Now func() time.Time
	// GroupsOf tells the groups of a user of the NAS. It is asked when a link is used, to see that its owner may
	// still share.
	GroupsOf func(user string) ([]string, error)
}

// Service keeps the shares in the database of the photo index.
type Service struct {
	db  *sql.DB
	opt Options
}

const schema = `
CREATE TABLE IF NOT EXISTS shares(
  id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL,
  owner_name TEXT NOT NULL,
  owner_local INTEGER NOT NULL DEFAULT 0,
  kind TEXT NOT NULL,
  title TEXT NOT NULL,
  folder_id TEXT NOT NULL DEFAULT '',
  token_selector TEXT UNIQUE,
  token_hash BLOB,
  password_hash TEXT NOT NULL DEFAULT '',
  one_time INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  revoked_at INTEGER NOT NULL DEFAULT 0,
  revoked_reason TEXT NOT NULL DEFAULT '',
  used_at INTEGER NOT NULL DEFAULT 0,
  downloads INTEGER NOT NULL DEFAULT 0,
  opened_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS shares_owner ON shares(owner_id, created_at DESC);
CREATE TABLE IF NOT EXISTS share_photos(
  share_id TEXT NOT NULL REFERENCES shares(id) ON DELETE CASCADE,
  photo_id TEXT NOT NULL,
  PRIMARY KEY(share_id, photo_id)
);
CREATE TABLE IF NOT EXISTS share_people(
  share_id TEXT NOT NULL REFERENCES shares(id) ON DELETE CASCADE,
  kind TEXT NOT NULL,
  name TEXT NOT NULL,
  PRIMARY KEY(share_id, kind, name)
);
CREATE TABLE IF NOT EXISTS share_grants(
  folder_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  name TEXT NOT NULL,
  PRIMARY KEY(folder_id, kind, name)
);
`

// New creates the tables and returns the service.
func New(db *sql.DB, o Options) (*Service, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("create share tables: %w", err)
	}
	return &Service{db: db, opt: o}, nil
}

// Draft is a share that is about to be made. The caller has checked that the owner may share what is in it.
type Draft struct {
	OwnerID, OwnerName string
	OwnerLocal         bool
	Kind               Kind
	Title              string
	FolderID           string
	PhotoIDs           []string
	Password           string
	OneTime            bool
	ExpiresAt          time.Time
	Invited            []string
	Users              []string
	Groups             []string
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// live is the SQL condition of a share that works; it takes the present time.
const live = `revoked_at = 0 AND expires_at > ? AND (one_time = 0 OR used_at = 0)`

// Create stores a share. For a link it also returns the token, which is not stored and cannot be had again.
func (s *Service) Create(ctx context.Context, d Draft) (Share, string, error) {
	now := s.opt.Now()
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM shares WHERE owner_id = ? AND `+live, d.OwnerID, now.Unix()).Scan(&n); err != nil {
		return Share{}, "", err
	}
	if n >= maxLivePerOwner {
		return Share{}, "", ErrTooMany
	}
	id, err := newID()
	if err != nil {
		return Share{}, "", err
	}
	var token string
	var selector, hash any
	if d.Kind == KindLink {
		t, sel, h, err := newToken()
		if err != nil {
			return Share{}, "", err
		}
		token, selector, hash = t, sel, h
	}
	password := ""
	if d.Password != "" {
		if password, err = hashPassword(ctx, d.Password); err != nil {
			return Share{}, "", err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Share{}, "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO shares(id, owner_id, owner_name, owner_local, kind, title, folder_id,
		token_selector, token_hash, password_hash, one_time, created_at, expires_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, d.OwnerID, d.OwnerName, d.OwnerLocal, d.Kind, d.Title, d.FolderID, selector, hash, password, d.OneTime,
		now.Unix(), d.ExpiresAt.Unix()); err != nil {
		return Share{}, "", err
	}
	for _, p := range d.PhotoIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO share_photos(share_id, photo_id) VALUES(?, ?)`, id, p); err != nil {
			return Share{}, "", err
		}
	}
	for kind, names := range map[string][]string{"invited": d.Invited, "user": lower(d.Users), "group": lower(d.Groups)} {
		if err := setPeople(ctx, tx, id, kind, names); err != nil {
			return Share{}, "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return Share{}, "", err
	}
	sh, err := s.Get(ctx, id)
	return sh, token, err
}

func lower(in []string) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = strings.ToLower(v)
	}
	return out
}

func setPeople(ctx context.Context, tx *sql.Tx, id, kind string, names []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM share_people WHERE share_id = ? AND kind = ?`, id, kind); err != nil {
		return err
	}
	for _, name := range names {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO share_people(share_id, kind, name) VALUES(?, ?, ?)`, id, kind, name); err != nil {
			return err
		}
	}
	return nil
}

const columns = `id, owner_id, owner_name, owner_local, kind, title, folder_id, password_hash, one_time, created_at,
	expires_at, revoked_at, revoked_reason, used_at, downloads, opened_at`

func timeOf(unix int64) time.Time {
	if unix == 0 {
		return time.Time{}
	}
	return time.Unix(unix, 0).UTC()
}

func scanShare(sc interface{ Scan(...any) error }, extra ...any) (Share, error) {
	var sh Share
	var created, expires, revoked, used, opened int64
	dst := []any{&sh.ID, &sh.OwnerID, &sh.OwnerName, &sh.OwnerLocal, &sh.Kind, &sh.Title, &sh.FolderID, &sh.PasswordHash,
		&sh.OneTime, &created, &expires, &revoked, &sh.Revoked, &used, &sh.Downloads, &opened}
	if err := sc.Scan(append(dst, extra...)...); err != nil {
		return Share{}, err
	}
	sh.CreatedAt, sh.ExpiresAt, sh.RevokedAt = timeOf(created), timeOf(expires), timeOf(revoked)
	sh.UsedAt, sh.OpenedAt = timeOf(used), timeOf(opened)
	return sh, nil
}

func (s *Service) people(ctx context.Context, sh *Share) error {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, name FROM share_people WHERE share_id = ? ORDER BY rowid`, sh.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, name string
		if err := rows.Scan(&kind, &name); err != nil {
			return err
		}
		switch kind {
		case "invited":
			sh.Invited = append(sh.Invited, name)
		case "user":
			sh.Users = append(sh.Users, name)
		case "group":
			sh.Groups = append(sh.Groups, name)
		}
	}
	return rows.Err()
}

// Get returns one share by its id (which is not the secret of its link).
func (s *Service) Get(ctx context.Context, id string) (Share, error) {
	sh, err := scanShare(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM shares WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Share{}, ErrNotFound
	}
	if err != nil {
		return Share{}, err
	}
	return sh, s.people(ctx, &sh)
}

// ByToken returns the link that the token opens, whether or not it still works.
func (s *Service) ByToken(ctx context.Context, token string) (Share, error) {
	selector, validator, ok := parseToken(token)
	if !ok {
		return Share{}, ErrNotFound
	}
	var hash []byte
	sh, err := scanShare(s.db.QueryRowContext(ctx, `SELECT `+columns+`, token_hash FROM shares WHERE token_selector = ?`, selector), &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return Share{}, ErrNotFound
	}
	if err != nil {
		return Share{}, err
	}
	if !sameHash(hash, hashValidator(validator)) {
		return Share{}, ErrNotFound
	}
	return sh, s.people(ctx, &sh)
}

func (s *Service) list(ctx context.Context, where string, args ...any) ([]Share, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM shares WHERE `+where+` ORDER BY created_at DESC, id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Share
	for rows.Next() {
		sh, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		if err := s.people(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Owned returns the shares that the user has made, newest first.
func (s *Service) Owned(ctx context.Context, ownerID string) ([]Share, error) {
	return s.list(ctx, `owner_id = ?`, ownerID)
}

// ReceivedBy returns the shares of others that name the user or one of the user's groups, newest first.
func (s *Service) ReceivedBy(ctx context.Context, userID string, groups []string) ([]Share, error) {
	all, err := s.list(ctx, `owner_id <> ? AND id IN (SELECT share_id FROM share_people WHERE kind IN ('user', 'group'))`, userID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(sh Share) bool { return !sh.SharedWith(userID, groups) }), nil
}

func (s *Service) strings(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// PhotoIDs returns the photos of a share of photos.
func (s *Service) PhotoIDs(ctx context.Context, id string) ([]string, error) {
	return s.strings(ctx, `SELECT photo_id FROM share_photos WHERE share_id = ? ORDER BY rowid`, id)
}

// Contains reports whether a photo, which is in the folder folderID, is part of the share. Every picture that is sent
// for a share is checked with it.
func (s *Service) Contains(ctx context.Context, sh Share, photoID, folderID string) (bool, error) {
	if sh.FolderID != "" {
		return sh.FolderID == folderID, nil
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM share_photos WHERE share_id = ? AND photo_id = ?`, sh.ID, photoID).Scan(&n)
	return n == 1, err
}

// Folders returns the folders that the share takes photos from.
func (s *Service) Folders(ctx context.Context, sh Share) ([]string, error) {
	if sh.FolderID != "" {
		return []string{sh.FolderID}, nil
	}
	// photos is the table of the index (package store).
	return s.strings(ctx, `SELECT DISTINCT p.folder_id FROM share_photos sp JOIN photos p ON p.id = sp.photo_id WHERE sp.share_id = ?`, sh.ID)
}

// Count tells how many photos the share shows now.
func (s *Service) Count(ctx context.Context, sh Share) (int, error) {
	var n int
	var err error
	if sh.FolderID != "" {
		err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM photos WHERE folder_id = ?`, sh.FolderID).Scan(&n)
	} else {
		err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM share_photos sp JOIN photos p ON p.id = sp.photo_id WHERE sp.share_id = ?`, sh.ID).Scan(&n)
	}
	return n, err
}

// Change holds what is to be changed of a working share; a nil field stays as it is.
type Change struct {
	ExpiresAt *time.Time
	Password  *string // "" takes the password away
	OneTime   *bool
	Invited   *[]string
	Users     *[]string
	Groups    *[]string
}

// Update changes a working share. A share that has ended stays ended.
func (s *Service) Update(ctx context.Context, id string, c Change) (Share, error) {
	var password *string
	if c.Password != nil {
		hash := ""
		if *c.Password != "" {
			var err error
			if hash, err = hashPassword(ctx, *c.Password); err != nil {
				return Share{}, err
			}
		}
		password = &hash
	}
	var expires *int64
	if c.ExpiresAt != nil {
		v := c.ExpiresAt.Unix()
		expires = &v
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Share{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE shares SET expires_at = COALESCE(?, expires_at),
		password_hash = COALESCE(?, password_hash), one_time = COALESCE(?, one_time) WHERE id = ? AND `+live,
		expires, password, c.OneTime, id, s.opt.Now().Unix())
	if err != nil {
		return Share{}, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return Share{}, errors.Join(ErrEnded, err)
	}
	for kind, names := range map[string]*[]string{"invited": c.Invited, "user": c.Users, "group": c.Groups} {
		if names == nil {
			continue
		}
		v := *names
		if kind != "invited" {
			v = lower(v)
		}
		if err := setPeople(ctx, tx, id, kind, v); err != nil {
			return Share{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Share{}, err
	}
	return s.Get(ctx, id)
}

// Stop ends a share at once. A share that has been stopped stays as it was.
func (s *Service) Stop(ctx context.Context, id string, why Reason) error {
	_, err := s.db.ExecContext(ctx, `UPDATE shares SET revoked_at = ?, revoked_reason = ? WHERE id = ? AND revoked_at = 0`,
		s.opt.Now().Unix(), why, id)
	return err
}

// Delete removes the record of a share.
func (s *Service) Delete(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM shares WHERE id = ?`, id)
	return err
}

// Claim counts a download that is about to begin. It is false when the share no longer works; of two downloads of a
// one-time link that come at the same moment, one gets false.
func (s *Service) Claim(ctx context.Context, id string) (bool, error) {
	now := s.opt.Now().Unix()
	res, err := s.db.ExecContext(ctx, `UPDATE shares SET downloads = downloads + 1,
		used_at = CASE WHEN one_time = 1 THEN ? ELSE used_at END WHERE id = ? AND `+live, now, id, now)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// Opened notes that the page of a link was looked at, at most once a minute.
func (s *Service) Opened(ctx context.Context, id string) error {
	now := s.opt.Now().Unix()
	_, err := s.db.ExecContext(ctx, `UPDATE shares SET opened_at = ? WHERE id = ? AND opened_at <= ?`, now, id, now-60)
	return err
}

// Purge removes the records of shares that ended before the given time.
func (s *Service) Purge(ctx context.Context, before time.Time) error {
	at := before.Unix()
	_, err := s.db.ExecContext(ctx, `DELETE FROM shares WHERE (revoked_at > 0 AND revoked_at < ?) OR expires_at < ?
		OR (one_time = 1 AND used_at > 0 AND used_at < ?)`, at, at, at)
	return err
}

// CheckPassword compares a password with the one of a link.
func (s *Service) CheckPassword(ctx context.Context, sh Share, password string) (bool, error) {
	return verifyPassword(ctx, sh.PasswordHash, password)
}

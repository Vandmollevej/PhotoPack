package people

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
	"sync"
	"time"
	"unicode"

	"github.com/Vandmollevej/PhotoPack/server/internal/facecv"
)

func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// Errors that a caller may show to the user.
var (
	// ErrBadName is returned for a name that is empty, too long, or has characters that are no part of a name.
	ErrBadName = errors.New("the name is not valid")
	// ErrOtherScope is returned when two people are asked to be one, but they are not in the same scope (one is in a folder
	// that keeps its people to itself).
	ErrOtherScope = errors.New("these two people are kept apart by the folder settings")
)

// Service holds what is known about the people in the photos. Every method that answers a user takes the folders that the
// user may read, and uses nothing else: a person, a face or a count that rests only on other folders does not exist.
type Service struct {
	db    *DB
	mu    sync.Mutex // guards ix and dirty, and orders every change
	ix    *index
	dirty map[string]bool // people whose profile changed, to be compared with the others
	now   func() time.Time

	cropDir string // where the small pictures of the faces are kept ("" when they are not)
}

// NewService creates the service on a database.
func NewService(db *DB) *Service {
	return &Service{db: db, ix: newIndex(), dirty: map[string]bool{}, now: time.Now}
}

func (s *Service) ensureIndex(ctx context.Context) error {
	if s.ix.built {
		return nil
	}
	return s.ix.build(ctx, s.db)
}

// Recording is what was found in one photo.
type Recording struct {
	PhotoID, FolderID string
	Scope             string
	TakenAt           time.Time
	Size              int64
	ModTime           time.Time
	Width, Height     int // of the upright picture: the boxes are kept as fractions of it
	Faces             []facecv.Face
	Error             string // why the photo could not be read; it is then not tried again before it changes
}

func clamp(v float64) float64 { return max(0, min(1, v)) }

// Record stores the faces of a photo and places each in a person: in the one that it is most like if that is like enough,
// else in a new group. A photo that was read before is replaced, and the answers of users about its faces are kept for the
// faces that are in the same place again.
func (s *Service) Record(ctx context.Context, r Recording) (ids []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureIndex(ctx); err != nil {
		return nil, err
	}
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			tx.Rollback()
			s.ix.built = false // the profiles may hold faces that were not saved
		}
	}()

	type old struct {
		id, person, state string
		x, y, w, h        float64
	}
	var olds []old
	rows, err := tx.QueryContext(ctx, `SELECT id, x, y, w, h, COALESCE(person_id, ''), state FROM faces WHERE photo_id = ?`, r.PhotoID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var o old
		if err := rows.Scan(&o.id, &o.x, &o.y, &o.w, &o.h, &o.person, &o.state); err != nil {
			rows.Close()
			return nil, err
		}
		olds = append(olds, o)
	}
	rows.Close()
	rejectedBefore := map[string][]string{}
	for _, o := range olds {
		rj, err := rejectedPeople(ctx, tx, o.id)
		if err != nil {
			return nil, err
		}
		for p := range rj {
			rejectedBefore[o.id] = append(rejectedBefore[o.id], p)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM rejections WHERE face_id = ?`, o.id); err != nil {
			return nil, err
		}
	}
	if len(olds) > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM faces WHERE photo_id = ?`, r.PhotoID); err != nil {
			return nil, err
		}
	}

	now := s.now().Unix()
	ids = make([]string, len(r.Faces))
	for i, ff := range r.Faces {
		if r.Width < 1 || r.Height < 1 {
			break
		}
		f := Face{
			ID: newID(), PhotoID: r.PhotoID, FolderID: r.FolderID, Scope: r.Scope, TakenAt: r.TakenAt,
			X: clamp(float64(ff.X) / float64(r.Width)), Y: clamp(float64(ff.Y) / float64(r.Height)),
			W: clamp(float64(ff.W) / float64(r.Width)), H: clamp(float64(ff.H) / float64(r.Height)),
			Score: float64(ff.Score), SizePx: float64(ff.Size()), Emb: ff.Embedding, State: StateAuto,
		}
		// A face that is where a confirmed face was keeps what the user said about it.
		for _, o := range olds {
			if o.state != StateConfirmed || o.person == "" || overlapRatio(f.X, f.Y, f.W, f.H, o.x, o.y, o.w, o.h) < 0.4 {
				continue
			}
			var scope string
			err := tx.QueryRowContext(ctx, `SELECT scope FROM people WHERE id = ?`, o.person).Scan(&scope)
			if err == nil && scope == r.Scope {
				f.PersonID, f.State = o.person, StateConfirmed
				for _, p := range rejectedBefore[o.id] {
					if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO rejections(face_id, person_id) VALUES(?, ?)`, f.ID, p); err != nil {
						return nil, err
					}
				}
				s.ix.built = false
				break
			}
		}
		if f.PersonID == "" {
			f.PersonID, err = s.ix.placeNew(ctx, tx, &f, now)
			if err != nil {
				return nil, err
			}
		}
		if err := insertFace(ctx, tx, f); err != nil {
			return nil, err
		}
		s.dirty[f.PersonID] = true
		ids[i] = f.ID
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO analyzed(photo_id, folder_id, size, mtime, model_version, face_count, error, at) VALUES(?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(photo_id) DO UPDATE SET folder_id = excluded.folder_id, size = excluded.size, mtime = excluded.mtime,
  model_version = excluded.model_version, face_count = excluded.face_count, error = excluded.error, at = excluded.at`,
		r.PhotoID, r.FolderID, r.Size, r.ModTime.Unix(), facecv.ModelVersion, len(r.Faces), r.Error, now); err != nil {
		return nil, err
	}
	if len(olds) > 0 {
		if err := deleteEmptyPeople(ctx, tx); err != nil {
			return nil, err
		}
		s.ix.built = false
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	for _, o := range olds {
		s.removeCrops(o.id)
	}
	return ids, nil
}

func overlapRatio(ax, ay, aw, ah, bx, by, bw, bh float64) float64 {
	x1, y1 := max(ax, bx), max(ay, by)
	x2, y2 := min(ax+aw, bx+bw), min(ay+ah, by+bh)
	if x2 <= x1 || y2 <= y1 {
		return 0
	}
	inter := (x2 - x1) * (y2 - y1)
	return inter / (aw*ah + bw*bh - inter)
}

func deleteEmptyPeople(ctx context.Context, x execer) error {
	_, err := x.ExecContext(ctx, `DELETE FROM people WHERE NOT EXISTS (SELECT 1 FROM faces WHERE faces.person_id = people.id)`)
	return err
}

// Forget removes what was found in photos that are no longer in the library.
func (s *Service) Forget(ctx context.Context, photoIDs []string) error {
	if len(photoIDs) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var faceIDs []string
	for _, id := range photoIDs {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM faces WHERE photo_id = ?`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var fid string
			if err := rows.Scan(&fid); err != nil {
				rows.Close()
				return err
			}
			faceIDs = append(faceIDs, fid)
		}
		rows.Close()
		for _, q := range []string{
			`DELETE FROM rejections WHERE face_id IN (SELECT id FROM faces WHERE photo_id = ?)`,
			`DELETE FROM faces WHERE photo_id = ?`,
			`DELETE FROM analyzed WHERE photo_id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return err
			}
		}
	}
	if err := deleteEmptyPeople(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.ix.built = false
	s.removeCrops(faceIDs...)
	return nil
}

// Consolidate joins groups of faces that are alike, so one person does not stay in many groups. Two groups become one when
// they are alike enough (mergeThreshold), unless they are two named people, or a user has said that they are not the same.
// It looks at the groups that changed since the last time only.
func (s *Service) Consolidate(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureIndex(ctx); err != nil {
		return err
	}
	for len(s.dirty) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		var id string
		for k := range s.dirty {
			id = k
			break
		}
		delete(s.dirty, id)
		g := s.ix.profiles[id]
		if g == nil || g.confirmed+g.auto == 0 {
			continue
		}
		var bestID string
		var best float32 = mergeThreshold
		for pid, p := range s.ix.byScope[g.scope] {
			if pid == id || p.confirmed+p.auto == 0 || (g.named && p.named) {
				continue
			}
			if sc := facecv.Similarity(&g.mean, &p.mean); sc >= best {
				bestID, best = pid, sc
			}
		}
		if bestID == "" {
			continue
		}
		p := s.ix.profiles[bestID]
		from, into := g, p
		// A group with a name is kept; of two groups without names the bigger is kept.
		if g.named || (!p.named && g.confirmed+g.auto > p.confirmed+p.auto) {
			from, into = p, g
		}
		rejected, err := s.pairRejected(ctx, from.id, into.id)
		if err != nil {
			return err
		}
		if rejected {
			continue
		}
		if err := s.mergeInto(ctx, from.id, into.id); err != nil {
			return err
		}
		s.dirty[into.id] = true
	}
	return nil
}

// pairRejected tells whether a user has said that a face of one of the two people is not the other.
func (s *Service) pairRejected(ctx context.Context, a, b string) (bool, error) {
	var n int
	err := s.db.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM rejections r JOIN faces f ON f.id = r.face_id
WHERE (f.person_id = ? AND r.person_id = ?) OR (f.person_id = ? AND r.person_id = ?)`, a, b, b, a).Scan(&n)
	return n > 0, err
}

// mergeInto moves every face of one person to another and removes the first. It must be called with s.mu held.
func (s *Service) mergeInto(ctx context.Context, from, into string) error {
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := mergeTx(ctx, tx, from, into); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if f, t := s.ix.profiles[from], s.ix.profiles[into]; f != nil && t != nil {
		for i := range f.sumConf {
			t.sumConf[i] += f.sumConf[i]
			t.sumAuto[i] += f.sumAuto[i]
		}
		t.confirmed += f.confirmed
		t.auto += f.auto
		t.exemplars = append(t.exemplars, f.exemplars...)
		if len(t.exemplars) > maxExemplars {
			t.exemplars = t.exemplars[len(t.exemplars)-maxExemplars:]
		}
		t.recompute()
		s.ix.remove(from)
	} else {
		s.ix.built = false
	}
	delete(s.dirty, from)
	return nil
}

func mergeTx(ctx context.Context, x execer, from, into string) error {
	for _, q := range []string{
		`UPDATE faces SET person_id = ? WHERE person_id = ?`,
	} {
		if _, err := x.ExecContext(ctx, q, into, from); err != nil {
			return err
		}
	}
	for _, q := range []string{
		`DELETE FROM rejections WHERE person_id = ?`,
		`DELETE FROM people WHERE id = ?`,
	} {
		if _, err := x.ExecContext(ctx, q, from); err != nil {
			return err
		}
	}
	return nil
}

// ---- What a user may see ------------------------------------------------------------------------------------------

// Person is a person as a user sees it: only the faces and photos in folders the user may read are counted.
type Person struct {
	ID        string
	Name      string // "" when nobody has named the person yet
	Faces     int
	Photos    int
	CoverFace string
	Scope     string
}

// PeopleQuery says which people to list.
type PeopleQuery struct {
	// Filter is "" or "all" (the people with a name, and the groups of at least MinPhotos photos), "named" or "unnamed".
	Filter    string
	MinPhotos int // default 3
	Limit     int // default 100, at most 500
	Offset    int
}

func (s *Service) listPeople(ctx context.Context, readable []string, one string, q PeopleQuery) ([]Person, error) {
	if len(readable) == 0 {
		return nil, nil
	}
	in, args := inList(readable)
	where := `f.folder_id IN ` + in + ` AND f.state != '` + StateIgnored + `'`
	if one != "" {
		where += ` AND p.id = ?`
		args = append(args, one)
	}
	having := ""
	minPhotos := q.MinPhotos
	if minPhotos <= 0 {
		minPhotos = 3
	}
	if one == "" {
		switch q.Filter {
		case "named":
			having = `HAVING p.name IS NOT NULL`
		case "unnamed":
			having = `HAVING p.name IS NULL AND COUNT(DISTINCT f.photo_id) >= ` + strconv.Itoa(minPhotos)
		default:
			having = `HAVING p.name IS NOT NULL OR COUNT(DISTINCT f.photo_id) >= ` + strconv.Itoa(minPhotos)
		}
	}
	limit := q.Limit
	if limit <= 0 || limit > 501 { // 500 for the caller, and one more to see whether there is a next page
		limit = 100
	}
	coverIn, coverArgs := inList(readable)
	all := append(append([]any{}, coverArgs...), args...)
	all = append(all, limit, max(0, q.Offset))
	query := `
SELECT p.id, COALESCE(p.name, ''), p.scope, COUNT(*), COUNT(DISTINCT f.photo_id),
  (SELECT c.id FROM faces c WHERE c.person_id = p.id AND c.folder_id IN ` + coverIn + ` AND c.state != '` + StateIgnored + `'
   ORDER BY (c.state = '` + StateConfirmed + `') DESC, c.score * MIN(c.size_px, 400.0) DESC, c.id LIMIT 1)
FROM people p JOIN faces f ON f.person_id = p.id
WHERE ` + where + `
GROUP BY p.id ` + having + `
ORDER BY (p.name IS NULL), COUNT(DISTINCT f.photo_id) DESC, p.id
LIMIT ? OFFSET ?`
	rows, err := s.db.db.QueryContext(ctx, query, all...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Person
	for rows.Next() {
		var p Person
		var cover sql.NullString
		if err := rows.Scan(&p.ID, &p.Name, &p.Scope, &p.Faces, &p.Photos, &cover); err != nil {
			return nil, err
		}
		p.CoverFace = cover.String
		out = append(out, p)
	}
	return out, rows.Err()
}

// People lists the people that the user can see.
func (s *Service) People(ctx context.Context, readable []string, q PeopleQuery) ([]Person, error) {
	return s.listPeople(ctx, readable, "", q)
}

// Person returns one person, or ErrNotFound when the user can see none of the person's photos.
func (s *Service) Person(ctx context.Context, readable []string, id string) (Person, error) {
	got, err := s.listPeople(ctx, readable, id, PeopleQuery{Limit: 1})
	if err != nil {
		return Person{}, err
	}
	if len(got) == 0 {
		return Person{}, ErrNotFound
	}
	return got[0], nil
}

// PhotoRef is a photo that a person is in.
type PhotoRef struct {
	ID      string
	TakenAt time.Time
}

// PersonPhotos lists the photos of a person that the user may read, newest first, one page at a time. The cursor is the
// one of the page before ("" for the first); the next cursor is "" at the end.
func (s *Service) PersonPhotos(ctx context.Context, readable []string, id, cursor string, limit int) ([]PhotoRef, string, error) {
	if _, err := s.Person(ctx, readable, id); err != nil {
		return nil, "", err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	in, args := inList(readable)
	args = append([]any{id}, args...)
	where := `person_id = ? AND folder_id IN ` + in + ` AND state != '` + StateIgnored + `'`
	having := ""
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return nil, "", errors.New("bad cursor")
		}
		at, photo, ok := strings.Cut(string(raw), "|")
		n, perr := strconv.ParseInt(at, 10, 64)
		if !ok || perr != nil || photo == "" {
			return nil, "", errors.New("bad cursor")
		}
		having = `HAVING (MAX(taken_at) < ? OR (MAX(taken_at) = ? AND photo_id < ?))`
		args = append(args, n, n, photo)
	}
	args = append(args, limit+1)
	rows, err := s.db.db.QueryContext(ctx,
		`SELECT photo_id, MAX(taken_at) FROM faces WHERE `+where+` GROUP BY photo_id `+having+` ORDER BY MAX(taken_at) DESC, photo_id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []PhotoRef
	for rows.Next() {
		var p PhotoRef
		var at int64
		if err := rows.Scan(&p.ID, &at); err != nil {
			return nil, "", err
		}
		p.TakenAt = time.Unix(at, 0).UTC()
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[len(out)-1]
		next = base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(last.TakenAt.Unix(), 10) + "|" + last.ID))
	}
	return out, next, nil
}

// FaceRef is one face of a person, as the user sees it.
type FaceRef struct {
	ID        string
	PhotoID   string
	Confirmed bool // a user has said that the face is this person
}

// PersonFaces lists the faces of a person that the user may see, the confirmed and the clearest first, a page at a time
// (limit at most 500). It is for taking a wrong face out of a person.
func (s *Service) PersonFaces(ctx context.Context, readable []string, id string, offset, limit int) ([]FaceRef, error) {
	if _, err := s.Person(ctx, readable, id); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 501 { // 500 for the caller, and one more to see whether there is a next page
		limit = 100
	}
	in, args := inList(readable)
	args = append([]any{id}, args...)
	args = append(args, limit, max(0, offset))
	rows, err := s.db.db.QueryContext(ctx, `
SELECT id, photo_id, state FROM faces WHERE person_id = ? AND folder_id IN `+in+` AND state != '`+StateIgnored+`'
ORDER BY (state = '`+StateConfirmed+`') DESC, score * MIN(size_px, 400.0) DESC, id LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FaceRef
	for rows.Next() {
		var f FaceRef
		var state string
		if err := rows.Scan(&f.ID, &f.PhotoID, &state); err != nil {
			return nil, err
		}
		f.Confirmed = state == StateConfirmed
		out = append(out, f)
	}
	return out, rows.Err()
}

func inReadable(readable []string, folderID string) bool {
	for _, id := range readable {
		if id == folderID {
			return true
		}
	}
	return false
}

// VisibleFace returns a face, or ErrNotFound when it lies in a folder that the user may not read (or the face was ignored).
func (s *Service) VisibleFace(ctx context.Context, readable []string, id string) (Face, error) {
	f, err := s.db.Face(ctx, id)
	if err != nil {
		return Face{}, err
	}
	if !inReadable(readable, f.FolderID) || f.State == StateIgnored {
		return Face{}, ErrNotFound
	}
	return f, nil
}

// ---- Face training -----------------------------------------------------------------------------------------------

// Suggestion is a named person that a group of faces looks like.
type Suggestion struct {
	PersonID   string
	Name       string
	Similarity float32
}

// TrainingItem is a group of faces that nobody has named, to be asked about.
type TrainingItem struct {
	PersonID string
	Faces    []string // the best faces of the group, as the user sees them
	FaceCnt  int
	Photos   int
	Suggest  []Suggestion
}

const sampleFaces = 5

// skipFor is how long a group that was skipped is left alone.
const skipFor = 24 * time.Hour

func (s *Service) sampleOf(ctx context.Context, readable []string, personID string, n int) ([]string, error) {
	in, args := inList(readable)
	args = append([]any{personID}, args...)
	args = append(args, n)
	rows, err := s.db.db.QueryContext(ctx, `
SELECT id FROM faces WHERE person_id = ? AND folder_id IN `+in+` AND state != '`+StateIgnored+`'
ORDER BY (state = '`+StateConfirmed+`') DESC, score * MIN(size_px, 400.0) DESC, id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Training lists the groups that nobody has named yet and that the user can see, the biggest first (one answer then
// names the most faces), each with the people it looks like.
func (s *Service) Training(ctx context.Context, readable []string, limit int) ([]TrainingItem, error) {
	if len(readable) == 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 20 {
		limit = 5
	}
	in, args := inList(readable)
	args = append(args, s.now().Add(-skipFor).Unix(), limit)
	rows, err := s.db.db.QueryContext(ctx, `
SELECT p.id, COUNT(*), COUNT(DISTINCT f.photo_id)
FROM people p JOIN faces f ON f.person_id = p.id
WHERE p.name IS NULL AND f.folder_id IN `+in+` AND f.state != '`+StateIgnored+`' AND p.skipped_at < ?
GROUP BY p.id ORDER BY COUNT(*) DESC, MAX(f.score) DESC, p.id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	var items []TrainingItem
	for rows.Next() {
		var it TrainingItem
		if err := rows.Scan(&it.PersonID, &it.FaceCnt, &it.Photos); err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureIndex(ctx); err != nil {
		return nil, err
	}
	for i := range items {
		it := &items[i]
		if it.Faces, err = s.sampleOf(ctx, readable, it.PersonID, sampleFaces); err != nil {
			return nil, err
		}
		g := s.ix.profiles[it.PersonID]
		if g == nil {
			continue
		}
		var visible func(string) bool
		visible = func(pid string) bool {
			var n int
			in2, args2 := inList(readable)
			args2 = append([]any{pid}, args2...)
			err := s.db.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM faces WHERE person_id = ? AND folder_id IN `+in2+` AND state != '`+StateIgnored+`'`, args2...).Scan(&n)
			if err != nil || n == 0 {
				return false
			}
			rej, err := s.pairRejected(ctx, it.PersonID, pid)
			return err == nil && !rej
		}
		for _, m := range s.ix.similarTo(g.scope, g, suggestThreshold, 3, visible) {
			var name string
			if err := s.db.db.QueryRowContext(ctx, `SELECT COALESCE(name, '') FROM people WHERE id = ?`, m.ID).Scan(&name); err != nil {
				return nil, err
			}
			it.Suggest = append(it.Suggest, Suggestion{PersonID: m.ID, Name: name, Similarity: m.Score})
		}
	}
	return items, nil
}

// cleanName makes a name tidy: no leading, trailing or repeated spaces, no control characters, at most 80 characters.
func cleanName(name string) (string, error) {
	var b strings.Builder
	space := false
	for _, r := range strings.TrimSpace(name) {
		switch {
		case unicode.IsControl(r):
			return "", ErrBadName
		case unicode.IsSpace(r):
			space = true
		default:
			if space {
				b.WriteByte(' ')
				space = false
			}
			b.WriteRune(r)
		}
	}
	out := b.String()
	if out == "" || len([]rune(out)) > 80 {
		return "", ErrBadName
	}
	return out, nil
}

// visiblePerson checks that the user sees the person, and returns its scope.
func (s *Service) visiblePerson(ctx context.Context, readable []string, id string) (Person, error) {
	p, err := s.Person(ctx, readable, id)
	return p, err
}

// confirmSample marks the best faces of a person that the user can see as confirmed: the user has looked at them and
// said who it is. They are what the person's profile is made of from then on.
func (s *Service) confirmSample(ctx context.Context, tx execer, readable []string, personID string) error {
	ids, err := s.sampleOf(ctx, readable, personID, sampleFaces)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE faces SET state = ? WHERE id = ? AND state = ?`, StateConfirmed, id, StateAuto); err != nil {
			return err
		}
	}
	return nil
}

// NameResult says what naming a person did.
type NameResult struct {
	PersonID   string // the person that now has the name: the one asked for, or the one that it was joined with
	MergedInto string // set when a person with that name already existed and the two became one
}

// Name gives a person (or a group of faces) a name. When another person that the user can see already has the same
// name (capital letters do not count), the two become one. Every face that was shown to the user is confirmed, and the
// groups that look like the named person are joined with it.
func (s *Service) Name(ctx context.Context, readable []string, user, personID, name string) (NameResult, error) {
	clean, err := cleanName(name)
	if err != nil {
		return NameResult{}, err
	}
	p, err := s.visiblePerson(ctx, readable, personID)
	if err != nil {
		return NameResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureIndex(ctx); err != nil {
		return NameResult{}, err
	}

	// Is there a person with this name that the user can see, in the same scope?
	in, args := inList(readable)
	args = append([]any{p.Scope, strings.ToLower(clean), personID}, args...)
	var other string
	err = s.db.db.QueryRowContext(ctx, `
SELECT p.id FROM people p WHERE p.scope = ? AND LOWER(p.name) = ? AND p.id != ?
  AND EXISTS (SELECT 1 FROM faces f WHERE f.person_id = p.id AND f.folder_id IN `+in+` AND f.state != '`+StateIgnored+`')
ORDER BY p.created_at, p.id LIMIT 1`, args...).Scan(&other)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return NameResult{}, err
	}

	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return NameResult{}, err
	}
	defer tx.Rollback()
	if err := s.confirmSample(ctx, tx, readable, personID); err != nil {
		return NameResult{}, err
	}
	res := NameResult{PersonID: personID}
	if other == "" {
		if _, err := tx.ExecContext(ctx, `UPDATE people SET name = ? WHERE id = ?`, clean, personID); err != nil {
			return NameResult{}, err
		}
	} else {
		if err := mergeTx(ctx, tx, personID, other); err != nil {
			return NameResult{}, err
		}
		res = NameResult{PersonID: other, MergedInto: other}
	}
	if err := s.db.log(ctx, tx, user, "name", "", res.PersonID, ""); err != nil {
		return NameResult{}, err
	}
	if err := tx.Commit(); err != nil {
		s.ix.built = false
		return NameResult{}, err
	}
	s.ix.built = false // the profiles are made again from what the user confirmed
	if err := s.learnLocked(ctx, p.Scope); err != nil {
		return res, err
	}
	return res, nil
}

// Merge makes two people one: the faces of from go to into, which keeps its name.
func (s *Service) Merge(ctx context.Context, readable []string, user, from, into string) error {
	if from == into {
		return nil
	}
	a, err := s.visiblePerson(ctx, readable, from)
	if err != nil {
		return err
	}
	b, err := s.visiblePerson(ctx, readable, into)
	if err != nil {
		return err
	}
	if a.Scope != b.Scope {
		return ErrOtherScope
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.confirmSample(ctx, tx, readable, from); err != nil {
		return err
	}
	if err := mergeTx(ctx, tx, from, into); err != nil {
		return err
	}
	if err := s.db.log(ctx, tx, user, "merge", "", into, from); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.ix.built = false
	return s.learnLocked(ctx, a.Scope)
}

// Reject says that a group of faces is not a named person: none of its faces will be placed in that person again.
func (s *Service) Reject(ctx context.Context, readable []string, user, groupID, personID string) error {
	if _, err := s.visiblePerson(ctx, readable, groupID); err != nil {
		return err
	}
	var exists int
	if err := s.db.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM people WHERE id = ?`, personID).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO rejections(face_id, person_id) SELECT id, ? FROM faces WHERE person_id = ?`, personID, groupID); err != nil {
		return err
	}
	if err := s.db.log(ctx, tx, user, "reject", "", personID, groupID); err != nil {
		return err
	}
	return tx.Commit()
}

// Skip leaves a group alone for a day: the user does not know who it is.
func (s *Service) Skip(ctx context.Context, readable []string, groupID string) error {
	if _, err := s.visiblePerson(ctx, readable, groupID); err != nil {
		return err
	}
	_, err := s.db.db.ExecContext(ctx, `UPDATE people SET skipped_at = ? WHERE id = ?`, s.now().Unix(), groupID)
	return err
}

// Unassign takes a face out of the person it is in: it is not that person. The face is placed again, in the most alike
// person that it was not taken out of, or in a group of its own.
func (s *Service) Unassign(ctx context.Context, readable []string, user, faceID string) error {
	f, err := s.VisibleFace(ctx, readable, faceID)
	if err != nil {
		return err
	}
	if f.PersonID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureIndex(ctx); err != nil {
		return err
	}
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO rejections(face_id, person_id) VALUES(?, ?)`, f.ID, f.PersonID); err != nil {
		return err
	}
	rej, err := rejectedPeople(ctx, tx, f.ID)
	if err != nil {
		return err
	}
	// The face leaves the profiles before it is compared again, so it does not find the person that it came from.
	s.ix.built = false
	if _, err := tx.ExecContext(ctx, `UPDATE faces SET person_id = NULL, state = ? WHERE id = ?`, StateAuto, f.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := s.ensureIndex(ctx); err != nil {
		return err
	}
	tx2, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx2.Rollback()
	target, sc := s.ix.best(f.Scope, &f.Emb, rej)
	if target != "" && sc >= joinThreshold {
		s.ix.profiles[target].add(&f.Emb, false)
	} else {
		target = newID()
		if _, err := tx2.ExecContext(ctx, `INSERT INTO people(id, scope, created_at) VALUES(?, ?, ?)`, target, f.Scope, s.now().Unix()); err != nil {
			return err
		}
		p := &profile{id: target, scope: f.Scope}
		p.add(&f.Emb, false)
		s.ix.put(p)
	}
	if _, err := tx2.ExecContext(ctx, `UPDATE faces SET person_id = ? WHERE id = ?`, target, f.ID); err != nil {
		s.ix.built = false
		return err
	}
	if err := deleteEmptyPeople(ctx, tx2); err != nil {
		return err
	}
	if err := s.db.log(ctx, tx2, user, "unassign", f.ID, f.PersonID, ""); err != nil {
		return err
	}
	if err := tx2.Commit(); err != nil {
		s.ix.built = false
		return err
	}
	s.ix.built = false // the person that the face left may be empty now
	return nil
}

// Ignore says that something is not a face (or is not to be looked at): it leaves every list and every profile.
func (s *Service) Ignore(ctx context.Context, readable []string, user, faceID string) error {
	f, err := s.VisibleFace(ctx, readable, faceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE faces SET person_id = NULL, state = ? WHERE id = ?`, StateIgnored, f.ID); err != nil {
		return err
	}
	if err := deleteEmptyPeople(ctx, tx); err != nil {
		return err
	}
	if err := s.db.log(ctx, tx, user, "ignore", f.ID, f.PersonID, ""); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.ix.built = false
	return nil
}

// learnLocked uses what the users have said: every group that nobody has named, and that looks enough like a named person,
// is joined with that person (unless a user said that it is not). It must be called with s.mu held.
func (s *Service) learnLocked(ctx context.Context, scope string) error {
	if err := s.ensureIndex(ctx); err != nil {
		return err
	}
	rejected := map[[2]string]bool{}
	rows, err := s.db.db.QueryContext(ctx, `
SELECT DISTINCT f.person_id, r.person_id FROM rejections r JOIN faces f ON f.id = r.face_id
WHERE f.scope = ? AND f.person_id IS NOT NULL`, scope)
	if err != nil {
		return err
	}
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			rows.Close()
			return err
		}
		rejected[[2]string{a, b}] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for gid, g := range s.ix.byScope[scope] {
		if g.named || g.confirmed+g.auto == 0 {
			continue
		}
		var bestID string
		var best float32 = joinThreshold
		for pid, p := range s.ix.byScope[scope] {
			if !p.named || p.confirmed == 0 || rejected[[2]string{gid, pid}] {
				continue
			}
			if sc := p.score(&g.mean); sc >= best {
				bestID, best = pid, sc
			}
		}
		if bestID != "" {
			if err := s.mergeInto(ctx, gid, bestID); err != nil {
				return fmt.Errorf("learning from the answers: %w", err)
			}
		}
	}
	return nil
}

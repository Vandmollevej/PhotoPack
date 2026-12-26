package people

import (
	"context"
	"math"
	"sort"

	"github.com/Vandmollevej/PhotoPack/server/internal/facecv"
)

// How alike two faces must be (the cosine of their descriptions: 1 is the same, about 0 is unrelated). They are first
// guesses, made from the numbers that the makers of the model give (OpenCV's demo says 0.363 for "the same person"), and
// from the wish to rather leave two groups apart than to put two people in one: the user joins groups in Face training
// with one tap, but has to find the wrong face in a group to take it out. They must be tuned on real photos.
const (
	// joinThreshold is how alike a new face and the profile of a person must be for the face to be placed in that person.
	joinThreshold = 0.50
	// suggestThreshold is how alike a group and a named person must be for Face training to ask "is this ...?".
	suggestThreshold = 0.36
	// mergeThreshold is how alike two groups must be to become one without asking.
	mergeThreshold = 0.62
	// maxExemplars is how many confirmed faces of a person are kept in memory to compare with.
	maxExemplars = 24
	// exemplarMargin: a face that is this much more alike one confirmed face than the profile limit still joins.
	exemplarMargin = 0.0
)

type vec = [facecv.EmbeddingSize]float32

// profile is what a person looks like to the program: the mean of the confirmed faces of the person, or the mean of all
// faces of a group that nobody has named yet.
type profile struct {
	id        string
	scope     string
	named     bool
	confirmed int // confirmed faces
	auto      int // faces that the program placed
	sumConf   [facecv.EmbeddingSize]float64
	sumAuto   [facecv.EmbeddingSize]float64
	mean      vec // the unit vector of the profile (derived)
	exemplars []vec
}

func (p *profile) recompute() {
	src := &p.sumAuto
	if p.confirmed > 0 {
		src = &p.sumConf
	} else if p.auto == 0 {
		p.mean = vec{}
		return
	}
	var n float64
	for _, v := range src {
		n += v * v
	}
	if n == 0 {
		p.mean = vec{}
		return
	}
	inv := 1 / math.Sqrt(n)
	for i, v := range src {
		p.mean[i] = float32(v * inv)
	}
}

func (p *profile) add(e *vec, confirmed bool) {
	if confirmed {
		for i, v := range e {
			p.sumConf[i] += float64(v)
		}
		p.confirmed++
		p.exemplars = append(p.exemplars, *e)
		if len(p.exemplars) > maxExemplars {
			p.exemplars = p.exemplars[len(p.exemplars)-maxExemplars:]
		}
	} else {
		for i, v := range e {
			p.sumAuto[i] += float64(v)
		}
		p.auto++
	}
	p.recompute()
}

// score tells how alike a face and this person are. A person with confirmed faces also counts the confirmed face that is
// most like it, so a person who looks different in different photos (a child at two ages) is still found.
func (p *profile) score(e *vec) float32 {
	s := facecv.Similarity(e, &p.mean)
	if p.confirmed > 0 {
		for i := range p.exemplars {
			if x := facecv.Similarity(e, &p.exemplars[i]) - exemplarMargin; x > s {
				s = x
			}
		}
	}
	return s
}

// index holds a profile of every person, by scope, so a new face can be compared with all people at once without reading
// the database. It is built from the database when it is first needed and after every change that is not made by it.
type index struct {
	built    bool
	profiles map[string]*profile            // by person id
	byScope  map[string]map[string]*profile // scope, then person id
}

func newIndex() *index {
	return &index{profiles: map[string]*profile{}, byScope: map[string]map[string]*profile{}}
}

func (ix *index) put(p *profile) {
	ix.profiles[p.id] = p
	m := ix.byScope[p.scope]
	if m == nil {
		m = map[string]*profile{}
		ix.byScope[p.scope] = m
	}
	m[p.id] = p
}

func (ix *index) remove(id string) {
	p := ix.profiles[id]
	if p == nil {
		return
	}
	delete(ix.profiles, id)
	delete(ix.byScope[p.scope], id)
}

// build reads every person and every placed face.
func (ix *index) build(ctx context.Context, d *DB) error {
	fresh := newIndex()
	rows, err := d.db.QueryContext(ctx, `SELECT id, scope, name IS NOT NULL FROM people`)
	if err != nil {
		return err
	}
	for rows.Next() {
		p := &profile{}
		if err := rows.Scan(&p.id, &p.scope, &p.named); err != nil {
			rows.Close()
			return err
		}
		fresh.put(p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	faces, err := d.db.QueryContext(ctx, `SELECT person_id, state, emb FROM faces WHERE person_id IS NOT NULL AND state != ?`, StateIgnored)
	if err != nil {
		return err
	}
	defer faces.Close()
	for faces.Next() {
		var id, state string
		var raw []byte
		if err := faces.Scan(&id, &state, &raw); err != nil {
			return err
		}
		p := fresh.profiles[id]
		if p == nil {
			continue
		}
		e, err := decodeEmb(raw)
		if err != nil {
			return err
		}
		p.add(&e, state == StateConfirmed)
	}
	if err := faces.Err(); err != nil {
		return err
	}
	*ix = *fresh
	ix.built = true
	return nil
}

// best finds the person in a scope that a face is most like, leaving out the people that are not allowed (the user has
// said that the face is not that person).
func (ix *index) best(scope string, e *vec, not map[string]bool) (id string, score float32) {
	score = -2
	for pid, p := range ix.byScope[scope] {
		if not[pid] || (p.confirmed == 0 && p.auto == 0) {
			continue
		}
		if s := p.score(e); s > score || (s == score && pid < id) {
			id, score = pid, s
		}
	}
	return id, score
}

// match is a person and how alike.
type match struct {
	ID    string
	Score float32
}

// similarTo lists the named people of a scope that a group is most like (at least min), best first, at most limit.
func (ix *index) similarTo(scope string, g *profile, min float32, limit int, allowed func(string) bool) []match {
	var out []match
	for pid, p := range ix.byScope[scope] {
		if pid == g.id || !p.named || p.confirmed+p.auto == 0 || !allowed(pid) {
			continue
		}
		if s := p.score(&g.mean); s >= min {
			out = append(out, match{pid, s})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// rejectedPeople lists the people that a face must never be placed in.
func rejectedPeople(ctx context.Context, x execer, faceID string) (map[string]bool, error) {
	rows, err := x.QueryContext(ctx, `SELECT person_id FROM rejections WHERE face_id = ?`, faceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// placeNew puts a new face in a person: the most alike one if it is alike enough, else a new group. It writes the person
// when a group is made, and updates the profile. The face's own row is written by the caller (with the person returned).
func (ix *index) placeNew(ctx context.Context, x execer, f *Face, now int64) (string, error) {
	id, s := ix.best(f.Scope, &f.Emb, nil)
	if id != "" && s >= joinThreshold {
		// Only a group that nobody has named grows by what the program places in it: the profile of a person that users have
		// confirmed is made of what they confirmed.
		ix.profiles[id].add(&f.Emb, false)
		return id, nil
	}
	id = newID()
	if _, err := x.ExecContext(ctx, `INSERT INTO people(id, scope, created_at) VALUES(?, ?, ?)`, id, f.Scope, now); err != nil {
		return "", err
	}
	p := &profile{id: id, scope: f.Scope}
	p.add(&f.Emb, false)
	ix.put(p)
	return id, nil
}

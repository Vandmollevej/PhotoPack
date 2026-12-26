package shares

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newService(t *testing.T, o Options) (*Service, *store.Store, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "index.sqlite")
	st, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s, err := New(st.DB(), o)
	if err != nil {
		t.Fatal(err)
	}
	return s, st, file
}

func link(c *clock) Draft {
	return Draft{OwnerID: "anna", OwnerName: "Anna", Kind: KindLink, Title: "t", FolderID: "f", ExpiresAt: c.now().Add(time.Hour)}
}

func TestTokensAreLongRandomAndStoredOnlyAsHash(t *testing.T) {
	c := &clock{time.Now()}
	s, st, file := newService(t, Options{Now: c.now})
	ctx := context.Background()
	seen := map[string]bool{}
	var tokens []string
	for range 20 {
		_, token, err := s.Create(ctx, link(c))
		if err != nil {
			t.Fatal(err)
		}
		_, validator, ok := parseToken(token)
		if !ok || len(validator)*8 < 128 || seen[token] {
			t.Fatalf("weak or repeated token %q", token)
		}
		seen[token] = true
		tokens = append(tokens, token)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	var disk []byte
	for _, name := range []string{file, file + "-wal"} {
		data, err := os.ReadFile(name)
		if err == nil {
			disk = append(disk, data...)
		}
	}
	for _, token := range tokens {
		_, validator, _ := parseToken(token)
		secret := token[selectorLen:]
		if bytes.Contains(disk, []byte(secret)) || bytes.Contains(disk, validator) ||
			bytes.Contains(disk, []byte(base64.StdEncoding.EncodeToString(validator))) {
			t.Fatal("the secret of a link is in the database")
		}
	}
}

func TestOnlyTheWholeRightTokenOpensALink(t *testing.T) {
	c := &clock{time.Now()}
	s, _, _ := newService(t, Options{Now: c.now})
	ctx := context.Background()
	sh, token, err := s.Create(ctx, link(c))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.ByToken(ctx, token); err != nil || got.ID != sh.ID {
		t.Fatalf("the right token: %v", err)
	}
	_, other, _ := s.Create(ctx, link(c))
	changed := []byte(token)
	i := selectorLen + 3
	changed[i] = 'A' + (changed[i]+1)%20
	for _, bad := range []string{"", sh.ID, token[:selectorLen], token + "A", string(changed),
		token[:selectorLen] + other[selectorLen:], strings.Repeat("A", len(token))} {
		if _, err := s.ByToken(ctx, bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q opened something: %v", bad, err)
		}
	}
}

// Secrets must be compared in constant time: this guards against a plain comparison coming back.
func TestSecretsAreComparedInConstantTime(t *testing.T) {
	for file, want := range map[string]string{"token.go": "subtle.ConstantTimeCompare", "password.go": "subtle.ConstantTimeCompare"} {
		src, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(src), want) || strings.Contains(string(src), "bytes.Equal") {
			t.Errorf("%s must compare with %s", file, want)
		}
	}
}

func TestPasswordIsStoredAsASlowSaltedHash(t *testing.T) {
	ctx := context.Background()
	a, err := hashPassword(ctx, "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := hashPassword(ctx, "correct horse")
	if a == b || !strings.HasPrefix(a, "$argon2id$v=19$m=19456,t=2,p=1$") || strings.Contains(a, "correct") {
		t.Fatalf("unexpected hashes %q %q", a, b)
	}
	for password, want := range map[string]bool{"correct horse": true, "correct horsf": false, "": false} {
		if got, err := verifyPassword(ctx, a, password); err != nil || got != want {
			t.Errorf("%q: %v %v", password, got, err)
		}
	}
	if _, err := verifyPassword(ctx, "$argon2id$v=19$m=999999999,t=2,p=1$aaaaaaaaaaa$aaaaaaaaaaaaaaaaaaaaaaaa", "x"); err == nil {
		t.Error("a damaged hash must not be worked on")
	}
}

func TestSharesEndByTimeByStopAndByOneDownload(t *testing.T) {
	c := &clock{time.Now()}
	s, _, _ := newService(t, Options{Now: c.now})
	ctx := context.Background()

	d := link(c)
	d.OneTime = true
	once, _, _ := s.Create(ctx, d)
	var mu sync.Mutex
	var wg sync.WaitGroup
	got := 0
	for range 8 {
		wg.Go(func() {
			ok, err := s.Claim(ctx, once.ID)
			if err != nil {
				t.Error(err)
			}
			if ok {
				mu.Lock()
				got++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	once, _ = s.Get(ctx, once.ID)
	if got != 1 || once.Ended(c.now()) != Used {
		t.Fatalf("one-time: %d downloads, %q", got, once.Ended(c.now()))
	}

	stopped, _, _ := s.Create(ctx, link(c))
	if err := s.Stop(ctx, stopped.ID, Stopped); err != nil {
		t.Fatal(err)
	}
	old, _, _ := s.Create(ctx, link(c))
	c.t = c.t.Add(time.Hour)
	for id, want := range map[string]Reason{stopped.ID: Stopped, old.ID: Expired} {
		sh, _ := s.Get(ctx, id)
		if sh.Ended(c.now()) != want {
			t.Errorf("%q, want %q", sh.Ended(c.now()), want)
		}
		if ok, _ := s.Claim(ctx, id); ok {
			t.Error("an ended share was claimed")
		}
		later := c.now().Add(time.Hour)
		if _, err := s.Update(ctx, id, Change{ExpiresAt: &later}); !errors.Is(err, ErrEnded) {
			t.Errorf("an ended share came back: %v", err)
		}
	}
	c.t = c.t.AddDate(0, 0, 100)
	if err := s.Purge(ctx, c.now().AddDate(0, 0, -90)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, old.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("an old share is kept: %v", err)
	}
}

func TestTheRightToShare(t *testing.T) {
	s, _, _ := newService(t, Options{})
	ctx := context.Background()
	p := WithShareRight(access.Fake{Grants: map[string]map[access.FolderID]access.Rights{
		"writer": {"f": {Read: true, Upload: true}},
		"reader": {"f": {Read: true, Share: true}},
		"blind":  {"f": {}},
	}}, s)
	share := func(id string, groups ...string) bool {
		r, err := p.Rights(ctx, access.User{ID: id, Groups: groups}, "f")
		if err != nil {
			t.Fatal(err)
		}
		return r.Share
	}
	// Nobody named: those who may add photos may share.
	if !share("writer") || share("reader") || share("blind") {
		t.Fatal("default rule")
	}
	if err := s.SetGrant(ctx, "f", Grant{Users: []string{"Reader"}, Groups: []string{"Family"}}); err != nil {
		t.Fatal(err)
	}
	// Somebody named: only they, and never without the right to read.
	if share("writer") || !share("reader") || !share("writer", "family") || share("blind", "family") {
		t.Fatal("named rule")
	}
}

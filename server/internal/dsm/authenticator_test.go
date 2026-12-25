package dsm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
)

// fakeRunner is authenticate.cgi: a session is good when its id is a key of users, and the answer is the user name.
type fakeRunner struct {
	users map[string]string
	calls atomic.Int32
	envs  [][]string
	mu    sync.Mutex
	err   error
	gate  chan struct{}
}

func (f *fakeRunner) Run(ctx context.Context, env []string) (string, error) {
	f.calls.Add(1)
	f.mu.Lock()
	f.envs = append(f.envs, env)
	f.mu.Unlock()
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if f.err != nil {
		return "", f.err
	}
	for _, e := range env {
		if rest, ok := strings.CutPrefix(e, "HTTP_COOKIE=id="); ok {
			return f.users[rest], nil // "" for a session that is not good
		}
	}
	return "", nil
}

func groupsOf(m map[string][]string) GroupLookup {
	return func(name string) ([]string, error) {
		g, ok := m[name]
		if !ok {
			return nil, errors.New("no such user")
		}
		return g, nil
	}
}

func get(cookie string) *http.Request {
	return request("127.0.0.1:50000", cookie, map[string]string{"X-SYNO-TOKEN": "TOKEN-ABCD01", "X-Real-IP": "198.51.100.7"})
}

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func newAuth(run Runner, c *clock) *Authenticator {
	return NewAuthenticator(run, groupsOf(map[string][]string{
		"Peter": {"users", "administrators"},
		"anna":  {"users"},
	}), Options{Now: c.Now})
}

func TestAGoodSessionGivesTheUserAndHisGroups(t *testing.T) {
	run := &fakeRunner{users: map[string]string{"SESSION-PETER": "Peter\n", "SESSION-ANNA": "anna"}}
	a := newAuth(run, &clock{time.Unix(1000, 0)})

	peter, err := a.Authenticate(get("id=SESSION-PETER"))
	if err != nil || peter.ID != "peter" || peter.Name != "Peter" || !peter.Admin || len(peter.Groups) != 2 {
		t.Fatalf("%+v %v", peter, err)
	}
	if peter.Session.SID != "SESSION-PETER" || peter.Session.Token != "TOKEN-ABCD01" || peter.Session.Address != "198.51.100.7" {
		t.Fatalf("the session is passed on: %+v", peter.Session)
	}
	anna, err := a.Authenticate(get("id=SESSION-ANNA"))
	if err != nil || anna.Admin || anna.ID != "anna" {
		t.Fatalf("%+v %v", anna, err)
	}
}

func TestAnAdministratorIsAMemberOfTheAdminGroupAndNothingElse(t *testing.T) {
	run := &fakeRunner{users: map[string]string{"SESSION-ADMIN": "admin", "SESSION-LDAP": "carol"}}
	groups := groupsOf(map[string][]string{"admin": {"users", "Administrators"}})
	a := NewAuthenticator(run, groups, Options{})
	if u, err := a.Authenticate(get("id=SESSION-ADMIN")); err != nil || !u.Admin {
		t.Fatalf("the group name is compared without regard to case: %+v %v", u, err)
	}
	// A user that the NAS has no groups for (from a domain) is a user and not an administrator.
	if u, err := a.Authenticate(get("id=SESSION-LDAP")); err != nil || u.Admin || len(u.Groups) != 0 {
		t.Fatalf("%+v %v", u, err)
	}
	other := NewAuthenticator(run, groups, Options{AdminGroup: "owners"})
	if u, _ := other.Authenticate(get("id=SESSION-ADMIN")); u.Admin {
		t.Fatal("another admin group was set")
	}
}

func TestASessionDsmDoesNotKnowIsNotLoggedIn(t *testing.T) {
	run := &fakeRunner{users: map[string]string{}}
	a := newAuth(run, &clock{time.Unix(1000, 0)})
	if _, err := a.Authenticate(get("id=SESSION-NOBODY")); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("%v", err)
	}
	// An answer that is not a user name is not a login either.
	run.users["SESSION-JUNK"] = "bad\x00name"
	if _, err := a.Authenticate(get("id=SESSION-JUNK")); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("a name with a control character: %v", err)
	}
}

func TestWhatDoesNotLookLikeASessionNeverReachesTheProgram(t *testing.T) {
	run := &fakeRunner{users: map[string]string{"SESSION-PETER": "Peter"}}
	a := newAuth(run, &clock{time.Unix(1000, 0)})
	for _, cookie := range []string{"", "id=short", "id=SESSION PETER", "id=" + strings.Repeat("x", 300)} {
		if _, err := a.Authenticate(get(cookie)); !errors.Is(err, ErrNotLoggedIn) {
			t.Errorf("'%s': %v", cookie, err)
		}
	}
	if n := run.calls.Load(); n != 0 {
		t.Fatalf("the program was run %d times", n)
	}
}

func TestAnAnswerIsBelievedForAWhileAndThenAskedAgain(t *testing.T) {
	run := &fakeRunner{users: map[string]string{"SESSION-PETER": "Peter"}}
	c := &clock{time.Unix(1000, 0)}
	a := newAuth(run, c)
	for i := 0; i < 50; i++ {
		if _, err := a.Authenticate(get("id=SESSION-PETER")); err != nil {
			t.Fatal(err)
		}
	}
	if n := run.calls.Load(); n != 1 {
		t.Fatalf("50 requests in a moment asked %d times", n)
	}
	c.now = c.now.Add(31 * time.Second)
	if _, err := a.Authenticate(get("id=SESSION-PETER")); err != nil {
		t.Fatal(err)
	}
	if n := run.calls.Load(); n != 2 {
		t.Fatalf("after the lifetime it was asked %d times in all", n)
	}
	// A session that has ended is noticed when the answer is old.
	delete(run.users, "SESSION-PETER")
	c.now = c.now.Add(31 * time.Second)
	if _, err := a.Authenticate(get("id=SESSION-PETER")); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("%v", err)
	}
}

func TestARefusalIsRememberedBrieflySoThatGuessingCostsLittle(t *testing.T) {
	run := &fakeRunner{users: map[string]string{}}
	c := &clock{time.Unix(1000, 0)}
	a := newAuth(run, c)
	for i := 0; i < 20; i++ {
		_, _ = a.Authenticate(get("id=SESSION-GUESS"))
	}
	if n := run.calls.Load(); n != 1 {
		t.Fatalf("20 attempts asked %d times", n)
	}
	// And a session that becomes good is found again within seconds.
	run.users["SESSION-GUESS"] = "anna"
	c.now = c.now.Add(6 * time.Second)
	if _, err := a.Authenticate(get("id=SESSION-GUESS")); err != nil {
		t.Fatalf("%v", err)
	}
}

func TestAProgramThatCannotRunIsNotTheCallersFault(t *testing.T) {
	run := &fakeRunner{err: errors.New("fork/exec: permission denied")}
	a := newAuth(run, &clock{time.Unix(1000, 0)})
	if _, err := a.Authenticate(get("id=SESSION-PETER")); !errors.Is(err, access.ErrAuthUnavailable) {
		t.Fatalf("%v", err)
	}
	// It is not remembered as a refusal: when the program works again, the login works.
	run.err = nil
	run.users = map[string]string{"SESSION-PETER": "Peter"}
	if _, err := a.Authenticate(get("id=SESSION-PETER")); err != nil {
		t.Fatalf("%v", err)
	}
}

func TestOnlyAFewProgramsRunAtOnceAndAWaitingRequestCanGiveUp(t *testing.T) {
	run := &fakeRunner{users: map[string]string{}, gate: make(chan struct{})}
	a := NewAuthenticator(run, groupsOf(nil), Options{MaxRunning: 2})
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = a.Authenticate(get(fmt.Sprintf("id=SESSION-NUMBER-%d", i)))
		}()
	}
	for run.calls.Load() < 2 {
		time.Sleep(time.Millisecond)
	}
	// Both places are taken: a third request waits, and stops waiting when it is given up on.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := a.Authenticate(get("id=SESSION-NUMBER-9").WithContext(ctx))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%v", err)
	}
	if n := run.calls.Load(); n != 2 {
		t.Fatalf("the third request started a program: %d", n)
	}
	close(run.gate)
	wg.Wait()
}

func TestTheProgramIsToldTheSessionAndNothingElse(t *testing.T) {
	run := &fakeRunner{users: map[string]string{"SESSION-PETER": "Peter"}}
	a := newAuth(run, &clock{time.Unix(1000, 0)})
	if _, err := a.Authenticate(get("id=SESSION-PETER")); err != nil {
		t.Fatal(err)
	}
	env := strings.Join(run.envs[0], "\n")
	for _, want := range []string{"HTTP_COOKIE=id=SESSION-PETER", "HTTP_X_SYNO_TOKEN=TOKEN-ABCD01", "REMOTE_ADDR=198.51.100.7", "REQUEST_METHOD=GET"} {
		if !strings.Contains(env, want) {
			t.Errorf("%s is missing from\n%s", want, env)
		}
	}
	if strings.Contains(env, "PATH=") || strings.Contains(env, "HOME=") {
		t.Errorf("the environment of the server is not passed on:\n%s", env)
	}
}

func TestTheUserAndHerSessionAreNotPrintedByAccident(t *testing.T) {
	u := access.User{ID: "peter", Name: "Peter", Session: access.Session{SID: "SESSION-PETER", Token: "TOKEN-ABCD01", Address: "198.51.100.7"}}
	for _, text := range []string{fmt.Sprintf("%v", u), fmt.Sprintf("%+v", u), fmt.Sprintf("%#v", u), fmt.Sprint(u.Session)} {
		if strings.Contains(text, "SESSION-PETER") || strings.Contains(text, "TOKEN-ABCD01") {
			t.Errorf("the secret was printed: %s", text)
		}
	}
}

// ---- the real program runner, with a made-up authenticate.cgi (a shell script)

func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "authenticate.cgi")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTheRealRunnerGivesTheProgramOnlyTheEnvironmentItIsGiven(t *testing.T) {
	t.Setenv("PHOTOPACK_SECRET_FOR_TEST", "must-not-leak")
	p := script(t, `[ "$HTTP_COOKIE" = "id=SESSION-PETER" ] && [ -z "$PHOTOPACK_SECRET_FOR_TEST" ] && echo Peter
exit 0
`)
	out, err := CGIRunner{Path: p}.Run(context.Background(), []string{"HTTP_COOKIE=id=SESSION-PETER"})
	if err != nil || strings.TrimSpace(out) != "Peter" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestAProgramThatSaysNoWithAFailureCodeIsNotLoggedInAndNotAnError(t *testing.T) {
	p := script(t, "exit 1\n")
	out, err := CGIRunner{Path: p}.Run(context.Background(), nil)
	if err != nil || out != "" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestAProgramThatIsNotThereOrPrintsTooMuchOrIsTooSlowIsAnError(t *testing.T) {
	if _, err := (CGIRunner{Path: filepath.Join(t.TempDir(), "nothing-here")}).Run(context.Background(), nil); err == nil {
		t.Fatal("a missing program")
	}
	big := script(t, "head -c 100000 /dev/zero | tr '\\0' 'x'\n")
	if _, err := (CGIRunner{Path: big}).Run(context.Background(), nil); err == nil {
		t.Fatal("too much output")
	}
	slow := script(t, "sleep 30\n")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := (CGIRunner{Path: slow}).Run(ctx, nil); err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("a slow program: %v after %s", err, time.Since(start))
	}
}

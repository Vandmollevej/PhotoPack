package dsm

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"os/user"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
)

// ErrNotLoggedIn means the request has no DSM session, or DSM does not accept the one it has.
var ErrNotLoggedIn = errors.New("not logged in")

const (
	cgiTimeout   = 5 * time.Second
	maxCGIOutput = 4096
)

// Runner runs DSM's authenticate.cgi: the program that DSM's own packages call to find out who is logged in. It prints
// the user name when the session is good, and nothing when it is not.
type Runner interface {
	// Run runs the program with exactly this environment, and returns what it printed. A program that ran but said no
	// is not an error; one that could not run is.
	Run(ctx context.Context, env []string) (string, error)
}

// CGIRunner runs the program at Path.
type CGIRunner struct{ Path string }

// Run implements Runner. The program gets only the variables it is given, not the environment of this server.
func (c CGIRunner) Run(ctx context.Context, env []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, cgiTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Path)
	cmd.Env = env
	// A program that is stopped for being slow may have started others that still hold its output open. Do not wait for them.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil { // it ran out of time (or the caller gave up), and what it printed is not an answer
		return "", ctx.Err()
	}
	if err != nil {
		var exited *exec.ExitError
		if !errors.As(err, &exited) { // it could not be started
			return "", err
		}
		// It ran and left with a non-zero code. Whatever it printed is still what it answered.
	}
	if len(out) > maxCGIOutput {
		return "", errors.New("authenticate.cgi printed too much")
	}
	return string(out), nil
}

// GroupLookup tells the groups of a DSM user, by name.
type GroupLookup func(username string) ([]string, error)

// OSGroups looks the groups up on this NAS, where DSM keeps its local users and groups in the usual files. Users that
// DSM gets from a domain or an LDAP server are not found this way: they get no groups.
func OSGroups(name string) ([]string, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return nil, err
	}
	ids, err := u.GroupIds()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, id := range ids {
		if g, err := user.LookupGroupId(id); err == nil {
			out = append(out, g.Name)
		}
	}
	return out, nil
}

// Options are the settings of an Authenticator. Zero values mean the defaults.
type Options struct {
	// AdminGroup is the group whose members are administrators (default "administrators").
	AdminGroup string
	// Lifetime is how long a login that DSM has accepted is believed without asking again (default 30 seconds).
	Lifetime time.Duration
	// RefusedLifetime is how long a login that DSM has refused is remembered (default 5 seconds).
	RefusedLifetime time.Duration
	// MaxRunning is how many programs may run at the same time (default 4).
	MaxRunning int
	// Now is the clock (default time.Now).
	Now func() time.Time
}

type answer struct {
	user  access.User
	err   error
	until time.Time
}

// Authenticator finds out who a request is from, by asking DSM. It implements httpapi.Authenticator.
type Authenticator struct {
	run    Runner
	groups GroupLookup
	opt    Options
	slots  chan struct{}
	mu     sync.Mutex
	cache  map[string]answer
}

const maxCached = 2048

// NewAuthenticator makes an Authenticator.
func NewAuthenticator(run Runner, groups GroupLookup, o Options) *Authenticator {
	if o.AdminGroup == "" {
		o.AdminGroup = "administrators"
	}
	if o.Lifetime <= 0 {
		o.Lifetime = 30 * time.Second
	}
	if o.RefusedLifetime <= 0 {
		o.RefusedLifetime = 5 * time.Second
	}
	if o.MaxRunning <= 0 {
		o.MaxRunning = 4
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Authenticator{run: run, groups: groups, opt: o, slots: make(chan struct{}, o.MaxRunning), cache: map[string]answer{}}
}

// Authenticate implements httpapi.Authenticator. A request without a session that looks like DSM's is refused without
// asking anyone, and so is one whose answer is still fresh: a photo grid asks for dozens of pictures a second.
func (a *Authenticator) Authenticate(r *http.Request) (access.User, error) {
	creds, ok := CredentialsFrom(r)
	if !ok {
		return access.User{}, ErrNotLoggedIn
	}
	key := creds.SID + "\x00" + creds.Token + "\x00" + creds.Address
	if hit, ok := a.cached(key); ok {
		return hit.user, hit.err
	}

	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	case <-r.Context().Done():
		return access.User{}, r.Context().Err()
	}
	out, err := a.run.Run(r.Context(), cgiEnv(creds))
	if err != nil {
		if r.Context().Err() != nil {
			return access.User{}, r.Context().Err()
		}
		return access.User{}, access.ErrAuthUnavailable
	}
	name := strings.TrimSpace(strings.SplitN(strings.TrimSpace(out), "\n", 2)[0])
	if !validUserName(name) {
		a.remember(key, answer{err: ErrNotLoggedIn}, a.opt.RefusedLifetime)
		return access.User{}, ErrNotLoggedIn
	}
	groups, _ := a.groups(name)
	u := access.User{ID: strings.ToLower(name), Name: name, Groups: groups, Session: creds}
	for _, g := range groups {
		if strings.EqualFold(g, a.opt.AdminGroup) {
			u.Admin = true
		}
	}
	a.remember(key, answer{user: u}, a.opt.Lifetime)
	return u, nil
}

func (a *Authenticator) cached(key string) (answer, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	hit, ok := a.cache[key]
	if !ok {
		return answer{}, false
	}
	if !a.opt.Now().Before(hit.until) {
		delete(a.cache, key)
		return answer{}, false
	}
	return hit, true
}

func (a *Authenticator) remember(key string, ans answer, lifetime time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.opt.Now()
	if len(a.cache) >= maxCached {
		for k, v := range a.cache {
			if !now.Before(v.until) {
				delete(a.cache, k)
			}
		}
		if len(a.cache) >= maxCached {
			a.cache = map[string]answer{}
		}
	}
	ans.until = now.Add(lifetime)
	a.cache[key] = ans
}

func validUserName(s string) bool {
	if s == "" || len(s) > 256 {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// cgiEnv is what authenticate.cgi is told about the request, in the way DSM's web server tells its CGI programs. The
// values come from the session, which has been checked, and from the address of the phone.
func cgiEnv(c access.Session) []string {
	env := []string{
		"GATEWAY_INTERFACE=CGI/1.1",
		"SERVER_PROTOCOL=HTTP/1.1",
		"REQUEST_METHOD=GET",
		"HTTPS=on",
		"SERVER_ADDR=127.0.0.1",
		"REMOTE_ADDR=" + c.Address,
		"HTTP_COOKIE=" + cookieName + "=" + c.SID,
	}
	if c.Token != "" {
		env = append(env, "HTTP_X_SYNO_TOKEN="+c.Token)
	}
	return env
}

package dsm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// FolderLookup finds an attached folder. *store.Store is one.
type FolderLookup interface {
	Folder(ctx context.Context, id string) (store.Folder, error)
}

// FileStationOptions are the settings of a FileStation. Zero values mean the defaults.
type FileStationOptions struct {
	// Lifetime is how long an answer from DSM is believed (default 15 seconds). A grid of pictures asks for the same
	// folder dozens of times a second.
	Lifetime time.Duration
	// Client is the HTTP client (default: one with a 5 second limit that does not follow redirects).
	Client *http.Client
	// Now is the clock (default time.Now).
	Now func() time.Time
}

type rightsAnswer struct {
	rights access.Rights
	until  time.Time
}

// FileStation tells what a user may do in a folder by asking DSM's File Station API with the user's own session. DSM
// answers with the rights of the logged-in user (Synology's File Station API guide: "a logged-in user has a privilege
// to ..."), so the rights are the ones of the Shared Folder, the same as in File Station. It implements access.Provider.
//
// It fails closed: what it cannot confirm is no right. A session that DSM does not accept, a folder that DSM does not show
// to the user, and a folder whose real path is not the one that was asked for, all give no rights at all, which hides the
// folder. Only a DSM that cannot be reached at all is an error, so that a broken setup is not mistaken for a hidden folder.
type FileStation struct {
	base    string
	folders FolderLookup
	opt     FileStationOptions
	mu      sync.Mutex
	cache   map[string]rightsAnswer
}

// NewFileStation makes a FileStation that asks DSM at baseURL, which is this NAS (for example http://127.0.0.1:5000).
func NewFileStation(baseURL string, folders FolderLookup, o FileStationOptions) *FileStation {
	if o.Lifetime <= 0 {
		o.Lifetime = 15 * time.Second
	}
	if o.Client == nil {
		o.Client = &http.Client{
			Timeout:       5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &FileStation{base: strings.TrimSuffix(baseURL, "/"), folders: folders, opt: o, cache: map[string]rightsAnswer{}}
}

// Rights implements access.Provider. Share is never given here: DSM has no such right, and PhotoPack's own is not built.
func (p *FileStation) Rights(ctx context.Context, u access.User, id access.FolderID) (access.Rights, error) {
	if u.Session.SID == "" {
		return access.Rights{}, nil
	}
	key := u.Session.SID + "\x00" + string(id)
	if hit, ok := p.cached(key); ok {
		return hit, nil
	}
	folder, err := p.folders.Folder(ctx, string(id))
	if errors.Is(err, store.ErrNotFound) {
		return access.Rights{}, nil
	}
	if err != nil {
		return access.Rights{}, err
	}
	virtual, ok := fileStationPath(folder.RootPath)
	if !ok {
		return access.Rights{}, nil
	}
	rights, err := p.ask(ctx, u.Session, virtual, folder.RootPath)
	if err != nil {
		return access.Rights{}, err
	}
	p.remember(key, rights)
	return rights, nil
}

func (p *FileStation) cached(key string) (access.Rights, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	hit, ok := p.cache[key]
	if !ok {
		return access.Rights{}, false
	}
	if !p.opt.Now().Before(hit.until) {
		delete(p.cache, key)
		return access.Rights{}, false
	}
	return hit.rights, true
}

func (p *FileStation) remember(key string, r access.Rights) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.opt.Now()
	if len(p.cache) >= maxCached {
		for k, v := range p.cache {
			if !now.Before(v.until) {
				delete(p.cache, k)
			}
		}
		if len(p.cache) >= maxCached {
			p.cache = map[string]rightsAnswer{}
		}
	}
	p.cache[key] = rightsAnswer{rights: r, until: now.Add(p.opt.Lifetime)}
}

var volumePath = regexp.MustCompile(`^/volume[0-9]+(/.+)$`)

// fileStationPath turns the real path of a folder (/volume1/photo/2024) into the path File Station knows it by (/photo/2024).
func fileStationPath(realPath string) (string, bool) {
	clean := path.Clean(filepath.ToSlash(realPath))
	m := volumePath.FindStringSubmatch(clean)
	if m == nil {
		return "", false
	}
	return m[1], true
}

type permAnswer struct {
	Success bool `json:"success"`
	Error   struct {
		Code int `json:"code"`
	} `json:"error"`
	Data struct {
		Files []struct {
			Code       int `json:"code"`
			Additional struct {
				RealPath string `json:"real_path"`
				Perm     struct {
					ACL struct {
						Append bool `json:"append"`
						Del    bool `json:"del"`
						Exec   bool `json:"exec"`
						Read   bool `json:"read"`
						Write  bool `json:"write"`
					} `json:"acl"`
				} `json:"perm"`
			} `json:"additional"`
		} `json:"files"`
	} `json:"data"`
}

// DSM's answers that mean "this session does not count": no permission, timed out, replaced by another login, not found,
// or from another address. Every other error means that the question itself is wrong.
var sessionErrors = map[int]bool{105: true, 106: true, 107: true, 119: true, 150: true}

func (p *FileStation) ask(ctx context.Context, s access.Session, virtualPath, realPath string) (access.Rights, error) {
	paths, _ := json.Marshal([]string{virtualPath})
	additional, _ := json.Marshal([]string{"real_path", "perm"})
	form := url.Values{
		"api":        {"SYNO.FileStation.List"},
		"version":    {"2"},
		"method":     {"getinfo"},
		"path":       {string(paths)},
		"additional": {string(additional)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.base+"/webapi/entry.cgi", strings.NewReader(form.Encode()))
	if err != nil {
		return access.Rights{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", cookieName+"="+s.SID)
	if s.Token != "" {
		req.Header.Set("X-SYNO-TOKEN", s.Token)
	}
	if s.Address != "" {
		req.Header.Set("X-Real-IP", s.Address)
		req.Header.Set("X-Forwarded-For", s.Address)
	}
	resp, err := p.opt.Client.Do(req)
	if err != nil {
		return access.Rights{}, fmt.Errorf("DSM could not be asked: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return access.Rights{}, fmt.Errorf("DSM answered with HTTP %d", resp.StatusCode)
	}
	var a permAnswer
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&a); err != nil {
		return access.Rights{}, errors.New("DSM answered with something that is not JSON")
	}
	if !a.Success {
		if sessionErrors[a.Error.Code] {
			return access.Rights{}, nil
		}
		return access.Rights{}, fmt.Errorf("DSM answered with error %d", a.Error.Code)
	}
	if len(a.Data.Files) != 1 {
		return access.Rights{}, nil
	}
	f := a.Data.Files[0]
	if f.Code != 0 {
		return access.Rights{}, nil
	}
	// The folder DSM means must be the folder that was attached.
	if path.Clean(f.Additional.RealPath) != path.Clean(filepath.ToSlash(realPath)) {
		return access.Rights{}, nil
	}
	acl := f.Additional.Perm.ACL
	read := acl.Read && acl.Exec
	return access.Rights{
		Read:   read,
		Upload: read && acl.Write && acl.Append,
		Delete: read && acl.Del,
	}, nil
}

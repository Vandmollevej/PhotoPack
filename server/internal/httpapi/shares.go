package httpapi

// The API of sharing (requirements R14, R16, R64). DSM decides what a user may read; PhotoPack's own right to share is
// added on top (package shares). Nobody can share what they cannot read.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
	"github.com/Vandmollevej/PhotoPack/server/internal/shares"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// Directory tells who exists on the NAS.
type Directory interface {
	GroupsOf(user string) ([]string, error)
	GroupExists(group string) bool
}

const (
	maxSharePhotos  = 1000
	maxInvited      = 20
	maxShareUsers   = 50
	minPassword     = 6
	maxPassword     = 128
	defaultLifetime = 7 * 24   // hours
	maxLifetime     = 365 * 24 // hours: every share ends
	maxShareBody    = 1 << 17

	publicURLKey = "share_public_url"
)

func (s *Server) shareRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/shares", s.withShares(s.listShares))
	mux.HandleFunc("POST /api/v1/shares", s.withShares(s.createShare))
	mux.HandleFunc("PATCH /api/v1/shares/{id}", s.withShares(s.changeShare))
	mux.HandleFunc("DELETE /api/v1/shares/{id}", s.withShares(s.endShare))
	mux.HandleFunc("GET /api/v1/shares/{id}/photos", s.withShares(s.sharePhotos))
	mux.HandleFunc("GET /api/v1/shares/{id}/photos/{photo}/thumbnail", s.withShares(s.shareThumbnail))
	mux.HandleFunc("GET /api/v1/shares/{id}/photos/{photo}/original", s.withShares(s.shareOriginal))
	mux.HandleFunc("GET /api/v1/admin/sharing", s.withShares(s.sharingSettings))
	mux.HandleFunc("PUT /api/v1/admin/sharing", s.withShares(s.setPublicURL))
	mux.HandleFunc("PUT /api/v1/admin/sharing/folders/{id}", s.withShares(s.setShareGrant))
	s.publicShareRoutes(mux)
}

func (s *Server) withShares(h userHandler) http.HandlerFunc {
	return s.withUser(func(w http.ResponseWriter, r *http.Request, u access.User) {
		if s.deps.Shares == nil {
			writeError(w, http.StatusServiceUnavailable, "sharing is not configured")
			return
		}
		h(w, r, u)
	})
}

// decodeShareJSON requires the JSON content type, so another web site cannot send these requests with the user's
// cookie without the browser asking first.
func decodeShareJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "send application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxShareBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "the request is not valid JSON of the expected shape")
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "the request has something after the JSON object")
		return false
	}
	return true
}

type shareRequest struct {
	Kind            shares.Kind `json:"kind"`
	FolderID        string      `json:"folder_id"`
	PhotoIDs        []string    `json:"photo_ids"`
	Title           string      `json:"title"`
	ExpiresInHours  *int        `json:"expires_in_hours"`
	Password        string      `json:"password"`
	OneTimeDownload bool        `json:"one_time_download"`
	Recipients      []string    `json:"recipients"`
	UserIDs         []string    `json:"user_ids"`
	Group           string      `json:"group"`
}

type shareOwnerJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type shareJSON struct {
	ID         string         `json:"id"`
	Kind       shares.Kind    `json:"kind"`
	Title      string         `json:"title"`
	FolderID   string         `json:"folder_id,omitempty"`
	ItemCount  int            `json:"item_count"`
	URL        string         `json:"url,omitempty"` // only in the answer that made the link
	CreatedAt  string         `json:"created_at"`
	ExpiresAt  string         `json:"expires_at"`
	State      string         `json:"state"`
	DeadReason shares.Reason  `json:"dead_reason,omitempty"`
	OneTime    bool           `json:"one_time_download"`
	Protected  bool           `json:"password_protected"`
	Recipients []string       `json:"recipients"`
	UserIDs    []string       `json:"user_ids"`
	Groups     []string       `json:"groups"`
	Owner      shareOwnerJSON `json:"owner"`
	Mine       bool           `json:"mine"`
	Downloads  int            `json:"downloads"`
	OpenedAt   string         `json:"opened_at,omitempty"`
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// toShareJSON describes a share. Who else it is shared with, and how it has been used, is only for its owner.
func (s *Server) toShareJSON(ctx context.Context, sh shares.Share, u access.User) (shareJSON, error) {
	n, err := s.deps.Shares.Count(ctx, sh)
	if err != nil {
		return shareJSON{}, err
	}
	out := shareJSON{
		ID: sh.ID, Kind: sh.Kind, Title: sh.Title, ItemCount: n, State: "live",
		CreatedAt: sh.CreatedAt.Format(time.RFC3339), ExpiresAt: sh.ExpiresAt.Format(time.RFC3339),
		OneTime: sh.OneTime, Protected: sh.PasswordHash != "",
		Recipients: []string{}, UserIDs: []string{}, Groups: []string{},
		Owner: shareOwnerJSON{ID: sh.OwnerID, Name: sh.OwnerName}, Mine: sh.OwnerID == u.ID,
	}
	if why := sh.Ended(s.now()); why != "" {
		out.State, out.DeadReason = "dead", why
	}
	if out.Mine {
		out.FolderID = sh.FolderID
		out.Recipients, out.UserIDs, out.Groups = nonNil(sh.Invited), nonNil(sh.Users), nonNil(sh.Groups)
		out.Downloads = sh.Downloads
		if !sh.OpenedAt.IsZero() {
			out.OpenedAt = sh.OpenedAt.Format(time.RFC3339)
		}
	}
	return out, nil
}

func (s *Server) listShares(w http.ResponseWriter, r *http.Request, u access.User) {
	q := r.URL.Query()
	state, scope := q.Get("state"), q.Get("scope")
	if state == "" {
		state = "all"
	}
	if state != "all" && state != "live" && state != "dead" {
		writeError(w, http.StatusBadRequest, "state must be live, dead or all")
		return
	}
	var found []shares.Share
	var err error
	switch scope {
	case "", "mine":
		if found, err = s.deps.Shares.Owned(r.Context(), u.ID); err == nil {
			s.recheckOwner(r.Context(), u, found)
		}
	case "with_me":
		found, err = s.deps.Shares.ReceivedBy(r.Context(), u.ID, u.Groups)
	default:
		writeError(w, http.StatusBadRequest, "scope must be mine or with_me")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list the shares")
		return
	}
	out := []shareJSON{}
	for _, sh := range found {
		if scope == "with_me" {
			// What others no longer share with me is simply gone.
			ok, err := s.deps.Shares.OwnerMayStillShare(r.Context(), sh)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "could not list the shares")
				return
			}
			if !ok || sh.Ended(s.now()) != "" {
				continue
			}
		}
		j, err := s.toShareJSON(r.Context(), sh, u)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not list the shares")
			return
		}
		if state == "all" || j.State == state {
			out = append(out, j)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// recheckOwner asks DSM, now that the owner is here with a session, whether the owner may still share what the working
// shares hold, and stops those that may not be shared any more. A DSM that cannot be asked stops nothing.
func (s *Server) recheckOwner(ctx context.Context, u access.User, found []shares.Share) {
	for i, sh := range found {
		if sh.Ended(s.now()) != "" {
			continue
		}
		folders, err := s.deps.Shares.Folders(ctx, sh)
		if err != nil {
			continue
		}
		for _, f := range folders {
			rights, err := s.deps.Access.Rights(ctx, u, access.FolderID(f))
			if err != nil || (rights.Read && rights.Share) {
				continue
			}
			if s.deps.Shares.Stop(ctx, sh.ID, shares.LostAccess) == nil {
				found[i].RevokedAt, found[i].Revoked = s.now(), shares.LostAccess
			}
			break
		}
	}
}

func cleanNames(in []string, max int) ([]string, bool) {
	var out []string
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if !validName(v) {
			return nil, false
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out, len(out) <= max
}

func validPassword(p string) bool {
	n := utf8.RuneCountInString(p)
	return n >= minPassword && n <= maxPassword
}

// recipients checks who a share is for: users must be in a group of the owner, and a group must be one of the owner's.
func (s *Server) recipients(w http.ResponseWriter, u access.User, userIDs []string, group string) (users, groups []string, ok bool) {
	mine := func(g string) bool {
		return slices.ContainsFunc(u.Groups, func(x string) bool { return strings.EqualFold(x, g) })
	}
	if group != "" {
		if !mine(group) {
			writeError(w, http.StatusBadRequest, "you can only share with a group that you are in")
			return nil, nil, false
		}
		return nil, []string{group}, true
	}
	names, fine := cleanNames(userIDs, maxShareUsers)
	if !fine || len(names) == 0 {
		writeError(w, http.StatusBadRequest, "name 1 to 50 users")
		return nil, nil, false
	}
	for _, name := range names {
		var theirs []string
		var err error = errors.New("no directory")
		if s.deps.Directory != nil {
			theirs, err = s.deps.Directory.GroupsOf(name)
		}
		if err != nil || strings.EqualFold(name, u.ID) || !slices.ContainsFunc(theirs, mine) {
			// The same answer for a user who does not exist and one in another group.
			writeError(w, http.StatusBadRequest, "no such user in your groups: "+name)
			return nil, nil, false
		}
		users = append(users, strings.ToLower(name))
	}
	return users, nil, true
}

// shareable checks that the user may read the folder and may share in it, and answers when not.
func (s *Server) shareable(w http.ResponseWriter, r *http.Request, u access.User, folderID string) bool {
	switch err := access.Authorize(r.Context(), s.deps.Access, u, access.FolderID(folderID), access.Share); {
	case err == nil:
		return true
	case errors.Is(err, access.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, access.ErrForbidden):
		writeError(w, http.StatusForbidden, "you may not share in this folder")
	default:
		writeError(w, http.StatusInternalServerError, "could not check the rights")
	}
	return false
}

func (s *Server) createShare(w http.ResponseWriter, r *http.Request, u access.User) {
	if ok, wait := s.createLimit.Allow(u.ID); !ok {
		tooMany(w, wait)
		writeError(w, http.StatusTooManyRequests, "too many new shares, try again in a moment")
		return
	}
	var req shareRequest
	if !decodeShareJSON(w, r, &req) {
		return
	}
	bad := func(msg string) { writeError(w, http.StatusBadRequest, msg) }
	d := shares.Draft{OwnerID: u.ID, OwnerName: u.Name, Kind: req.Kind}

	switch req.Kind {
	case shares.KindLink:
		if len(req.UserIDs) > 0 || req.Group != "" {
			bad("a link has no users or group")
			return
		}
		if req.Password != "" && !validPassword(req.Password) {
			bad("the password must be 6 to 128 characters")
			return
		}
		invited, fine := cleanNames(req.Recipients, maxInvited)
		if !fine {
			bad("name at most 20 recipients of at most 100 characters")
			return
		}
		d.Password, d.OneTime, d.Invited = req.Password, req.OneTimeDownload, invited
	case shares.KindUsers, shares.KindGroup:
		if req.Password != "" || req.OneTimeDownload || len(req.Recipients) > 0 {
			bad("a password, a one-time download and recipients belong to a link")
			return
		}
		if (req.Kind == shares.KindUsers) != (req.Group == "") || (req.Kind == shares.KindGroup && len(req.UserIDs) > 0) {
			bad("give user_ids for users, or group for a group")
			return
		}
		users, groups, ok := s.recipients(w, u, req.UserIDs, req.Group)
		if !ok {
			return
		}
		d.Users, d.Groups = users, groups
	default:
		bad("kind must be link, users or group")
		return
	}

	hours := defaultLifetime
	if req.ExpiresInHours != nil {
		hours = *req.ExpiresInHours
	}
	if hours < 1 || hours > maxLifetime {
		bad("expires_in_hours must be 1 to 8760")
		return
	}
	d.ExpiresAt = s.now().Add(time.Duration(hours) * time.Hour)

	title := strings.TrimSpace(req.Title)
	if title != "" && !validName(title) {
		bad("title must be at most 100 characters without control characters")
		return
	}

	switch {
	case (req.FolderID == "") == (len(req.PhotoIDs) == 0):
		bad("give either folder_id or photo_ids")
		return
	case req.FolderID != "":
		if !s.shareable(w, r, u, req.FolderID) {
			return
		}
		f, err := s.deps.Store.Folder(r.Context(), req.FolderID)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not read the folder")
			return
		}
		d.FolderID = f.ID
		if title == "" {
			title = f.Name
		}
	default:
		ids := slices.Clone(req.PhotoIDs)
		slices.Sort(ids)
		ids = slices.Compact(ids)
		if len(ids) > maxSharePhotos {
			bad("at most 1000 photos in one share")
			return
		}
		photos, err := s.deps.Store.PhotosByIDs(r.Context(), ids)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not read the photos")
			return
		}
		if len(photos) != len(ids) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		checked := map[string]bool{}
		for _, p := range photos {
			if !checked[p.FolderID] {
				if !s.shareable(w, r, u, p.FolderID) {
					return
				}
				checked[p.FolderID] = true
			}
			d.PhotoIDs = append(d.PhotoIDs, p.ID)
		}
		if title == "" {
			title = "1 photo"
			if len(photos) > 1 {
				title = strconv.Itoa(len(photos)) + " photos"
			}
		}
	}
	d.Title = title
	if s.deps.Directory != nil {
		_, err := s.deps.Directory.GroupsOf(u.Name)
		d.OwnerLocal = err == nil
	}

	sh, token, err := s.deps.Shares.Create(r.Context(), d)
	if errors.Is(err, shares.ErrTooMany) {
		writeError(w, http.StatusConflict, "you have too many shares, stop some first")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not make the share")
		return
	}
	out, err := s.toShareJSON(r.Context(), sh, u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not make the share")
		return
	}
	if token != "" {
		base, err := s.deps.Store.Meta(r.Context(), publicURLKey)
		if err != nil || base == "" {
			base = derivedBase(r)
		}
		out.URL = base + "/s/" + token
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, out)
}

// derivedBase is where the app reached PhotoPack: DSM's web server, which has it under /photopack.
func derivedBase(r *http.Request) string {
	return (&url.URL{Scheme: "https", Host: r.Host, Path: "/photopack"}).String()
}

// ownShare finds a share of the caller; for anyone else it does not exist.
func (s *Server) ownShare(w http.ResponseWriter, r *http.Request, u access.User) (shares.Share, bool) {
	sh, err := s.deps.Shares.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, shares.ErrNotFound) || (err == nil && sh.OwnerID != u.ID) {
		writeError(w, http.StatusNotFound, "not found")
		return shares.Share{}, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the share")
		return shares.Share{}, false
	}
	return sh, true
}

type changeRequest struct {
	ExpiresInHours  *int      `json:"expires_in_hours"`
	Password        *string   `json:"password"`
	OneTimeDownload *bool     `json:"one_time_download"`
	Recipients      *[]string `json:"recipients"`
	UserIDs         *[]string `json:"user_ids"`
	Group           *string   `json:"group"`
}

func (s *Server) changeShare(w http.ResponseWriter, r *http.Request, u access.User) {
	sh, ok := s.ownShare(w, r, u)
	if !ok {
		return
	}
	var req changeRequest
	if !decodeShareJSON(w, r, &req) {
		return
	}
	bad := func(msg string) { writeError(w, http.StatusBadRequest, msg) }
	link := sh.Kind == shares.KindLink
	if (!link && (req.Password != nil || req.OneTimeDownload != nil || req.Recipients != nil)) ||
		(sh.Kind != shares.KindUsers && req.UserIDs != nil) || (sh.Kind != shares.KindGroup && req.Group != nil) {
		bad("this cannot be changed for this kind of share")
		return
	}
	c := shares.Change{OneTime: req.OneTimeDownload}
	if req.ExpiresInHours != nil {
		if *req.ExpiresInHours < 1 || *req.ExpiresInHours > maxLifetime {
			bad("expires_in_hours must be 1 to 8760")
			return
		}
		at := s.now().Add(time.Duration(*req.ExpiresInHours) * time.Hour)
		c.ExpiresAt = &at
	}
	if req.Password != nil {
		if *req.Password != "" && !validPassword(*req.Password) {
			bad("the password must be 6 to 128 characters")
			return
		}
		c.Password = req.Password
	}
	if req.Recipients != nil {
		invited, fine := cleanNames(*req.Recipients, maxInvited)
		if !fine {
			bad("name at most 20 recipients of at most 100 characters")
			return
		}
		c.Invited = &invited
	}
	if req.UserIDs != nil {
		users, _, ok := s.recipients(w, u, *req.UserIDs, "")
		if !ok {
			return
		}
		c.Users = &users
	}
	if req.Group != nil {
		_, groups, ok := s.recipients(w, u, nil, *req.Group)
		if !ok {
			return
		}
		c.Groups = &groups
	}
	changed, err := s.deps.Shares.Update(r.Context(), sh.ID, c)
	if errors.Is(err, shares.ErrEnded) {
		writeError(w, http.StatusConflict, "this share has ended, make a new one")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not change the share")
		return
	}
	out, err := s.toShareJSON(r.Context(), changed, u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the share")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// endShare stops a working share at once; asked again for a share that has ended, it removes it from the list.
func (s *Server) endShare(w http.ResponseWriter, r *http.Request, u access.User) {
	sh, ok := s.ownShare(w, r, u)
	if !ok {
		return
	}
	var err error
	if sh.Ended(s.now()) == "" {
		err = s.deps.Shares.Stop(r.Context(), sh.ID, shares.Stopped)
	} else {
		err = s.deps.Shares.Delete(r.Context(), sh.ID)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not stop the share")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// visibleShare finds a share that the caller made or is named in, and that works.
func (s *Server) visibleShare(w http.ResponseWriter, r *http.Request, u access.User) (shares.Share, bool) {
	sh, err := s.deps.Shares.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, shares.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return shares.Share{}, false
	}
	ok := false
	if err == nil && (sh.OwnerID == u.ID || sh.SharedWith(u.ID, u.Groups)) && sh.Ended(s.now()) == "" {
		ok, err = s.deps.Shares.OwnerMayStillShare(r.Context(), sh)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the share")
		return shares.Share{}, false
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return shares.Share{}, false
	}
	return sh, true
}

// sharedPhoto finds a photo of a share. A photo outside the share looks exactly like one that does not exist.
func (s *Server) sharedPhoto(ctx context.Context, sh shares.Share, photoID string) (store.Photo, store.Folder, error) {
	p, err := s.deps.Store.PhotoByID(ctx, photoID)
	if err != nil {
		return store.Photo{}, store.Folder{}, err
	}
	in, err := s.deps.Shares.Contains(ctx, sh, p.ID, p.FolderID)
	if err != nil {
		return store.Photo{}, store.Folder{}, err
	}
	if !in {
		return store.Photo{}, store.Folder{}, store.ErrNotFound
	}
	f, err := s.deps.Store.Folder(ctx, p.FolderID)
	return p, f, err
}

// shareItems returns one page of the photos of a share, newest first.
func (s *Server) shareItems(ctx context.Context, sh shares.Share, cursor string, limit int) ([]store.Photo, string, error) {
	if sh.FolderID != "" {
		return s.deps.Store.ListPhotos(ctx, store.Query{FolderIDs: []string{sh.FolderID}, Cursor: cursor, Limit: limit})
	}
	from := 0
	if cursor != "" {
		n, err := strconv.Atoi(cursor)
		if err != nil || n < 0 {
			return nil, "", store.ErrBadCursor
		}
		from = n
	}
	ids, err := s.deps.Shares.PhotoIDs(ctx, sh.ID)
	if err != nil {
		return nil, "", err
	}
	all, err := s.deps.Store.PhotosByIDs(ctx, ids)
	if err != nil {
		return nil, "", err
	}
	from = min(from, len(all))
	to := min(from+limit, len(all))
	next := ""
	if to < len(all) {
		next = strconv.Itoa(to)
	}
	return all[from:to], next, nil
}

func (s *Server) sharePhotos(w http.ResponseWriter, r *http.Request, u access.User) {
	sh, ok := s.visibleShare(w, r, u)
	if !ok {
		return
	}
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			writeError(w, http.StatusBadRequest, "limit must be 1 to 500")
			return
		}
		limit = n
	}
	items, next, err := s.shareItems(r.Context(), sh, r.URL.Query().Get("cursor"), limit)
	if errors.Is(err, store.ErrBadCursor) {
		writeError(w, http.StatusBadRequest, "bad cursor")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list the photos")
		return
	}
	out := make([]photoJSON, 0, len(items))
	for _, p := range items {
		j := toPhotoJSON(p)
		if sh.OwnerID != u.ID {
			j.FolderID = "" // how the owner's folders are arranged is not part of the share
		}
		out = append(out, j)
	}
	resp := map[string]any{"items": out}
	if next != "" {
		resp["next_cursor"] = next
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) shareMedia(w http.ResponseWriter, r *http.Request, u access.User) (store.Photo, store.Folder, bool) {
	sh, ok := s.visibleShare(w, r, u)
	if !ok {
		return store.Photo{}, store.Folder{}, false
	}
	p, f, err := s.sharedPhoto(r.Context(), sh, r.PathValue("photo"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return store.Photo{}, store.Folder{}, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the photo")
		return store.Photo{}, store.Folder{}, false
	}
	return p, f, true
}

func (s *Server) shareThumbnail(w http.ResponseWriter, r *http.Request, u access.User) {
	size, fit, msg := thumbQuery(r)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if p, f, ok := s.shareMedia(w, r, u); ok {
		s.serveThumb(w, r, p, f, size, fit, "private, no-store")
	}
}

func (s *Server) shareOriginal(w http.ResponseWriter, r *http.Request, u access.User) {
	if p, f, ok := s.shareMedia(w, r, u); ok {
		serveFile(w, r, f, p.RelPath)
	}
}

type grantJSON struct {
	FolderID   string   `json:"folder_id"`
	FolderName string   `json:"folder_name"`
	Users      []string `json:"users"`
	Groups     []string `json:"groups"`
}

func (s *Server) sharingSettings(w http.ResponseWriter, r *http.Request, u access.User) {
	if !requireAdmin(w, u) {
		return
	}
	fail := func() { writeError(w, http.StatusInternalServerError, "could not read the settings") }
	public, err := s.deps.Store.Meta(r.Context(), publicURLKey)
	if err != nil {
		fail()
		return
	}
	folders, err := s.deps.Store.Folders(r.Context())
	if err != nil {
		fail()
		return
	}
	out := []grantJSON{}
	for _, f := range folders {
		g, err := s.deps.Shares.Grant(r.Context(), f.ID)
		if err != nil {
			fail()
			return
		}
		out = append(out, grantJSON{FolderID: f.ID, FolderName: f.Name, Users: nonNil(g.Users), Groups: nonNil(g.Groups)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"public_url": public, "default_url": derivedBase(r), "folders": out})
}

// setPublicURL sets the address that new links begin with; empty goes back to the address that the app uses.
func (s *Server) setPublicURL(w http.ResponseWriter, r *http.Request, u access.User) {
	if !requireAdmin(w, u) {
		return
	}
	var req struct {
		PublicURL string `json:"public_url"`
	}
	if !decodeShareJSON(w, r, &req) {
		return
	}
	v := strings.TrimRight(strings.TrimSpace(req.PublicURL), "/")
	if v != "" {
		p, err := url.Parse(v)
		if err != nil || len(v) > 200 || p.Scheme != "https" || p.Host == "" || p.User != nil || p.RawQuery != "" || p.Fragment != "" {
			writeError(w, http.StatusBadRequest, "the address must be like https://example.org/photopack")
			return
		}
	}
	if err := s.deps.Store.SetMeta(r.Context(), publicURLKey, v); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save the address")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setShareGrant(w http.ResponseWriter, r *http.Request, u access.User) {
	if !requireAdmin(w, u) {
		return
	}
	f, err := s.deps.Store.Folder(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the folder")
		return
	}
	var req struct {
		Users  []string `json:"users"`
		Groups []string `json:"groups"`
	}
	if !decodeShareJSON(w, r, &req) {
		return
	}
	users, ok1 := cleanNames(req.Users, maxShareUsers)
	groups, ok2 := cleanNames(req.Groups, maxShareUsers)
	if !ok1 || !ok2 {
		writeError(w, http.StatusBadRequest, "name at most 50 users and 50 groups")
		return
	}
	for _, name := range users {
		if s.deps.Directory == nil {
			break
		}
		if _, err := s.deps.Directory.GroupsOf(name); err != nil {
			writeError(w, http.StatusBadRequest, "there is no such user on the NAS: "+name)
			return
		}
	}
	for _, name := range groups {
		if s.deps.Directory != nil && !s.deps.Directory.GroupExists(name) {
			writeError(w, http.StatusBadRequest, "there is no such group on the NAS: "+name)
			return
		}
	}
	if err := s.deps.Shares.SetGrant(r.Context(), f.ID, shares.Grant{Users: users, Groups: groups}); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

package httpapi

// The public page of a link: for people without an account (requirements R15, R64). It is reached with the secret token
// alone, so everything here is checked again on every request: that the link still works, that the password was given,
// and that the picture asked for is part of the share. It has no scripts, cannot be indexed and sends no referrer.

import (
	"archive/zip"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"html/template"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/pathsafe"
	"github.com/Vandmollevej/PhotoPack/server/internal/shares"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
	"github.com/Vandmollevej/PhotoPack/server/web"
)

//go:embed sharepage.css
var sharePageCSS string

//go:embed sharepage.html
var sharePageHTML string

var sharePage = template.Must(template.New("share").Parse(sharePageHTML))

// sharePolicy allows the page's own style and pictures and nothing else: no scripts at all.
var sharePolicy = func() string {
	sum := sha256.Sum256([]byte(sharePageCSS))
	return "default-src 'none'; img-src 'self'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) +
		"'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
}()

const (
	sharePageSize  = 60
	unlockLifetime = 12 * time.Hour
	cookieKeyName  = "share_cookie_key"
)

type pageItem struct {
	ID, Name        string
	Picture, IsLive bool
}

type pageData struct {
	CSS        template.CSS
	Title      string
	Message    string // a page that only says something
	AskFor     bool   // ask for the password
	Token      string
	Count      int
	OneTime    bool
	Items      []pageItem
	NextCursor string
}

func (s *Server) publicShareRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /s/{token}", s.public(s.sharePageView))
	mux.HandleFunc("GET /s/{token}/{$}", func(w http.ResponseWriter, r *http.Request) {
		// Relative, so it keeps whatever path the web server in front has PhotoPack under.
		w.Header().Set("Location", "../"+url.PathEscape(r.PathValue("token")))
		w.WriteHeader(http.StatusMovedPermanently)
	})
	mux.HandleFunc("POST /s/{token}/unlock", s.public(s.unlockShare))
	mux.HandleFunc("GET /s/{token}/items/{photo}/thumb", s.public(s.publicThumbnail))
	mux.HandleFunc("GET /s/{token}/items/{photo}/file", s.public(s.publicFile))
	// The logo is public. It lies under /s/, so it comes along when only the share pages are opened.
	for _, name := range []string{"logo.png", "favicon.ico", "apple-touch-icon.png"} {
		mux.HandleFunc("GET /s/{token}/"+name, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, web.Static, "static/"+name)
		})
	}
	mux.HandleFunc("GET /s/{token}/download", s.public(s.publicDownloadAll))
}

// clientIP is who is asking, to count attempts by. DSM's web server, on this NAS, says so in X-Real-IP.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if real := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); real != nil {
			return real.String()
		}
	}
	return host
}

func tooMany(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
}

func (s *Server) renderPage(w http.ResponseWriter, status int, d pageData) {
	d.CSS = template.CSS(sharePageCSS)
	if d.Title == "" {
		d.Title = "PhotoPack"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", sharePolicy)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = sharePage.Execute(w, d)
}

type publicHandler func(w http.ResponseWriter, r *http.Request, sh shares.Share)

// public lets a request through only with a token that opens a link that works.
func (s *Server) public(h publicHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if s.deps.Shares == nil || s.deps.Store == nil {
			s.renderPage(w, http.StatusNotFound, pageData{Message: "There is nothing here."})
			return
		}
		if r.Header.Get("X-Forwarded-Proto") == "http" {
			s.renderPage(w, http.StatusForbidden, pageData{Message: "Open this link with https."})
			return
		}
		ip := clientIP(r)
		ok, wait := s.visitLimit.Allow(ip)
		if ok {
			var blocked bool
			blocked, wait = s.missLimit.Blocked(ip)
			ok = !blocked
		}
		if !ok {
			tooMany(w, wait)
			s.renderPage(w, http.StatusTooManyRequests, pageData{Message: "Too many requests. Try again later."})
			return
		}
		sh, err := s.deps.Shares.ByToken(r.Context(), r.PathValue("token"))
		if errors.Is(err, shares.ErrNotFound) {
			s.missLimit.Allow(ip)
			s.renderPage(w, http.StatusNotFound, pageData{Message: "There is nothing here."})
			return
		}
		if err != nil {
			s.renderPage(w, http.StatusInternalServerError, pageData{Message: "Something went wrong. Try again later."})
			return
		}
		allowed := false
		why := sh.Ended(s.now())
		if why == "" {
			if allowed, err = s.deps.Shares.OwnerMayStillShare(r.Context(), sh); err != nil {
				s.renderPage(w, http.StatusInternalServerError, pageData{Message: "Something went wrong. Try again later."})
				return
			}
		}
		if !allowed {
			msg := "This link no longer works."
			if why == shares.Used {
				msg = "This link has already been used."
			}
			s.renderPage(w, http.StatusGone, pageData{Message: msg})
			return
		}
		h(w, r, sh)
	}
}

// cookieKey signs the cookie that says the password was given. It is made once and kept with the index.
func (s *Server) cookieKey(r *http.Request) ([]byte, error) {
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	if s.key != nil {
		return s.key, nil
	}
	stored, err := s.deps.Store.Meta(r.Context(), cookieKeyName)
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(stored)
	if err != nil || len(key) != 32 {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if err := s.deps.Store.SetMeta(r.Context(), cookieKeyName, hex.EncodeToString(key)); err != nil {
			return nil, err
		}
	}
	s.key = key
	return key, nil
}

func cookieName(sh shares.Share) string { return "__Host-pps_" + sh.ID }

// signUnlock binds the cookie to the share, to the password as it is now and to a time.
func signUnlock(key []byte, sh shares.Share, expires int64) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(sh.ID + "\x00" + strconv.FormatInt(expires, 10) + "\x00" + sh.PasswordHash))
	return strconv.FormatInt(expires, 10) + "." + hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) unlocked(r *http.Request, sh shares.Share) bool {
	if sh.PasswordHash == "" {
		return true
	}
	c, err := r.Cookie(cookieName(sh))
	if err != nil {
		return false
	}
	at, _, _ := strings.Cut(c.Value, ".")
	expires, err := strconv.ParseInt(at, 10, 64)
	if err != nil || expires <= s.now().Unix() {
		return false
	}
	key, err := s.cookieKey(r)
	return err == nil && hmac.Equal([]byte(c.Value), []byte(signUnlock(key, sh, expires)))
}

func (s *Server) unlockShare(w http.ResponseWriter, r *http.Request, sh shares.Share) {
	token := r.PathValue("token")
	ask := pageData{Title: "Protected link", AskFor: true, Token: token}
	if sh.PasswordHash != "" {
		ok, wait := s.passwordLimit.Allow(sh.ID)
		if ok {
			ok, wait = s.passwordIPLimit.Allow(clientIP(r))
		}
		if !ok {
			tooMany(w, wait)
			s.renderPage(w, http.StatusTooManyRequests, pageData{Message: "Too many attempts. Try again later."})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		right, err := s.deps.Shares.CheckPassword(r.Context(), sh, r.PostFormValue("password"))
		if err != nil {
			s.renderPage(w, http.StatusInternalServerError, pageData{Message: "Something went wrong. Try again later."})
			return
		}
		if !right {
			ask.Message = "Wrong password."
			s.renderPage(w, http.StatusOK, ask)
			return
		}
		key, err := s.cookieKey(r)
		if err != nil {
			s.renderPage(w, http.StatusInternalServerError, pageData{Message: "Something went wrong. Try again later."})
			return
		}
		expires := s.now().Add(unlockLifetime)
		if sh.ExpiresAt.Before(expires) {
			expires = sh.ExpiresAt
		}
		http.SetCookie(w, &http.Cookie{
			Name: cookieName(sh), Value: signUnlock(key, sh, expires.Unix()), Path: "/",
			MaxAge: max(1, int(expires.Sub(s.now()).Seconds())), Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		})
	}
	w.Header().Set("Location", "../"+url.PathEscape(token))
	w.WriteHeader(http.StatusSeeOther)
}

func (s *Server) sharePageView(w http.ResponseWriter, r *http.Request, sh shares.Share) {
	token := r.PathValue("token")
	if !s.unlocked(r, sh) {
		s.renderPage(w, http.StatusOK, pageData{Title: "Protected link", AskFor: true, Token: token})
		return
	}
	items, next, err := s.shareItems(r.Context(), sh, r.URL.Query().Get("after"), sharePageSize)
	if errors.Is(err, store.ErrBadCursor) {
		s.renderPage(w, http.StatusBadRequest, pageData{Message: "There is nothing here."})
		return
	}
	count := 0
	if err == nil {
		count, err = s.deps.Shares.Count(r.Context(), sh)
	}
	if err != nil {
		s.renderPage(w, http.StatusInternalServerError, pageData{Message: "Something went wrong. Try again later."})
		return
	}
	_ = s.deps.Shares.Opened(r.Context(), sh.ID)
	d := pageData{Title: sh.Title, Token: token, Count: count, OneTime: sh.OneTime, NextCursor: next}
	for _, p := range items {
		// Only the name of the file, never where it lies.
		d.Items = append(d.Items, pageItem{
			ID: p.ID, Name: path.Base(p.RelPath), IsLive: p.VideoPath != "",
			Picture: p.Media != "video" && thumbnailable[extOf(p.RelPath)],
		})
	}
	s.renderPage(w, http.StatusOK, d)
}

// publicPhoto checks the password and that the photo is part of the share.
func (s *Server) publicPhoto(w http.ResponseWriter, r *http.Request, sh shares.Share) (store.Photo, store.Folder, bool) {
	if !s.unlocked(r, sh) {
		s.renderPage(w, http.StatusForbidden, pageData{Message: "Open the link and give the password first."})
		return store.Photo{}, store.Folder{}, false
	}
	p, f, err := s.sharedPhoto(r.Context(), sh, r.PathValue("photo"))
	if err != nil {
		s.renderPage(w, http.StatusNotFound, pageData{Message: "There is nothing here."})
		return store.Photo{}, store.Folder{}, false
	}
	return p, f, true
}

func (s *Server) publicThumbnail(w http.ResponseWriter, r *http.Request, sh shares.Share) {
	size, fit, msg := thumbQuery(r)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if p, f, ok := s.publicPhoto(w, r, sh); ok {
		s.serveThumb(w, r, p, f, size, fit, "private, no-store")
	}
}

// claim counts a download; the one download of a one-time link is used when it begins.
func (s *Server) claim(w http.ResponseWriter, r *http.Request, sh shares.Share) bool {
	if r.Method != http.MethodGet {
		return true // a HEAD request fetches nothing
	}
	ok, err := s.deps.Shares.Claim(r.Context(), sh.ID)
	if err != nil {
		s.renderPage(w, http.StatusInternalServerError, pageData{Message: "Something went wrong. Try again later."})
		return false
	}
	if !ok {
		s.renderPage(w, http.StatusGone, pageData{Message: "This link has already been used."})
		return false
	}
	return true
}

func attachment(w http.ResponseWriter, name string) {
	cd := mime.FormatMediaType("attachment", map[string]string{"filename": name})
	if cd == "" {
		cd = "attachment"
	}
	w.Header().Set("Content-Disposition", cd)
}

// publicFile sends one original file, read only. part=video is the video of a Live Photo.
func (s *Server) publicFile(w http.ResponseWriter, r *http.Request, sh shares.Share) {
	p, folder, ok := s.publicPhoto(w, r, sh)
	if !ok {
		return
	}
	rel := p.RelPath
	if r.URL.Query().Get("part") == "video" {
		rel = p.VideoPath
	}
	gone := func() { s.renderPage(w, http.StatusNotFound, pageData{Message: "There is nothing here."}) }
	if rel == "" {
		gone()
		return
	}
	f, err := pathsafe.Open(folder.RootPath, rel)
	if err != nil {
		gone()
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		gone()
		return
	}
	if !s.claim(w, r, sh) {
		return
	}
	name := path.Base(rel)
	w.Header().Set("Content-Type", contentType(rel))
	w.Header().Set("Cache-Control", "private, no-store")
	attachment(w, name)
	http.ServeContent(w, r, name, info.ModTime(), f)
}

// zipName makes the names in a zip file plain and different from each other.
func zipName(rel string, used map[string]bool) string {
	name := strings.Map(func(c rune) rune {
		if c < 32 || c == '\\' || c == '/' || c == ':' {
			return '_'
		}
		return c
	}, path.Base(rel))
	if name == "." || name == ".." || name == "" {
		name = "file"
	}
	ext := path.Ext(name)
	out := name
	for i := 2; used[strings.ToLower(out)]; i++ {
		out = strings.TrimSuffix(name, ext) + " (" + strconv.Itoa(i) + ")" + ext
	}
	used[strings.ToLower(out)] = true
	return out
}

// publicDownloadAll sends everything in the share as one zip file, made while it is sent: nothing is written to disk.
func (s *Server) publicDownloadAll(w http.ResponseWriter, r *http.Request, sh shares.Share) {
	if !s.unlocked(r, sh) {
		s.renderPage(w, http.StatusForbidden, pageData{Message: "Open the link and give the password first."})
		return
	}
	select {
	case s.zipSem <- struct{}{}:
		defer func() { <-s.zipSem }()
	default:
		tooMany(w, time.Minute)
		s.renderPage(w, http.StatusTooManyRequests, pageData{Message: "The server is busy. Try again in a minute."})
		return
	}
	items, next, err := s.shareItems(r.Context(), sh, "", 500)
	if err != nil {
		s.renderPage(w, http.StatusInternalServerError, pageData{Message: "Something went wrong. Try again later."})
		return
	}
	if !s.claim(w, r, sh) {
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Cache-Control", "private, no-store")
	attachment(w, zipName(sh.Title+".zip", map[string]bool{}))
	if r.Method != http.MethodGet {
		return
	}
	z := zip.NewWriter(w)
	used := map[string]bool{}
	for {
		for _, p := range items {
			// A link that is stopped while it downloads stops sending.
			if now, err := s.deps.Shares.Get(r.Context(), sh.ID); err != nil || !now.RevokedAt.IsZero() {
				panic(http.ErrAbortHandler) // an unfinished file must not look finished
			}
			folder, err := s.deps.Store.Folder(r.Context(), p.FolderID)
			if err != nil {
				continue
			}
			for _, rel := range []string{p.RelPath, p.VideoPath} {
				if rel == "" {
					continue
				}
				if err := addToZip(z, folder.RootPath, rel, p.ModTime, used); err != nil {
					panic(http.ErrAbortHandler)
				}
			}
		}
		if next == "" {
			break
		}
		if items, next, err = s.shareItems(r.Context(), sh, next, 500); err != nil {
			panic(http.ErrAbortHandler)
		}
	}
	_ = z.Close()
}

// addToZip adds a file, opened for reading only. A file that is not there any more is left out.
func addToZip(z *zip.Writer, root, rel string, modified time.Time, used map[string]bool) error {
	f, err := pathsafe.Open(root, rel)
	if err != nil {
		return nil
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	out, err := z.CreateHeader(&zip.FileHeader{Name: zipName(rel, used), Method: zip.Store, Modified: modified})
	if err != nil {
		return err
	}
	_, err = io.Copy(out, f)
	return err
}

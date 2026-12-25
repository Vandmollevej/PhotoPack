// Package dsm asks DSM, on this NAS, who a request is from and what that person may do. PhotoPack has no passwords and no
// users of its own: the app logs in at DSM, and every request to PhotoPack carries the session that DSM gave (the "id"
// cookie and the X-SYNO-TOKEN header). This package hands that session back to DSM, and DSM answers.
package dsm

import (
	"net"
	"net/http"
	"regexp"
	"strings"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
)

const (
	cookieName  = "id"
	tokenHeader = "X-Syno-Token"
)

// DSM's session ids and tokens are letters, digits, "-" and "_" (the examples of Synology's guide are 64 and 13 characters
// long). Anything else is refused before it goes near a program or a request to DSM.
var secretPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,256}$`)

// CredentialsFrom reads the DSM session that a request carries. It is false when there is none, or when it does not look
// like one. The session is only taken from the cookie and the header, never from the address, because addresses end up in
// logs.
func CredentialsFrom(r *http.Request) (access.Session, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil || !secretPattern.MatchString(c.Value) {
		return access.Session{}, false
	}
	token := r.Header.Get(tokenHeader)
	if token != "" && !secretPattern.MatchString(token) {
		return access.Session{}, false
	}
	return access.Session{SID: c.Value, Token: token, Address: clientAddress(r)}, true
}

// clientAddress is the address of the phone. DSM's own web server runs on this NAS and tells it in X-Real-IP; a request
// that does not come from this NAS is not believed about it.
func clientAddress(r *http.Request) string {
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

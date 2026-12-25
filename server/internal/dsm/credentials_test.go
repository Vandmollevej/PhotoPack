package dsm

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func request(remote string, cookie string, headers map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/photos", nil)
	r.RemoteAddr = remote
	if cookie != "" {
		r.Header.Set("Cookie", cookie)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	return r
}

func TestTheSessionIsTheCookieAndTheTokenHeader(t *testing.T) {
	r := request("127.0.0.1:41000", "id=SESSION-ID_01; other=1", map[string]string{"X-SYNO-TOKEN": "TOKEN-ABCD01", "X-Real-IP": "198.51.100.7"})
	got, ok := CredentialsFrom(r)
	if !ok || got.SID != "SESSION-ID_01" || got.Token != "TOKEN-ABCD01" || got.Address != "198.51.100.7" {
		t.Fatalf("%v %+v", ok, got)
	}
	// A session without a token is a session (DSM may not demand one).
	if got, ok := CredentialsFrom(request("127.0.0.1:1", "id=SESSION-ID_01", nil)); !ok || got.Token != "" {
		t.Fatalf("no token: %v %+v", ok, got)
	}
}

func TestWhatDoesNotLookLikeASessionIsRefused(t *testing.T) {
	for name, r := range map[string]*http.Request{
		"no cookie":                  request("127.0.0.1:1", "", nil),
		"another cookie":             request("127.0.0.1:1", "session=SESSION-ID_01", nil),
		"a cookie that is too short": request("127.0.0.1:1", "id=abc", nil),
		"a cookie with a space":      request("127.0.0.1:1", `id="SESSION ID 01"`, nil),
		"a cookie with a semicolon":  request("127.0.0.1:1", "id=SESSION;ID;01XX", nil),
		"a cookie with a newline":    request("127.0.0.1:1", "id=SESSION%0aID_01", nil),
		"a cookie that is too long":  request("127.0.0.1:1", "id="+strings.Repeat("a", 257), nil),
		"a token with a space":       request("127.0.0.1:1", "id=SESSION-ID_01", map[string]string{"X-SYNO-TOKEN": "TOKEN ABCD01"}),
		"a token that is too long":   request("127.0.0.1:1", "id=SESSION-ID_01", map[string]string{"X-SYNO-TOKEN": strings.Repeat("t", 300)}),
	} {
		if got, ok := CredentialsFrom(r); ok {
			t.Errorf("%s was accepted: %+v", name, got)
		}
	}
}

func TestTheSessionIsNeverTakenFromTheAddress(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/photos?_sid=SESSION-ID_01&SynoToken=TOKEN-ABCD01", nil)
	if _, ok := CredentialsFrom(r); ok {
		t.Fatal("a session in the address was accepted")
	}
}

func TestTheAddressOfThePhoneIsOnlyBelievedFromThisNas(t *testing.T) {
	fromNas := request("127.0.0.1:50000", "id=SESSION-ID_01", map[string]string{"X-Real-IP": "198.51.100.7"})
	if got, _ := CredentialsFrom(fromNas); got.Address != "198.51.100.7" {
		t.Fatalf("from this NAS: %q", got.Address)
	}
	ipv6 := request("[::1]:50000", "id=SESSION-ID_01", map[string]string{"X-Real-IP": "2001:db8::7"})
	if got, _ := CredentialsFrom(ipv6); got.Address != "2001:db8::7" {
		t.Fatalf("from this NAS over IPv6: %q", got.Address)
	}
	// Someone else cannot say where they are.
	elsewhere := request("203.0.113.9:50000", "id=SESSION-ID_01", map[string]string{"X-Real-IP": "198.51.100.7"})
	if got, _ := CredentialsFrom(elsewhere); got.Address != "203.0.113.9" {
		t.Fatalf("from elsewhere: %q", got.Address)
	}
	// Something that is not an address is not believed either.
	junk := request("127.0.0.1:50000", "id=SESSION-ID_01", map[string]string{"X-Real-IP": "not an address; rm -rf"})
	if got, _ := CredentialsFrom(junk); got.Address != "127.0.0.1" {
		t.Fatalf("junk: %q", got.Address)
	}
}

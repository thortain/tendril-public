package dashboard

import (
	"net/http"
	"testing"
	"time"
)

func TestOperatorSessionActivityBoundaries(t *testing.T) {
	start := time.Now()
	newSession := func() (*Server, *http.Cookie, string, *time.Time) {
		s, _ := New(&fakeBroker{}, "127.0.0.1:9460")
		now := start
		s.now = func() time.Time { return now }
		cookie, csrf, _ := connect(t, s)
		return s, cookie, csrf, &now
	}
	s, cookie, csrf, now := newSession()
	*now = start.Add(59 * time.Minute)
	if request(s, "GET", "/api/devices", "", nil, cookie).Code != 200 || request(s, "POST", "/api/session", "{}", browserHeaders(""), cookie).Code != 200 {
		t.Fatal("active session unavailable")
	}
	if request(s, "POST", "/api/session/activity", "{}", browserHeaders("wrong"), cookie).Code != 403 {
		t.Fatal("activity accepted without CSRF")
	}
	*now = start.Add(time.Hour)
	if request(s, "GET", "/api/devices", "", nil, cookie).Code != 401 || request(s, "POST", "/api/session/activity", "{}", browserHeaders(csrf), cookie).Code != 401 {
		t.Fatal("background polls or late activity renewed the session")
	}

	s, cookie, csrf, now = newSession()
	for halfHours := 1; halfHours < 48; halfHours++ {
		*now = start.Add(time.Duration(halfHours) * 30 * time.Minute)
		if r := request(s, "POST", "/api/session/activity", "{}", browserHeaders(csrf), cookie); r.Code != 204 {
			t.Fatalf("active session stopped at %v: %d", now.Sub(start), r.Code)
		}
	}
	*now = start.Add(operatorLifetime)
	if request(s, "POST", "/api/session/activity", "{}", browserHeaders(csrf), cookie).Code != 401 {
		t.Fatal("activity extended absolute lifetime")
	}
}

func TestOperatorLogoutAndCookieIsolation(t *testing.T) {
	s, _ := New(&fakeBroker{}, "127.0.0.1:9460")
	cookie, csrf, _ := connect(t, s)
	other, _, _ := connect(t, s)
	port, _ := New(nil, "127.0.0.1:9462")
	if s.cookieName() == port.cookieName() {
		t.Fatal("separate companions share a cookie name")
	}
	if request(s, "POST", "/api/session/logout", "{}", browserHeaders("bad"), cookie).Code != 403 {
		t.Fatal("logout accepted without CSRF")
	}
	result := request(s, "POST", "/api/session/logout", "{}", browserHeaders(csrf), cookie)
	if result.Code != 204 || result.Result().Cookies()[0].MaxAge >= 0 {
		t.Fatal("logout did not clear cookie")
	}
	if request(s, "GET", "/api/devices", "", nil, cookie).Code != 401 || request(s, "GET", "/api/devices", "", nil, other).Code != 200 {
		t.Fatal("logout did not revoke precisely one session")
	}
}

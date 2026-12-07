package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/thortain/tendril-public/internal/protocol"
)

type fakeBroker struct {
	calls      int
	request    protocol.Request
	err        error
	lastMethod string
	lastPath   string
}

func (b *fakeBroker) Call(_ context.Context, method, path string, in, out any) error {
	b.calls++
	b.lastMethod, b.lastPath = method, path
	if request, ok := in.(protocol.Request); ok {
		b.request = request
	}
	if b.err != nil {
		return b.err
	}
	switch v := out.(type) {
	case *[]protocol.Device:
		*v = []protocol.Device{{ID: "device", Name: "test", Route: "native"}}
	case *protocol.Job:
		*v = protocol.Job{ID: "original-job", Request: b.request, State: "queued"}
	}
	return nil
}

func request(s *Server, method, path, body string, headers map[string]string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:9460"+path, strings.NewReader(body))
	r.URL.Scheme, r.URL.Host = "", ""
	r.RemoteAddr = "127.0.0.1:50000"
	for k, v := range headers {
		if k == "Host" {
			r.Host = v
		} else {
			r.Header.Set(k, v)
		}
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}
func browserHeaders(csrf string) map[string]string {
	return map[string]string{"Origin": "http://127.0.0.1:9460", "Sec-Fetch-Site": "same-origin", "Content-Type": "application/json", "X-Tendril-CSRF": csrf}
}
func connect(t *testing.T, s *Server) (*http.Cookie, string, string) {
	t.Helper()
	launch := request(s, "POST", "/api/launch", "", map[string]string{"Authorization": "Bearer " + s.launchKey}, nil)
	if launch.Code != 200 {
		t.Fatal(launch.Body.String())
	}
	var link map[string]string
	json.Unmarshal(launch.Body.Bytes(), &link)
	code := strings.Split(link["url"], "#connect=")[1]
	result := request(s, "POST", "/api/session", `{"code":"`+code+`"}`, browserHeaders(""), nil)
	if result.Code != 200 {
		t.Fatal(result.Body.String())
	}
	var response map[string]string
	json.Unmarshal(result.Body.Bytes(), &response)
	return result.Result().Cookies()[0], response["csrf_token"], code
}

func TestLocalOwnerLaunchAndBrowserBoundary(t *testing.T) {
	b := &fakeBroker{}
	s, _ := New(b, "127.0.0.1:9460")
	for _, address := range []string{"0.0.0.0:9460", "localhost:9460", "192.168.1.1:9460", "[::]:9460", "127.0.0.1:0"} {
		if _, err := New(b, address); err == nil {
			t.Fatalf("unsafe listener accepted: %s", address)
		}
	}
	if r := request(s, "POST", "/api/session", `{}`, browserHeaders(""), nil); r.Code != 401 {
		t.Fatal("uncredentialed localhost process obtained a session")
	}
	if r := request(s, "POST", "/api/launch", "", nil, nil); r.Code != 401 {
		t.Fatal("launch without owner key accepted")
	}
	if r := request(s, "POST", "/api/launch", "", map[string]string{"Authorization": "Bearer " + s.launchKey, "Origin": "http://evil.invalid"}, nil); r.Code != 401 {
		t.Fatal("browser origin minted a ticket")
	}
	cookie, csrf, code := connect(t, s)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("browser cookie flags missing")
	}
	if r := request(s, "POST", "/api/session", `{"code":"`+code+`"}`, browserHeaders(""), nil); r.Code != 401 {
		t.Fatal("launch ticket replayed")
	}
	if r := request(s, "GET", "/api/devices", "", nil, cookie); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	before := b.calls
	for _, headers := range []map[string]string{
		{"Host": "evil.invalid:9460"},
		{"Origin": "http://evil.invalid", "Sec-Fetch-Site": "cross-site"},
		{"Origin": "http://127.0.0.1:9999", "Sec-Fetch-Site": "same-site"},
	} {
		if r := request(s, "GET", "/api/devices", "", headers, cookie); r.Code != 403 {
			t.Fatal("cross-origin/rebound read accepted")
		}
	}
	if r := request(s, "POST", "/api/jobs/original-job/cancel", `{}`, browserHeaders("wrong"), cookie); r.Code != 403 {
		t.Fatal("CSRF allowed")
	}
	otherCookie, otherCSRF, _ := connect(t, s)
	if csrf == otherCSRF || cookie.Value == otherCookie.Value {
		t.Fatal("independent browser sessions shared credentials")
	}
	if r := request(s, "POST", "/api/jobs/original-job/cancel", `{}`, browserHeaders(csrf), otherCookie); r.Code != 403 {
		t.Fatal("a valid CSRF token authorized a different browser session")
	}
	if b.calls != before {
		t.Fatal("rejected browser calls reached broker")
	}
	if r := request(s, "POST", "/api/jobs/original-job/cancel", `{}`, browserHeaders(csrf), cookie); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	page := request(s, "GET", "/", "", nil, nil)
	if page.Code != 200 || strings.Contains(page.Body.String(), s.launchKey) || !strings.Contains(page.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatal("page boundary or asset serving failed")
	}
}

func TestSubmissionPreservesIdentityAndUncertainOutcome(t *testing.T) {
	b := &fakeBroker{}
	s, _ := New(b, "127.0.0.1:9460")
	cookie, csrf, _ := connect(t, s)
	body := `{"version":"0.1","request_id":"same-request","device_id":"device","route":"native","profile":"machine-admin","operation":"exec","executable":"/bin/printf","args":["literal ; & $ Ω"],"timeout_ms":1000}`
	for i := 0; i < 2; i++ {
		r := request(s, "POST", "/api/jobs", body, browserHeaders(csrf), cookie)
		if r.Code != 202 || b.request.RequestID != "same-request" || b.request.Args[0] != "literal ; & $ Ω" {
			t.Fatal("submission changed request identity/arguments")
		}
	}
	b.err = errors.New("connection closed before reply")
	r := request(s, "POST", "/api/jobs", body, browserHeaders(csrf), cookie)
	if r.Code != 502 || !strings.Contains(r.Body.String(), `"outcome_uncertain":true`) || !strings.Contains(r.Body.String(), `"request_id":"same-request"`) {
		t.Fatal("lost reply hid recovery identity")
	}
	before := b.calls
	bad := strings.Replace(body, `"route":"native",`, "", 1)
	if r = request(s, "POST", "/api/jobs", bad, browserHeaders(csrf), cookie); r.Code != 400 || b.calls != before {
		t.Fatal("ambiguous target reached broker")
	}
	if r = request(s, "POST", "/api/revoke", `{}`, browserHeaders(csrf), cookie); r.Code != 404 {
		t.Fatal("dashboard exposed enrollment/revocation unexpectedly")
	}
}

func TestSessionCloseProxySecurityAndForwarding(t *testing.T) {
	b := &fakeBroker{}
	s, _ := New(b, "127.0.0.1:9460")
	cookie, csrf, _ := connect(t, s)
	if r := request(s, "POST", "/api/sessions/abc123/close", `{}`, browserHeaders("wrong"), cookie); r.Code != 403 {
		t.Fatal("CSRF allowed a session close")
	}
	if r := request(s, "POST", "/api/sessions/bad%20id/close", `{}`, browserHeaders(csrf), cookie); r.Code != 400 {
		t.Fatal("malformed session ID accepted")
	}
	if r := request(s, "POST", "/api/sessions/abc123/close-not-op", `{}`, browserHeaders(csrf), cookie); r.Code != 405 {
		t.Fatal("unknown session operation accepted")
	}
	b.err = errors.New("broker 404: SESSION_CLOSED")
	if r := request(s, "POST", "/api/sessions/abc123/close", `{}`, browserHeaders(csrf), cookie); r.Code != 404 || !strings.Contains(r.Body.String(), "SESSION_CLOSED") {
		t.Fatalf("broker close status not propagated: %d %s", r.Code, r.Body.String())
	}
	b.err = nil
	if r := request(s, "POST", "/api/sessions/abc123/close", `{}`, browserHeaders(csrf), cookie); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if b.lastMethod != "POST" || b.lastPath != "/v1/sessions/abc123/close" {
		t.Fatalf("forwarded %s %s", b.lastMethod, b.lastPath)
	}
}

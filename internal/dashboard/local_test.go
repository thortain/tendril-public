package dashboard

import (
	"strings"
	"testing"
)

func TestEndpointDashboardHasOwnerAuthAndNoControlAPI(t *testing.T) {
	s, err := NewLocal("127.0.0.1:9460", func() any { return map[string]string{"state": "Connected"} })
	if err != nil {
		t.Fatal(err)
	}
	if r := request(s, "GET", "/api/local-status", "", nil, nil); r.Code != 401 {
		t.Fatal("status accessible without owner launch")
	}
	cookie, csrf, _ := connect(t, s)
	if r := request(s, "GET", "/api/local-status", "", nil, cookie); r.Code != 200 || !strings.Contains(r.Body.String(), "Connected") {
		t.Fatal(r.Body.String())
	}
	if r := request(s, "POST", "/api/jobs", `{}`, browserHeaders(csrf), cookie); r.Code != 404 {
		t.Fatal("endpoint exposed command API")
	}
	if r := request(s, "GET", "/api/local-status", "", map[string]string{"Host": "attacker.invalid:9460"}, cookie); r.Code != 403 {
		t.Fatal("rebound hostname accepted")
	}
	if r := request(s, "GET", "/", "", nil, nil); r.Code != 200 || !strings.Contains(r.Body.String(), "This device") {
		t.Fatal("wrong endpoint UI")
	}
}

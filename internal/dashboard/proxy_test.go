package dashboard

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/thortain/tendril-public/internal/client"
	"github.com/thortain/tendril-public/internal/protocol"
)

// Adapted from the HTTPS broker fixture contributed in PR #22. Exercise the
// production client transport while retaining the dashboard's owner launch flow.
func dashboardWithTLSBroker(t *testing.T, token string, handler http.HandlerFunc) *Server {
	t.Helper()
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "expected server-side broker credential", http.StatusUnauthorized)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(upstream.Close)
	dir := t.TempDir()
	config := client.Config{URL: upstream.URL, CAFile: filepath.Join(dir, "ca.pem"), TokenFile: filepath.Join(dir, "token")}
	configBytes, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "client.json")
	files := map[string][]byte{
		config.CAFile:    pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: upstream.Certificate().Raw}),
		config.TokenFile: []byte(token),
		configPath:       configBytes,
	}
	for path, content := range files {
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	broker, err := client.New(configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(broker.HTTP.CloseIdleConnections)
	s, err := New(broker, "127.0.0.1:9460")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBrokerHTTPSProxyContract(t *testing.T) {
	const brokerToken = "fixture-broker-credential-never-for-the-browser"
	type upstreamRequest struct {
		method, path string
		query        url.Values
	}
	seen := make(chan upstreamRequest, 3)
	wantDevices := []protocol.Device{
		{ID: "same-phone", Name: "Phone", Route: "native", Profile: "termux"},
		{ID: "same-phone", Name: "Phone", Route: "adb", Profile: "adb-shell"},
	}
	wantQuery := url.Values{"device_id": {"same-phone"}, "route": {"native"}, "state": {"active"}, "limit": {"7"}, "offset": {"1"}}
	wantHistory := protocol.JobList{
		Jobs:   []protocol.JobSummary{{ID: "retained-job", DeviceID: "same-phone", Route: "native", State: "running"}},
		Total:  2,
		Offset: 1,
		Limit:  7,
		Counts: protocol.JobCounts{Total: 50, Active: 6, Succeeded: 42, Attention: 2},
	}
	s := dashboardWithTLSBroker(t, brokerToken, func(w http.ResponseWriter, r *http.Request) {
		seen <- upstreamRequest{r.Method, r.URL.Path, r.URL.Query()}
		switch r.URL.Path {
		case "/v1/devices":
			json.NewEncoder(w).Encode(wantDevices)
		case "/v1/jobs":
			json.NewEncoder(w).Encode(wantHistory)
		case "/v1/jobs/cancel-target/cancel":
			json.NewEncoder(w).Encode(protocol.Job{ID: "cancel-target", State: "running", CancellationRequested: true})
		default:
			http.NotFound(w, r)
		}
	})
	assertNoCredential := func(label string, response *httptest.ResponseRecorder) {
		t.Helper()
		if response.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", label, response.Code, response.Body.String())
		}
		if strings.Contains(response.Body.String(), brokerToken) {
			t.Fatalf("broker credential exposed in %s body", label)
		}
		for _, values := range response.Header() {
			for _, value := range values {
				if strings.Contains(value, brokerToken) {
					t.Fatalf("broker credential exposed in %s headers", label)
				}
			}
		}
	}
	assertUpstream := func(method, path string, query url.Values) {
		t.Helper()
		select {
		case got := <-seen:
			if got.method != method || got.path != path || !reflect.DeepEqual(got.query, query) {
				t.Fatalf("unexpected upstream request: %+v", got)
			}
		default:
			t.Fatal("dashboard did not reach the authenticated HTTPS broker")
		}
	}

	cookie, csrf, _ := connect(t, s)
	if strings.Contains(cookie.String(), brokerToken) {
		t.Fatal("broker credential exposed in browser session cookie")
	}
	for _, path := range []string{"/", "/app.js", "/style.css"} {
		assertNoCredential(path, request(s, "GET", path, "", nil, nil))
	}
	assertNoCredential("session", request(s, "POST", "/api/session", `{}`, browserHeaders(""), cookie))

	// Browser-supplied credentials must not replace the protected broker token.
	devices := request(s, "GET", "/api/devices", "", map[string]string{"Authorization": "Bearer browser-supplied-value"}, cookie)
	assertNoCredential("devices", devices)
	assertUpstream("GET", "/v1/devices", url.Values{})
	var inventory struct {
		Devices []protocol.Device `json:"devices"`
	}
	if err := json.Unmarshal(devices.Body.Bytes(), &inventory); err != nil || !reflect.DeepEqual(inventory.Devices, wantDevices) {
		t.Fatalf("device routes changed in transit: %s", devices.Body.String())
	}

	history := request(s, "GET", "/api/jobs?"+wantQuery.Encode(), "", nil, cookie)
	assertNoCredential("history", history)
	assertUpstream("GET", "/v1/jobs", wantQuery)
	var list protocol.JobList
	if err := json.Unmarshal(history.Body.Bytes(), &list); err != nil || !reflect.DeepEqual(list, wantHistory) {
		t.Fatalf("history envelope changed in transit: %s", history.Body.String())
	}

	cancelled := request(s, "POST", "/api/jobs/cancel-target/cancel", `{}`, browserHeaders(csrf), cookie)
	assertNoCredential("cancellation", cancelled)
	assertUpstream("POST", "/v1/jobs/cancel-target/cancel", url.Values{})
	var job protocol.Job
	if err := json.Unmarshal(cancelled.Body.Bytes(), &job); err != nil || job.ID != "cancel-target" || !job.CancellationRequested || job.State != "running" {
		t.Fatalf("cancellation request or observed state changed in transit: %s", cancelled.Body.String())
	}
}

package dashboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
	"github.com/thortain/tendril-public/internal/updatecontrol"
)

func TestControllerButtonSurvivesBrokerOutageAndDeduplicates(t *testing.T) {
	b := &fakeBroker{}
	s, _ := New(b, "127.0.0.1:9460")
	dir := t.TempDir()
	s.controllerInbox = dir
	for _, name := range []string{"public", "requests"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	status := protocol.UpdaterStatus{Installation: true, Available: true, State: "ready", Updated: time.Now()}
	data, _ := json.Marshal(status)
	if err := os.WriteFile(updatecontrol.ControllerStatusPath(dir, ""), data, 0600); err != nil {
		t.Fatal(err)
	}
	path := "/api/controller/update"
	cookie, csrf, _ := connect(t, s)
	id := strings.Repeat("1", 32)
	body := "{\"request_id\":\"" + id + "\"}"
	if w := request(s, "POST", path, body, browserHeaders("wrong"), cookie); w.Code != 403 {
		t.Fatal("CSRF check skipped")
	}
	if w := request(s, "POST", path, body, browserHeaders(csrf), nil); w.Code != 401 {
		t.Fatal("anonymous request accepted")
	}
	for _, input := range []string{`{"request_id":"../other"}`, `{"request_id":"11111111111111111111111111111111","feed":"other"}`} {
		if w := request(s, "POST", path, input, browserHeaders(csrf), cookie); w.Code != 400 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	for range 2 {
		if w := request(s, "POST", path, body, browserHeaders(csrf), cookie); w.Code != 202 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	var signal updatecontrol.Signal
	pending := updatecontrol.ControllerSignalPath(dir)
	data, err := os.ReadFile(pending)
	if err != nil || json.Unmarshal(data, &signal) != nil || signal.JobID != id {
		t.Fatal("missing original controller request")
	}
	if w := request(s, "POST", path, strings.ReplaceAll(body, "1111", "2222"), browserHeaders(csrf), cookie); w.Code != 409 {
		t.Fatal("concurrent request accepted")
	}
	status.AttemptID = id
	status.Result = "updated"
	data, _ = json.Marshal(status)
	if err := os.WriteFile(updatecontrol.ControllerStatusPath(dir, id), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(pending); err != nil {
		t.Fatal(err)
	}
	if w := request(s, "POST", path, body, browserHeaders(csrf), cookie); w.Code != 202 {
		t.Fatal("retry lost its receipt")
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatal("completed request was launched again")
	}
	if w := request(s, "GET", path+"?request_id="+id, "", nil, cookie); w.Code != 200 || !strings.Contains(w.Body.String(), `"result":"updated"`) {
		t.Fatal("retained receipt unavailable")
	}
	if b.calls != 0 {
		t.Fatal("controller path depended on broker")
	}
}

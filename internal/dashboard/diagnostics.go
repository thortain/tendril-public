package dashboard

// Diagnostics deliberately accepts metadata, never arbitrary log messages. It
// describes this companion's observations, not an endpoint's execution journal.
import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/protocol"
)

const diagnosticLimit = 512 * 1024
const diagnosticEvents = 1000

type diagnosticEvent struct {
	Actor      string    `json:"actor,omitempty"`
	Time       time.Time `json:"time"`
	Kind       string    `json:"kind"`
	Code       string    `json:"code"`
	Resource   string    `json:"resource,omitempty"`
	Method     string    `json:"method,omitempty"`
	Status     int       `json:"status,omitempty"`
	DurationMS int64     `json:"duration_ms,omitempty"`
	JobID      string    `json:"job_id,omitempty"`
	Operation  string    `json:"operation,omitempty"`
	State      string    `json:"state,omitempty"`
}

type diagnostics struct {
	mu             sync.Mutex
	root           *os.Root
	file           *os.File
	dir            string
	size           int64
	events         []diagnosticEvent
	until          time.Time
	writeFailed    bool
	last           map[string]time.Time
	jobs           map[string]string
	window         time.Time
	count, dropped int
}

func newDiagnostics() *diagnostics {
	return &diagnostics{last: map[string]time.Time{}, jobs: map[string]string{}}
}

var diagnosticID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var diagnosticVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-dev)?$`)

func oneOf(value string, choices ...string) string {
	for _, choice := range choices {
		if value == choice {
			return value
		}
	}
	return ""
}

func diagnosticResource(path string) string {
	path = strings.SplitN(path, "?", 2)[0]
	for _, prefix := range []string{"/api/", "/v1/"} {
		path = strings.TrimPrefix(path, prefix)
	}
	name := strings.SplitN(path, "/", 2)[0]
	if name = oneOf(name, "devices", "jobs", "sessions", "transfers", "session", "build", "diagnostics", "local-status"); name != "" {
		return name
	}
	return "other"
}

func diagnosticCode(message string) string {
	upper := strings.ToUpper(message)
	for _, code := range []string{"DEADLINE_EXPIRED", "UNSUPPORTED_FILE_TYPE", "PERMISSION_DENIED", "FILE_CONFLICT", "OUTCOME_UNKNOWN", "ENDPOINT_RESTART", "DEVICE_OFFLINE", "CAPABILITY_DENIED"} {
		if strings.Contains(upper, code) {
			return code
		}
	}
	switch {
	case message == "":
		return "OK"
	case strings.Contains(upper, "ACCESS IS DENIED"), strings.Contains(upper, "PERMISSION DENIED"):
		return "ACCESS_DENIED"
	case strings.Contains(upper, "NO SUCH FILE"), strings.Contains(upper, "CANNOT FIND"):
		return "PATH_NOT_FOUND"
	case strings.Contains(upper, "BROKER 404"):
		return "BROKER_FEATURE_UNAVAILABLE"
	case strings.Contains(upper, "EXIT STATUS"):
		return "COMMAND_FAILED"
	default:
		return "REQUEST_FAILED"
	}
}

// Validate on input AND reload. A tampered log cannot inject private text into
// an export, even when it happens to be valid JSON.
func cleanDiagnostic(e diagnosticEvent) diagnosticEvent {
	if !diagnosticID.MatchString(e.Actor) {
		e.Actor = ""
	}
	e.Kind = oneOf(e.Kind, "lifecycle", "mode", "broker", "http", "browser", "job_observed")
	e.Code = oneOf(e.Code, "STARTED", "STOPPED", "DEVELOPMENT_ENABLED", "DEVELOPMENT_DISABLED", "OK", "REQUEST_FAILED", "ACCESS_DENIED", "PATH_NOT_FOUND", "BROKER_FEATURE_UNAVAILABLE", "COMMAND_FAILED", "DEADLINE_EXPIRED", "UNSUPPORTED_FILE_TYPE", "PERMISSION_DENIED", "FILE_CONFLICT", "OUTCOME_UNKNOWN", "ENDPOINT_RESTART", "DEVICE_OFFLINE", "CAPABILITY_DENIED", "SCRIPT_ERROR", "UNHANDLED_REJECTION", "NETWORK_ERROR", "REQUEST_TIMEOUT", "VIEW_OPEN")
	e.Resource = oneOf(e.Resource, "devices", "jobs", "sessions", "transfers", "session", "build", "diagnostics", "local-status", "files", "live", "other")
	e.Method = oneOf(e.Method, "GET", "POST", "HEAD", "other")
	if e.Status < 100 || e.Status > 599 {
		e.Status = 0
	}
	if e.DurationMS < 0 || e.DurationMS > 3600000 {
		e.DurationMS = 0
	}
	if !diagnosticID.MatchString(e.JobID) {
		e.JobID = ""
	}
	e.Operation = oneOf(e.Operation, "exec", "files.read", "files.write", "files.stat", "files.list")
	e.State = oneOf(e.State, "queued", "accepted", "starting", "running", "succeeded", "failed", "cancelled", "timed_out", "expired", "outcome_unknown")
	return e
}

func (d *diagnostics) open(dir string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dir = dir
	root, err := os.OpenRoot(dir)
	if err != nil {
		d.writeFailed = true
		return
	}
	d.root = root
	if privateVerifyRoot(root) != nil {
		d.writeFailed = true
		return
	}
	for _, name := range []string{"diagnostics.previous.jsonl", "diagnostics.jsonl"} {
		if privateCheckTarget(filepath.Join(dir, name), false) != nil {
			continue
		}
		f, err := root.Open(name)
		if err != nil {
			continue
		}
		scan := bufio.NewScanner(io.LimitReader(f, diagnosticLimit))
		for scan.Scan() {
			var e diagnosticEvent
			if json.Unmarshal(scan.Bytes(), &e) == nil {
				e = cleanDiagnostic(e)
				if e.Kind != "" && e.Code != "" && !e.Time.IsZero() {
					d.append(e)
				}
			}
		}
		f.Close()
	}
	d.rotate()
}

func (d *diagnostics) rotate() {
	if d.file != nil {
		d.file.Close()
		d.file = nil
	}
	if d.root == nil {
		return
	}
	for _, name := range []string{"diagnostics.previous.jsonl", "diagnostics.jsonl"} {
		if err := privateCheckTarget(filepath.Join(d.dir, name), false); err != nil && !os.IsNotExist(err) {
			d.writeFailed = true
			return
		}
	}
	// Remove/rename only our two fixed files. Never truncate an existing target.
	if err := d.root.Remove("diagnostics.previous.jsonl"); err != nil && !os.IsNotExist(err) {
		d.writeFailed = true
		return
	}
	if err := d.root.Rename("diagnostics.jsonl", "diagnostics.previous.jsonl"); err != nil && !os.IsNotExist(err) {
		d.writeFailed = true
		return
	}
	f, err := d.root.OpenFile("diagnostics.jsonl", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		err = privateSecureFile(f, filepath.Join(d.dir, "diagnostics.jsonl"))
	}
	if err != nil {
		if f != nil {
			f.Close()
		}
		d.writeFailed = true
		return
	}
	d.file, d.size = f, 0
}

func (d *diagnostics) close() {
	d.record(diagnosticEvent{Kind: "lifecycle", Code: "STOPPED"}, false)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.file != nil {
		d.file.Close()
		d.file = nil
	}
	if d.root != nil {
		d.root.Close()
		d.root = nil
	}
}

func (d *diagnostics) append(e diagnosticEvent) {
	d.events = append(d.events, e)
	if len(d.events) > diagnosticEvents {
		d.events = d.events[len(d.events)-diagnosticEvents:]
	}
}

func (d *diagnostics) record(e diagnosticEvent, verbose bool) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now().UTC()
	if verbose && !now.Before(d.until) {
		return
	}
	e = cleanDiagnostic(e)
	if e.Kind == "" || e.Code == "" {
		return
	}
	if now.Sub(d.window) >= time.Minute {
		d.window, d.count = now, 0
		d.last = map[string]time.Time{}
	}
	if d.count >= 240 {
		d.dropped++
		return
	}
	// Routine failed optional polls must not drown out the useful events.
	key := e.Kind + e.Resource + e.Method + e.Code
	if e.Actor == "" && !verbose && (e.Kind == "http" || e.Kind == "broker") && now.Sub(d.last[key]) < time.Minute {
		return
	}
	d.last[key] = now
	d.count++
	e.Time = now
	d.append(e)
	if d.file == nil {
		return
	}
	b, _ := json.Marshal(e)
	b = append(b, '\n')
	if d.size+int64(len(b)) > diagnosticLimit {
		d.rotate()
	}
	if d.file == nil {
		return
	}
	n, err := d.file.Write(b)
	d.size += int64(n)
	if err != nil {
		d.writeFailed = true
	}
}

func (d *diagnostics) observe(j protocol.JobSummary) {
	if d == nil {
		return
	}
	key := j.State + diagnosticCode(j.Error)
	d.mu.Lock()
	if d.jobs[j.ID] == key {
		d.mu.Unlock()
		return
	}
	if len(d.jobs) >= 500 {
		d.jobs = map[string]string{}
	}
	d.jobs[j.ID] = key
	d.mu.Unlock()
	d.record(diagnosticEvent{Kind: "job_observed", Code: diagnosticCode(j.Error), JobID: j.ID, Operation: j.Operation, State: j.State}, false)
}

func (d *diagnostics) snapshot() map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	events := append([]diagnosticEvent{}, d.events...)
	return map[string]any{"events": events, "development": time.Now().Before(d.until), "development_until": d.until, "persistent": d.file != nil && !d.writeFailed, "write_failed": d.writeFailed, "dropped": d.dropped, "max_disk_bytes": 2 * diagnosticLimit, "max_events": diagnosticEvents}
}

type diagnosticBroker struct {
	next Broker
	d    *diagnostics
}

func (b diagnosticBroker) Call(ctx context.Context, method, path string, in, out any) error {
	start := time.Now()
	err := b.next.Call(ctx, method, path, in, out)
	code := "OK"
	if err != nil {
		code = diagnosticCode(err.Error())
	}
	b.d.record(diagnosticEvent{Kind: "broker", Code: code, Resource: diagnosticResource(path), Method: method, DurationMS: time.Since(start).Milliseconds()}, err == nil)
	if err == nil {
		switch v := out.(type) {
		case *protocol.Job:
			b.d.observe(protocol.JobSummary{ID: v.ID, State: v.State, Operation: v.Request.Operation, Error: v.Result.Error})
		case *protocol.JobList:
			for _, j := range v.Jobs {
				b.d.observe(j)
			}
		}
	}
	return err
}

type diagnosticResponse struct {
	http.ResponseWriter
	status int
	actor  string
}

func (w *diagnosticResponse) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}
func (w *diagnosticResponse) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(p)
}

func (s *Server) diagnosticsAPI(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/api/diagnostics" && r.URL.Path != "/api/diagnostics/export" && r.URL.Path != "/api/diagnostics/browser" {
		return false
	}
	d := s.diagnostics
	if r.Method == "POST" && r.URL.Path == "/api/diagnostics" {
		var in struct {
			Enabled bool `json:"enabled"`
		}
		if readJSON(w, r, &in) != nil {
			failure(w, 400, "invalid diagnostics option")
			return true
		}
		d.mu.Lock()
		d.until = time.Time{}
		if in.Enabled {
			d.until = time.Now().UTC().Add(30 * time.Minute)
		}
		d.mu.Unlock()
		code := "DEVELOPMENT_DISABLED"
		if in.Enabled {
			code = "DEVELOPMENT_ENABLED"
		}
		d.record(diagnosticEvent{Kind: "mode", Code: code}, false)
	} else if r.Method == "POST" && r.URL.Path == "/api/diagnostics/browser" {
		var in struct {
			Code string `json:"code"`
			View string `json:"view"`
		}
		if readJSON(w, r, &in) != nil || oneOf(in.Code, "SCRIPT_ERROR", "UNHANDLED_REJECTION", "NETWORK_ERROR", "REQUEST_TIMEOUT", "VIEW_OPEN") == "" || oneOf(in.View, "devices", "jobs", "files", "live", "diagnostics") == "" {
			failure(w, 400, "unknown browser diagnostic")
			return true
		}
		d.record(diagnosticEvent{Kind: "browser", Code: in.Code, Resource: in.View}, true)
		reply(w, 202, map[string]bool{"accepted": true})
		return true
	} else if r.Method != "GET" {
		failure(w, 405, "method not allowed")
		return true
	}
	out := d.snapshot()
	out["build"] = buildinfo.Current(protocol.BuildVersion)
	out["scope"] = "Local companion observations; endpoint journals and arbitrary application logs are not collected."
	if r.URL.Path == "/api/diagnostics/export" {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		var jobs protocol.JobList
		var devices []protocol.Device
		if s.broker != nil && s.broker.Call(ctx, "GET", "/v1/jobs?limit=100", nil, &jobs) == nil {
			safe := []map[string]any{}
			for _, j := range jobs.Jobs {
				e := cleanDiagnostic(diagnosticEvent{Kind: "job_observed", Code: diagnosticCode(j.Error), JobID: j.ID, Operation: j.Operation, State: j.State})
				safe = append(safe, map[string]any{"job_id": e.JobID, "operation": e.Operation, "state": e.State, "error_code": e.Code, "created": j.Created, "updated": j.Updated, "accepted_at": j.AcceptedAt, "started_at": j.StartedAt, "finished_at": j.FinishedAt, "start_deadline": j.Expires, "timeout_ms": j.TimeoutMS})
			}
			out["recent_jobs"] = safe
		} else {
			out["jobs_unavailable"] = true
		}
		if s.broker != nil && s.broker.Call(ctx, "GET", "/v1/devices", nil, &devices) == nil {
			safe := []map[string]any{}
			for _, device := range devices {
				h := sha256.Sum256([]byte(device.ID))
				version := device.Version
				if !diagnosticVersion.MatchString(version) {
					version = "unreported"
				}
				safe = append(safe, map[string]any{"device_ref": hex.EncodeToString(h[:6]), "online": device.Online, "route": oneOf(device.Route, "native", "termux", "adb"), "os": oneOf(device.Identity.OS, "windows", "linux", "android"), "version": version})
			}
			out["devices"] = safe
		} else {
			out["devices_unavailable"] = true
		}
		out["exported_at"] = time.Now().UTC()
		w.Header().Set("Content-Disposition", `attachment; filename="tendril-diagnostics.json"`)
	}
	reply(w, 200, out)
	return true
}

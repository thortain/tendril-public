// Package dashboard provides the local browser interface to the existing broker.
package dashboard

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/protocol"
)

//go:embed web/* local/*
var assets embed.FS

type Broker interface {
	Call(context.Context, string, string, any, any) error
}

type session struct {
	csrf      string
	expires   time.Time
	idleUntil time.Time
	operator  string
	actor     string
}

type Server struct {
	controllerInbox          string
	deviceControls           *deviceControls
	diagnostics              *diagnostics
	localStatus              func() any
	broker                   Broker
	address, port, launchKey string
	mu                       sync.Mutex
	sessions                 map[string]session
	now                      func() time.Time
	signIn                   *operatorSignIn
	launches                 map[string]time.Time
	files                    http.Handler
}

func secret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("system random source unavailable")
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func New(b Broker, address string) (*Server, error) {
	host, port, err := net.SplitHostPort(address)
	n, parseErr := strconv.Atoi(port)
	if err != nil || host != "127.0.0.1" || parseErr != nil || n < 1 || n > 65535 {
		return nil, errors.New("dashboard listener must be 127.0.0.1 with an explicit port")
	}
	web, err := fs.Sub(assets, "web")
	if err != nil {
		return nil, err
	}
	d := newDiagnostics()
	if b != nil {
		b = diagnosticBroker{next: b, d: d}
	}
	return &Server{deviceControls: newDeviceControls(), diagnostics: d, broker: b, address: address, port: port, launchKey: secret(), now: time.Now, sessions: map[string]session{}, launches: map[string]time.Time{}, files: http.FileServer(http.FS(web))}, nil
}

// Serve binds before publishing a new owner-only launcher key. A second process
// cannot replace the key for a listener it does not own.
func (s *Server) Serve(ctx context.Context, stateDir string) error {
	if !filepath.IsAbs(stateDir) {
		return errors.New("dashboard state directory must be absolute")
	}
	ln, err := net.Listen("tcp4", s.address)
	if err != nil {
		return err
	}
	defer ln.Close()
	if err = writeLauncherKey(stateDir, s.port, s.launchKey); err != nil {
		return err
	}
	if err = s.deviceControls.open(stateDir); err != nil {
		return err
	}
	s.diagnostics.open(stateDir)
	s.diagnostics.record(diagnosticEvent{Kind: "lifecycle", Code: "STARTED"}, false)
	defer s.diagnostics.close()
	server := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 * 1024}
	go func() {
		<-ctx.Done()
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server.Shutdown(stop)
	}()
	err = server.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
func failure(w http.ResponseWriter, code int, message string) {
	reply(w, code, map[string]any{"error": message})
}

func readJSON(w http.ResponseWriter, r *http.Request, out any) error {
	if strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
		return errors.New("application/json required")
	}
	r.Body = http.MaxBytesReader(w, r.Body, 512*1024)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return errors.New("invalid or oversized JSON request")
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("extra request content")
	}
	return nil
}

func (s *Server) sameOrigin(r *http.Request, required bool) bool {
	origin := r.Header.Get("Origin")
	if (required || origin != "") && origin != "http://"+r.Host {
		return false
	}
	site := r.Header.Get("Sec-Fetch-Site")
	return site == "" || site == "same-origin"
}

func (s *Server) getSession(r *http.Request) (session, bool) {
	c, err := r.Cookie(s.cookieName())
	if err != nil {
		return session{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.sessions[c.Value]
	return value, ok && value.valid(s.now())
}

func (s *Server) prune() {
	now := s.now()
	for k, v := range s.sessions {
		if !v.valid(now) {
			delete(s.sessions, k)
		}
	}
	for k, v := range s.launches {
		if !now.Before(v) {
			delete(s.launches, k)
		}
	}
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observed := &diagnosticResponse{ResponseWriter: w}
		w = observed
		start := time.Now()
		defer func() {
			if !strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/api/diagnostics") {
				return
			}
			code := "OK"
			if observed.status >= 400 {
				code = "REQUEST_FAILED"
			}
			s.diagnostics.record(diagnosticEvent{Kind: "http", Code: code, Resource: diagnosticResource(r.URL.Path), Method: r.Method, Status: observed.status, DurationMS: time.Since(start).Milliseconds(), Actor: observed.actor}, observed.status < 400 && observed.actor == "")
		}()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		peer, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || !net.ParseIP(peer).IsLoopback() || (r.Host != "127.0.0.1:"+s.port && r.Host != "localhost:"+s.port) || r.URL.Host != "" {
			failure(w, http.StatusForbidden, "local dashboard host required")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			s.api(w, r)
			return
		}
		if s.signIn != nil && r.Host != s.address && r.Method == "GET" && r.URL.Path == "/" {
			http.Redirect(w, r, "http://"+s.address+"/", http.StatusSeeOther)
			return
		}
		if r.URL.Path == "/auth/callback" && r.Method == "GET" && s.signIn != nil && r.Host == s.address {
			s.operatorCallback(w, r)
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			failure(w, 405, "method not allowed")
			return
		}
		if r.URL.Path == "/healthz" {
			reply(w, 200, map[string]string{"status": "ok"})
			return
		}
		// Only embedded files can be served; no filesystem, directory listings or
		// fallback HTML routes are exposed.
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		if strings.Contains(name, "/") || name == "." || name == ".." {
			http.NotFound(w, r)
			return
		}
		if _, err := fs.Stat(assets, "web/"+name); err != nil {
			http.NotFound(w, r)
			return
		}
		s.files.ServeHTTP(w, r)
	})
}

func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/launch-proof" && r.Method == "POST" {
		// Prove possession before a local launcher sends its bearer credential.
		// Another account can bind an idle loopback port but cannot read the key.
		if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
			failure(w, 401, "local launcher proof required")
			return
		}
		nonce := r.Header.Get("X-Tendril-Nonce")
		if len(nonce) != 43 {
			failure(w, 400, "invalid launcher nonce")
			return
		}
		decoded, err := base64.RawURLEncoding.Strict().DecodeString(nonce)
		if err != nil || len(decoded) != 32 {
			failure(w, 400, "invalid launcher nonce")
			return
		}
		mac := hmac.New(sha256.New, []byte(s.launchKey))
		mac.Write([]byte("tendril-launch-proof-v1:" + nonce))
		reply(w, 200, map[string]string{"proof": base64.RawURLEncoding.EncodeToString(mac.Sum(nil))})
		return
	}
	if r.URL.Path == "/api/launch" && r.Method == "POST" {
		if s.signIn != nil {
			failure(w, 403, "Operator sign-in required.")
			return
		}
		// The local launcher proves OS-account access to a protected file. No
		// browser origin may mint a launch ticket, even with a guessed header.
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.launchKey)) != 1 {
			failure(w, 401, "local launcher authorization required")
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.prune()
		if len(s.launches) >= 32 {
			failure(w, 429, "too many pending launches")
			return
		}
		code := secret()
		s.launches[code] = s.now().Add(time.Minute)
		// A distinct, non-authorizing query nonce forces a new document load.
		// Fragment-only navigation would leave an older dashboard script running.
		reply(w, 200, map[string]string{"url": "http://127.0.0.1:" + s.port + "/?launch=" + secret() + "#connect=" + code})
		return
	}
	if !s.sameOrigin(r, r.Method != "GET") {
		failure(w, 403, "same-origin browser request required")
		return
	}
	if r.URL.Path == "/api/sign-in" && r.Method == "POST" && s.signIn != nil && r.Host == s.address {
		s.startOperatorSignIn(w)
		return
	}
	if r.URL.Path == "/api/session" && r.Method == "POST" {
		var input struct {
			Code string `json:"code,omitempty"`
		}
		if err := readJSON(w, r, &input); err != nil {
			failure(w, 400, err.Error())
			return
		}
		if current, ok := s.getSession(r); ok && input.Code == "" {
			s.sessionReply(w, current)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.prune()
		expires, ok := s.launches[input.Code]
		if s.signIn != nil || !ok || !s.now().Before(expires) {
			s.signInRequired(w)
			return
		}
		delete(s.launches, input.Code)
		current, ok := s.issueSession(w, r, s.now(), "", "")
		if ok {
			s.sessionReply(w, current)
		}
		return
	}
	current, ok := s.getSession(r)
	if !ok {
		s.signInRequired(w)
		return
	}
	if current.actor != "" {
		w.Header().Set("X-Tendril-Operator", current.actor)
	}
	s.sessionDeadline(w, current)
	if r.Method != "GET" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Tendril-CSRF")), []byte(current.csrf)) != 1 {
		reply(w, 403, map[string]string{"code": "SESSION_CHANGED", "error": "Your browser session changed. The action was not sent."})
		return
	}
	if s.browserSessionAction(w, r) {
		return
	}
	if r.Method != "GET" && current.actor != "" {
		w.(*diagnosticResponse).actor = current.actor
	}
	if s.diagnosticsAPI(w, r) {
		return
	}
	if r.Method == "GET" && r.URL.Path == "/api/build" {
		reply(w, 200, buildinfo.Current(protocol.BuildVersion))
		return
	}
	if s.localStatus != nil {
		if r.Method == "GET" && r.URL.Path == "/api/local-status" {
			reply(w, 200, s.localStatus())
		} else {
			failure(w, 404, "endpoint dashboard is read-only")
		}
		return
	}
	if r.URL.Path == "/api/controller/update" {
		s.controllerUpdateAPI(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	if s.deviceAPI(ctx, w, r) {
		return
	}
	switch {
	case r.Method == "GET" && r.URL.Path == "/api/devices":
		var devices []protocol.Device
		if err := s.broker.Call(ctx, "GET", "/v1/devices", nil, &devices); err != nil {
			upstreamFailure(w, err, "")
			return
		}
		if devices == nil {
			devices = []protocol.Device{}
		}
		reply(w, 200, map[string]any{"devices": devices})
	case r.Method == "GET" && r.URL.Path == "/api/sessions":
		var sv struct {
			Sessions []protocol.SessionStatus `json:"sessions"`
		}
		if err := s.broker.Call(ctx, "GET", "/v1/sessions", nil, &sv); err != nil {
			failure(w, 502, err.Error())
			return
		}
		if sv.Sessions == nil {
			sv.Sessions = []protocol.SessionStatus{}
		}
		reply(w, 200, map[string]any{"sessions": sv.Sessions})
	case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/api/sessions/"):
		// Operator close of another client's terminal session, mirroring the
		// job-cancel boundary: session cookie plus CSRF, proxied to the
		// broker close API. The dashboard itself holds no session state.
		id := strings.TrimPrefix(r.URL.Path, "/api/sessions/")
		if !strings.HasSuffix(id, "/close") {
			failure(w, 405, "method not allowed")
			return
		}
		id = strings.TrimSuffix(id, "/close")
		if !sessionID.MatchString(id) {
			failure(w, 400, "invalid session ID")
			return
		}
		var input struct{}
		if err := readJSON(w, r, &input); err != nil {
			failure(w, 400, err.Error())
			return
		}
		var out map[string]any
		if err := s.broker.Call(ctx, "POST", "/v1/sessions/"+url.PathEscape(id)+"/close", input, &out); err != nil {
			upstreamFailure(w, err, "")
			return
		}
		reply(w, 200, map[string]any{"session_id": id, "close_requested": true})
	case r.Method == "GET" && r.URL.Path == "/api/transfers":
		var tv struct {
			Transfers []protocol.Transfer `json:"transfers"`
		}
		if err := s.broker.Call(ctx, "GET", "/v1/transfers", nil, &tv); err != nil {
			upstreamFailure(w, err, "")
			return
		}
		if tv.Transfers == nil {
			tv.Transfers = []protocol.Transfer{}
		}
		reply(w, 200, map[string]any{"transfers": tv.Transfers})
	case r.Method == "GET" && r.URL.Path == "/api/jobs":
		var jobs protocol.JobList
		if err := s.broker.Call(ctx, "GET", "/v1/jobs?"+r.URL.RawQuery, nil, &jobs); err != nil {
			upstreamFailure(w, err, "")
			return
		}
		reply(w, 200, jobs)
	case r.Method == "POST" && r.URL.Path == "/api/jobs":
		var request protocol.Request
		if err := readJSON(w, r, &request); err != nil {
			failure(w, 400, err.Error())
			return
		}
		if err := request.Validate(); err != nil {
			failure(w, 400, err.Error())
			return
		}
		var job protocol.Job
		if err := s.broker.Call(ctx, "POST", "/v1/jobs", request, &job); err != nil {
			upstreamFailure(w, err, request.RequestID)
			return
		}
		reply(w, 202, job)
	case strings.HasPrefix(r.URL.Path, "/api/jobs/"):
		id := strings.TrimPrefix(r.URL.Path, "/api/jobs/")
		path := "/v1/jobs/"
		var input struct{}
		if r.Method == "POST" && strings.HasSuffix(id, "/cancel") {
			id = strings.TrimSuffix(id, "/cancel")
			if err := readJSON(w, r, &input); err != nil {
				failure(w, 400, err.Error())
				return
			}
			path += url.PathEscape(id) + "/cancel"
		} else if r.Method == "GET" {
			path += url.PathEscape(id)
		} else {
			failure(w, 405, "method not allowed")
			return
		}
		if !jobID.MatchString(id) {
			failure(w, 400, "invalid job ID")
			return
		}
		var job protocol.Job
		if err := s.broker.Call(ctx, r.Method, path, nil, &job); err != nil {
			upstreamFailure(w, err, "")
			return
		}
		reply(w, 200, job)
	default:
		failure(w, 404, "dashboard operation not found")
	}
}

var jobID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var sessionID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func upstreamFailure(w http.ResponseWriter, err error, requestID string) {
	status := http.StatusBadGateway
	var brokerStatus int
	if _, scanErr := fmt.Sscanf(err.Error(), "broker %d:", &brokerStatus); scanErr == nil && (brokerStatus == 400 || brokerStatus == 403 || brokerStatus == 404 || brokerStatus == 409) {
		status = brokerStatus
	}
	message := err.Error()
	if len(message) > 4096 {
		message = message[:4096]
	}
	reply(w, status, map[string]any{"error": message, "request_id": requestID, "outcome_uncertain": requestID != "" && status == http.StatusBadGateway})
}

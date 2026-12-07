package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/thortain/tendril-public/internal/broker"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/client"
	"github.com/thortain/tendril-public/internal/dashboard"
	"github.com/thortain/tendril-public/internal/protocol"
	"github.com/thortain/tendril-public/internal/transferqueue"
	"github.com/thortain/tendril-public/internal/update"
	"golang.org/x/term"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// runTerminal drives one interactive session: stdin toward the device,
// polled device output toward stdout. Ctrl-] detaches locally and closes
// the session; the OS process on the device is governed by the session's
// own lifetime guarantees documented in OPERATIONS.
func runTerminal(ctx context.Context, c *client.Client, id string) error {
	defer func() { _ = c.SessionClose(context.WithoutCancel(ctx), id) }()
	tty := term.IsTerminal(int(os.Stdin.Fd()))
	if tty {
		oldState, e := term.MakeRaw(int(os.Stdin.Fd()))
		if e != nil {
			return fmt.Errorf("TERMINAL_RAW_FAILED: %w", e)
		}
		defer term.Restore(int(os.Stdin.Fd()), oldState)
	}
	if tty {
		// Geometry follows the client terminal while attached: every
		// resize is forwarded as a resize frame, so full-screen remote
		// programs see the real window.
		if sig := winchSignal(); sig != nil {
			ch := make(chan os.Signal, 1)
			signal.Notify(ch, sig)
			defer signal.Stop(ch)
			go func() {
				for range ch {
					if w, hh, he := term.GetSize(int(os.Stdin.Fd())); he == nil && w > 0 && hh > 0 {
						_ = c.SessionResize(ctx, id, int32(w), int32(hh))
					}
				}
			}()
		}
	}
	done := make(chan struct{})
	// ConPTY swallows input written before the shell has an input reader
	// (proved by ordering in CI): hold keystrokes until the device shows
	// its first output, with a bounded grace so an input-first session
	// still gets everything typed after it.
	started := make(chan struct{})
	var startOnce sync.Once
	markStarted := func() { startOnce.Do(func() { close(started) }) }
	grace := time.AfterFunc(3*time.Second, markStarted)
	defer grace.Stop()
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			n, e := os.Stdin.Read(buf)
			if n > 0 {
				select {
				case <-started:
				case <-ctx.Done():
					return
				}
				chunk := buf[:n]
				if i := indexOf(chunk, 0x1d); i >= 0 { // Ctrl-] detaches
					if i > 0 {
						_ = c.SessionInput(ctx, id, chunk[:i])
					}
					return
				}
				if e := c.SessionInput(ctx, id, chunk); e != nil {
					return
				}
			}
			if e != nil {
				_ = c.SessionClose(context.WithoutCancel(ctx), id)
				return
			}
		}
	}()
	var exitCode int32
	var shedReported int64
	endExplained := false // did an end frame already carry the endpoint or broker account?
	for {
		frames, closed, dropped, reason, e := c.SessionPoll(ctx, id, "2s")
		if e != nil {
			return e
		}
		shedReported = reportShed(os.Stderr, shedReported, dropped)
		for _, f := range frames {
			switch f.Op {
			case "output":
				markStarted()
				_, _ = os.Stdout.Write(f.Data)
			case "closed":
				exitCode = f.Exit
				if f.Error != "" {
					fmt.Fprintln(os.Stderr, f.Error)
					endExplained = true
				}
			case "error":
				fmt.Fprintln(os.Stderr, f.Error)
			}
		}
		if closed {
			// #154: the broker can know a session is over before any poller has
			// seen an end frame - the device stream ended, the epoch was replaced,
			// the idle bound passed. Say which, or a lost shell reads as a clean exit.
			if note := sessionEndNote(reason, endExplained); note != "" {
				fmt.Fprintln(os.Stderr, note)
			}
			if exitCode != 0 {
				return &terminalExit{code: exitCode}
			}
			return nil
		}
		select {
		case <-done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
	}
}

type terminalExit struct{ code int32 }

func (t *terminalExit) Error() string { return fmt.Sprintf("terminal exited with status %d", t.code) }

func indexOf(b []byte, v byte) int {
	for i, x := range b {
		if x == v {
			return i
		}
	}
	return -1
}

// safeFileName keeps a broker-supplied ID from becoming a path: a job ID is
// minted by the broker, but the controller should not turn a stray separator
// into a write outside the requested directory.
func safeFileName(s string) bool {
	if s == "" || len(s) > 200 || strings.HasPrefix(s, ".") {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// writeJobResult writes a terminal job's captured bytes into dir as raw files
// and returns a summary an operator can act on. The bytes go out exactly as the
// endpoint reported them: no re-encoding, no trailing newline, no UTF-8
// coercion - Encoding records what the bytes claim to be, and a program that
// emitted binary or a Windows code page must not be silently mangled into text.
func writeJobResult(dir string, j protocol.Job) (map[string]any, error) {
	if j.HistoryPruned {
		return nil, errors.New("RESULT_PRUNED: full output is no longer retained; inspect the job receipt instead")
	}
	if !protocol.Terminal(j.State) {
		return nil, fmt.Errorf("job %s is %s: no captured output exists until the job settles", j.ID, j.State)
	}
	if !safeFileName(j.ID) {
		return nil, fmt.Errorf("job id %q cannot be used as a file name", j.ID)
	}
	if e := os.MkdirAll(dir, 0o700); e != nil {
		return nil, e
	}
	// A nil stream means the endpoint captured nothing for it; an empty stream
	// means it captured zero bytes. Those are different facts, so only the
	// first skips its file, and the summary names what was actually written.
	streams := []struct {
		name    string
		data    []byte
		present bool
	}{
		{"stdout", j.Result.Stdout, j.Result.Stdout != nil},
		{"stderr", j.Result.Stderr, j.Result.Stderr != nil},
		{"content", j.Result.Content, j.Result.Content != nil},
	}
	written := map[string]int64{}
	captured := []string{}
	for _, s := range streams {
		if !s.present {
			continue
		}
		p := filepath.Join(dir, j.ID+"."+s.name)
		if e := os.WriteFile(p, s.data, 0o600); e != nil {
			return nil, e
		}
		written[s.name] = int64(len(s.data))
		captured = append(captured, s.name)
	}
	return map[string]any{
		"job_id":      j.ID,
		"state":       j.State,
		"exit_code":   j.Result.ExitCode,
		"encoding":    j.Result.Encoding,
		"truncated":   j.Result.Truncated,
		"termination": j.Result.Termination,
		"error":       j.Result.Error,
		"sha256":      j.Result.SHA256,
		"size":        j.Result.Size,
		"captured":    captured,
		"bytes":       written,
		"dir":         dir,
	}, nil
}

// resolveRequestID turns a request-id lookup into one job id or an honest
// refusal. The broker keeps request_id UNIQUE, so a page holding more than one
// match means the store no longer matches this contract, and guessing newest
// would silently pick a different operation than the one the caller asked
// about.
func resolveRequestID(requestID string, list protocol.JobList) (string, error) {
	switch len(list.Jobs) {
	case 1:
		return list.Jobs[0].ID, nil
	case 0:
		return "", fmt.Errorf("no job recorded for request id %q: it was never submitted to this broker, or its record has aged out of retention", requestID)
	default:
		ids := make([]string, 0, len(list.Jobs))
		for _, j := range list.Jobs {
			ids = append(ids, j.ID)
		}
		return "", fmt.Errorf("request id %q matched %d job records (%s): request ids are meant to be unique, so name one with -id", requestID, len(ids), strings.Join(ids, ", "))
	}
}

// reportShed announces newly discarded output frames on w and returns the new
// high-water mark. The transcript goes to stdout; the gap in it is announced on
// stderr, so a pipeline consuming the transcript still receives clean bytes while
// whoever is watching is told the record is incomplete. Only the increase is
// reported: the broker counter is cumulative, so repeating the same total would
// read as fresh loss on every poll.
// sessionEndNote explains, on stderr, why the broker ended a terminal session
// when no end frame carried an account for it (#154) - the endpoint may be
// dead, so it is the broker that synthesizes the frame. Without it, a
// device whose stream vanished is indistinguishable from a shell the operator
// exited cleanly: the transcript simply stops. Nothing is printed when the
// endpoint already said why, or when the broker had no reason to report - an
// ordinary close is not a finding.
func sessionEndNote(reason string, endExplained bool) string {
	if endExplained || reason == "" {
		return ""
	}
	return "tendril: session ended without an account from the endpoint: " + reason
}

func reportShed(w io.Writer, reported, dropped int64) int64 {
	if dropped <= reported {
		return reported
	}
	fmt.Fprintf(w, "tendril: %d output frame(s) shed by the broker; the transcript is incomplete\n", dropped-reported)
	return dropped
}

func output(v any) { e := json.NewEncoder(os.Stdout); e.SetIndent("", "  "); e.Encode(v) }
func load(path string, v any) error {
	b, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}

// runDashboardLaunch keeps the CLI thin: the handshake itself lives in
// internal/dashboard so shortcuts, tray menus and notifications share it.
func runDashboardLaunch(ctx context.Context, stateDir string, port int, open bool) error {
	url, e := dashboard.LaunchTicket(ctx, stateDir, port)
	if e != nil {
		return e
	}
	opened := false
	if open {
		e = dashboard.OpenURL(url)
		opened = e == nil
		if e != nil {
			fmt.Fprintf(os.Stderr, "warning: could not hand the URL to a desktop opener (%v); open it in a browser yourself\n", e)
		}
	}
	output(map[string]any{"url": url, "one_use": true, "opened": opened})
	return nil
}

func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: tendril version|init|management|devices|sessions|session-close|transfers|queue-import|queue-status|queue-list|queue-retry|queue-run|dashboard-launch|terminal|enroll|submit|job|jobs|cancel|revoke|upload|download|update|mcp [options]")
	}
	mode := os.Args[1]
	if mode == "management" {
		return runManagement(os.Args[2:])
	}
	if mode == "version" {
		fmt.Printf("%s (wire protocol %s)\n", protocol.BuildVersion, protocol.Version)
		return nil
	}
	fs := flag.NewFlagSet(mode, flag.ContinueOnError)
	cfg := fs.String("config", "", "client config path")
	file := fs.String("file", "", "JSON input path")
	out := fs.String("out", "", "protected output path")
	id := fs.String("id", "", "job ID")
	wait := fs.Duration("wait", 10*time.Second, "bounded job wait")
	state := fs.String("state", "", "host state directory")
	dashPort := fs.Int("port", 9460, "dashboard loopback port (dashboard-launch)")
	dashOpen := fs.Bool("open", true, "hand the launch URL to the desktop opener (dashboard-launch)")
	listen := fs.String("listen", "", "private device listener")
	api := fs.String("api", "127.0.0.1:9444", "loopback HTTPS API")
	name := fs.String("server-name", "", "TLS DNS name")
	cidr := fs.String("allow-cidr", "", "private client CIDR")
	local := fs.String("local", "", "local file for upload")
	remote := fs.String("remote", "", "target path on the device")
	deviceID := fs.String("device", "", "target device ID")
	route := fs.String("route", "", "target route")
	profile := fs.String("profile", "operator", "execution profile")
	wmode := fs.String("mode", "create", "transfer finalization: create or replace")
	requestID := fs.String("request-id", "", "stable upload ID (re-running with the same ID resumes)")
	expectedSHA := fs.String("expected-sha256", "", "replace precondition hash for transfer")
	key := fs.String("key", "", "Ed25519 signing key file (hex, private)")
	pubkey := fs.String("pubkey", "", "pinned Ed25519 signing public key file (hex)")
	envelope := fs.String("envelope", "", "signed update envelope path")
	component := fs.String("component", "", "required installed role for signed binary verification")
	baseURL := fs.String("base-url", "", "artifact base URL for fetch")
	binary := fs.String("binary", "", "current binary path (update swap)")
	staged := fs.String("staged", "", "staged candidate path (update swap)")
	expectVersion := fs.String("expect-version", "", "version the candidate must report (update swap)")
	allowDowngrade := fs.Bool("allow-downgrade", false, "accept an older signed version")
	tshell := fs.String("shell", "", "terminal shell override (endpoint default applies)")
	tcols := fs.Int("cols", 80, "terminal columns")
	trows := fs.Int("rows", 24, "terminal rows")
	resultDir := fs.String("result-dir", "", "write a terminal job's captured bytes into this directory (job; implies -wait)")
	jobState := fs.String("job-state", "", "job history filter: an exact state, active, or the attention aggregate")
	trState := fs.String("transfer-state", "", "transfer state or the active/attention aggregate (transfers)")
	trDirection := fs.String("direction", "", "transfer direction: upload or download (transfers)")
	queueDB := fs.String("queue-db", "", "absolute private SQLite transfer queue path")
	queueBatch := fs.String("batch", "", "stable transfer batch identifier (queue-import)")
	queueWorkers := fs.Int("workers", 4, "parallel transfers, 1..20 (queue-run)")
	queueWatch := fs.Bool("watch", false, "wait for new or retryable work until interrupted (queue-run)")
	queueState := fs.String("queue-state", "", "queued, running, succeeded or attention (queue-list)")
	queueAfter := fs.Int64("after", 0, "exclusive sequence cursor (queue-list)")
	// One page pair for both list verbs: jobs validates 1-100, transfers 1-500,
	// and the broker's own default page is 50 either way.
	limit := fs.Int("limit", 50, "list page size (jobs 1-100, transfers 1-500)")
	offset := fs.Int("offset", 0, "list offset")
	capOnly := fs.Bool("capacity", false, "print broker storage/relay capacity instead of the list (jobs/sessions)")
	since := fs.String("since", "", "inclusive created-time lower bound for job history (RFC3339, e.g. 2026-10-31T09:00:00Z)")
	until := fs.String("until", "", "inclusive created-time upper bound for job history (RFC3339)")
	parseArgs := os.Args[2:]
	updateAction := ""
	if mode == "update" && len(parseArgs) > 0 && !strings.HasPrefix(parseArgs[0], "-") {
		updateAction, parseArgs = parseArgs[0], parseArgs[1:]
	}
	if e := fs.Parse(parseArgs); e != nil {
		return e
	}
	if mode == "update" {
		return runUpdate(updateAction, *key, *pubkey, *envelope, *baseURL, *allowDowngrade, *file, *out, *binary, *staged, *expectVersion, *component)
	}
	if mode == "init" {
		if *out == "" || *state == "" || *listen == "" || *cidr == "" {
			return errors.New("init requires -out client-config -state -listen -server-name -allow-cidr")
		}
		return broker.Init(broker.Config{StateDir: *state, Listen: *listen, API: *api, ServerName: *name, AllowedCIDRs: []string{*cidr}}, *out)
	}
	if mode == "dashboard-launch" {
		// Talks to the dashboard, not the broker: no client config needed.
		return runDashboardLaunch(context.Background(), *state, *dashPort, *dashOpen)
	}
	if mode == "queue-import" || mode == "queue-status" || mode == "queue-list" || mode == "queue-retry" || mode == "queue-run" {
		q, err := transferqueue.Open(*queueDB)
		if err != nil {
			return err
		}
		defer q.Close()
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		switch mode {
		case "queue-import":
			if *file == "" {
				return errors.New("queue-import requires -file JSONL and -batch")
			}
			input, err := os.Open(*file)
			if err != nil {
				return err
			}
			defer input.Close()
			count, err := q.ImportJSONL(ctx, *queueBatch, input)
			if err == nil {
				output(map[string]any{"batch": *queueBatch, "items": count})
			}
			return err
		case "queue-status":
			counts, err := q.Counts(ctx)
			if err == nil {
				output(counts)
			}
			return err
		case "queue-list":
			entries, err := q.List(ctx, *queueState, *queueAfter, *limit)
			if err == nil {
				output(entries)
			}
			return err
		case "queue-retry":
			seq, err := strconv.ParseInt(*id, 10, 64)
			if err != nil {
				return errors.New("queue-retry requires numeric -id sequence")
			}
			return q.Retry(ctx, seq)
		case "queue-run":
			c, err := client.New(*cfg)
			if err != nil {
				return err
			}
			return q.Run(ctx, c, *queueWorkers, *queueWatch)
		}
	}
	c, e := client.New(*cfg)
	if e != nil {
		return e
	}
	ctx := context.Background()
	switch mode {
	case "sessions":
		if *capOnly {
			// Why the live list looks shorter than a full table: closed entries
			// still hold a slot until a poller drains them.
			var capacity protocol.SessionCapacity
			e = c.Call(ctx, "GET", "/v1/sessions/capacity", nil, &capacity)
			if e == nil {
				output(capacity)
			}
			return e
		}
		var v struct {
			Sessions []protocol.SessionStatus `json:"sessions"`
		}
		e = c.Call(ctx, "GET", "/v1/sessions", nil, &v)
		if e == nil {
			output(v.Sessions)
		}
	case "session-close":
		// Operator-side close: a stuck interactive session can be ended
		// without the original client. The endpoint tears the shell down.
		if *id == "" {
			return errors.New("session-close requires -id")
		}
		var v map[string]any
		e = c.Call(ctx, "POST", "/v1/sessions/"+*id+"/close", map[string]any{}, &v)
		if e == nil {
			output(v)
		}
	case "transfers":
		// The whole envelope is printed: counts are global, and an operator
		// checking a filtered page needs the unfiltered totals to compare.
		tv, e2 := c.ListTransfers(ctx, client.TransferListFilter{
			DeviceID:  *deviceID,
			Route:     *route,
			Direction: *trDirection,
			State:     *trState,
			Limit:     *limit,
			Offset:    *offset,
		})
		if e2 == nil {
			output(tv)
		}
		e = e2
	case "terminal":
		if *deviceID == "" {
			return fmt.Errorf("terminal requires -device (and -route)")
		}
		tRoute := *route
		if tRoute == "" {
			tRoute = "native"
		}
		var sid string
		cols, rows := *tcols, *trows
		if term.IsTerminal(int(os.Stdin.Fd())) {
			// A real terminal knows its own size; flags then serve only
			// scripted (non-TTY) sessions.
			if w, hh, he := term.GetSize(int(os.Stdin.Fd())); he == nil && w > 0 && hh > 0 {
				cols, rows = w, hh
			}
		}
		sid, e = c.SessionOpen(ctx, *deviceID, tRoute, *profile, *tshell, int32(cols), int32(rows))
		if e == nil {
			e = runTerminal(ctx, c, sid)
		}
	case "devices":
		var v []protocol.Device
		e = c.Call(ctx, "GET", "/v1/devices", nil, &v)
		if e == nil {
			output(v)
		}
	case "installation-management":
		var input map[string]any
		if e = load(*file, &input); e != nil {
			return e
		}
		var result map[string]bool
		e = c.Call(ctx, "POST", "/v1/installation-management", input, &result)
		if e == nil {
			output(result)
		}
	case "enroll":
		if *out == "" {
			return errors.New("enroll requires protected -out file; token is never printed")
		}
		var s broker.EnrollmentSpec
		if e = load(*file, &s); e != nil {
			return e
		}
		var v map[string]any
		e = c.Call(ctx, "POST", "/v1/enrollments", s, &v)
		if e == nil {
			os.MkdirAll(filepath.Dir(*out), 0700)
			e = broker.SaveJSON(*out, v)
		}
	case "submit":
		var r protocol.Request
		if e = load(*file, &r); e != nil {
			return e
		}
		if r.Version == "" {
			r.Version = protocol.Version
		}
		if r.RequestID == "" {
			return errors.New("request_id required for CLI recoverability")
		}
		if r.TimeoutMS == 0 {
			r.TimeoutMS = 30000
		}
		var j protocol.Job
		j, e = c.Submit(ctx, r)
		if e == nil {
			j, e = c.Wait(ctx, j, *wait)
		}
		if e == nil {
			if *out != "" {
				e = broker.SaveJSON(*out, j)
			} else {
				output(j)
			}
		}
	case "job":
		jobID := *id
		if jobID == "" && *requestID != "" {
			// Recovery path: the caller chose the request id and keeps it even
			// when the broker's job id is lost. request_id is UNIQUE in the
			// store, so this resolves to one record or none.
			var list protocol.JobList
			list, e = c.ListJobs(ctx, client.JobListFilter{RequestID: *requestID, Limit: 5})
			if e == nil {
				jobID, e = resolveRequestID(*requestID, list)
			}
			if e != nil {
				break
			}
		}
		if jobID == "" {
			e = errors.New("job needs -id <job-id> or -request-id <caller-request-id>")
			break
		}
		var j protocol.Job
		j, e = c.Job(ctx, jobID)
		if e == nil {
			j, e = c.Wait(ctx, j, *wait)
		}
		if e == nil && *resultDir != "" {
			// Captured bytes as files, not base64 inside a JSON blob: the CLI
			// otherwise makes every operator decode stdout by hand.
			var sum map[string]any
			sum, e = writeJobResult(*resultDir, j)
			if e == nil {
				output(sum)
			}
		} else if e == nil {
			if *out != "" {
				e = broker.SaveJSON(*out, j)
			} else {
				output(j)
			}
		}
	case "jobs":
		if *capOnly {
			var v broker.JobCapacity
			e = c.Call(ctx, "GET", "/v1/jobs/capacity", nil, &v)
			if e == nil {
				output(v)
			}
			break
		}
		// History page plus the broker's global counts: the counts describe all
		// retained jobs, so a -job-state attention page can be checked against
		// counts.attention instead of a second definition of what needs review.
		var v protocol.JobList
		v, e = c.ListJobs(ctx, client.JobListFilter{DeviceID: *deviceID, Route: *route, State: *jobState, RequestID: *requestID, Since: *since, Until: *until, Limit: *limit, Offset: *offset})
		if e == nil {
			output(v)
		}
	case "cancel":
		var j protocol.Job
		e = c.Call(ctx, "POST", "/v1/jobs/"+*id+"/cancel", map[string]any{}, &j)
		if e == nil {
			output(j)
		}
	case "revoke":
		var v map[string]any
		if e = load(*file, &v); e != nil {
			return e
		}
		var result any
		e = c.Call(ctx, "POST", "/v1/revoke", v, &result)
		if e == nil {
			output(result)
		}
	case "upload":
		t, e := c.TransferUpload(ctx, client.TransferOptions{RequestID: *requestID, DeviceID: *deviceID, Route: *route, Profile: *profile, LocalPath: *local, RemotePath: *remote, Mode: *wmode, ExpectedSHA256: *expectedSHA})
		output(t)
		if e != nil {
			return e
		}
	case "download":
		t, e := c.TransferDownload(ctx, client.TransferOptions{RequestID: *requestID, DeviceID: *deviceID, Route: *route, Profile: *profile, LocalPath: *local, RemotePath: *remote})
		output(t)
		if e != nil {
			return e
		}
	case "mcp":
		return c.RunMCP(ctx)
	default:
		return errors.New("unknown command")
	}
	return e
}
func main() {
	if buildinfo.Handle(protocol.BuildVersion) {
		return
	}
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}

func runUpdate(action, key, pubkey, envelope, baseURL string, allowDowngrade bool, file, out, binary, staged, expectVersion, component string) error {
	switch action {
	case "verify-publication":
		var signed update.SignedInstallation
		if err := load(envelope, &signed); err != nil {
			return err
		}
		public, err := update.LoadKeyFile(pubkey, false)
		if err != nil {
			return err
		}
		count := 0
		for _, m := range signed.Release.Components {
			for _, a := range m.Artifacts {
				parts, err := signed.Select(public, map[string]string{m.Component: "0.0.0"}, a.OS, a.Arch, time.Now())
				if err != nil || len(parts) != 1 {
					return errors.New("invalid signed publication")
				}
				path := filepath.Join(out, a.File)
				if err = update.VerifyArtifact(path, a); err != nil {
					return err
				}
				if err = update.VerifyComponent(m, a, path, m.Component); err != nil {
					return err
				}
				count++
			}
		}
		if count == 0 {
			return errors.New("empty publication")
		}
		output(map[string]any{"version": signed.Release.Components[0].Version, "source_commit": signed.Release.Components[0].SourceCommit, "verified_artifacts": count})
		return nil
	case "sign-installation":
		var release update.InstallationRelease
		if err := load(file, &release); err != nil {
			return err
		}
		private, err := update.LoadKeyFile(key, true)
		if err != nil {
			return err
		}
		signed, err := update.SignInstallation(release, ed25519.PrivateKey(private))
		if err != nil {
			return err
		}
		b, err := json.MarshalIndent(signed, "", "  ")
		if err != nil {
			return err
		}
		return os.WriteFile(out, b, 0600)
	case "verify-installation":
		var signed update.SignedInstallation
		if err := load(envelope, &signed); err != nil {
			return err
		}
		var installed map[string]string
		if err := load(file, &installed); err != nil {
			return err
		}
		key, err := update.LoadKeyFile(pubkey, false)
		if err != nil {
			return err
		}
		components, err := signed.Select(key, installed, runtime.GOOS, runtime.GOARCH, time.Now())
		if err != nil {
			return err
		}
		for _, c := range components {
			path := filepath.Join(out, c.Artifact.File)
			if err := update.VerifyArtifact(path, c.Artifact); err != nil {
				return err
			}
			if err := update.VerifyComponent(c.Manifest, c.Artifact, path, c.Manifest.Component); err != nil {
				return err
			}
		}
		output(map[string]any{"verified_components": len(components), "version": components[0].Manifest.Version, "source_commit": components[0].Manifest.SourceCommit})
		return nil
	case "keygen":
		if key == "" || out == "" {
			return errors.New("update keygen requires -key private-key-path -out public-key-path")
		}
		pub, priv, e := update.GenerateKey()
		if e != nil {
			return e
		}
		if e = update.SaveKeyFile(key, priv, 0600); e != nil {
			return e
		}
		return update.SaveKeyFile(out, pub, 0644)
	case "sign":
		b, e := os.ReadFile(file)
		if e != nil {
			return e
		}
		m, e := update.DecodeManifest(b)
		if e != nil {
			return e
		}
		k, e := update.LoadKeyFile(key, true)
		if e != nil {
			return e
		}
		env, e := update.Sign(ed25519.PrivateKey(k), m)
		if e != nil {
			return e
		}
		b, e = json.MarshalIndent(env, "", "  ")
		if e != nil {
			return e
		}
		return os.WriteFile(out, b, 0600)
	case "swap":
		if binary == "" || staged == "" {
			return errors.New("update swap requires -binary current-binary -staged staged-candidate")
		}
		res, e := update.Swap(binary, staged, expectVersion, nil, 10*time.Second)
		if res != nil {
			output(res)
		}
		return e
	case "verify", "fetch", "verify-binary":
		var env update.Envelope
		if e := load(envelope, &env); e != nil {
			return e
		}
		pub, e := update.LoadKeyFile(pubkey, false)
		if e != nil {
			return e
		}
		m, e := update.Verify(env, ed25519.PublicKey(pub), protocol.BuildVersion, allowDowngrade, time.Now())
		if e != nil {
			return e
		}
		var art *update.Artifact
		for i, a := range m.Artifacts {
			if a.Match(runtime.GOOS, runtime.GOARCH) {
				art = &m.Artifacts[i]
			}
		}
		if art == nil {
			return fmt.Errorf("UPDATE_UNSUPPORTED: no artifact for %s/%s", runtime.GOOS, runtime.GOARCH)
		}
		if action == "verify" {
			output(map[string]any{"version": m.Version, "artifact": art, "expires": m.Expires})
			return nil
		}
		if action == "verify-binary" {
			_, a, e := update.VerifyBinary(env, ed25519.PublicKey(pub), protocol.BuildVersion, allowDowngrade, time.Now(), runtime.GOOS, runtime.GOARCH, out)
			if e != nil {
				return e
			}
			if component != "" {
				if e = update.VerifyComponent(m, a, out, component); e != nil {
					return e
				}
			}
			output(map[string]any{"version": m.Version, "staged_sha256": a.SHA256, "size": a.Size})
			return nil
		}
		if baseURL == "" || out == "" {
			return errors.New("update fetch requires -base-url and -out staged-file-path")
		}
		res, e := http.Get(baseURL + "/" + art.File)
		if e != nil {
			return e
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return fmt.Errorf("artifact fetch returned %d", res.StatusCode)
		}
		f, e := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0700)
		if e != nil {
			return e
		}
		hsh := sha256.New()
		n, e := io.Copy(io.MultiWriter(f, hsh), res.Body)
		closeErr := f.Close()
		if e == nil {
			e = closeErr
		}
		if e != nil {
			return e
		}
		got := hex.EncodeToString(hsh.Sum(nil))
		if got != art.SHA256 || n != art.Size {
			os.Remove(out)
			return fmt.Errorf("UPDATE_HASH_MISMATCH: staged %d bytes sha %s, manifest says %d bytes sha %s", n, got, art.Size, art.SHA256)
		}
		output(map[string]any{"staged": out, "sha256": got, "size": n, "version": m.Version})
		return nil
	default:
		return errors.New("update requires keygen|sign|verify|fetch|swap")
	}
}

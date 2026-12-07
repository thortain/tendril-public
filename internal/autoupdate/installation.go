package autoupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/client"
	"github.com/thortain/tendril-public/internal/presenceinfo"
	"github.com/thortain/tendril-public/internal/protocol"
	"github.com/thortain/tendril-public/internal/update"
	"github.com/thortain/tendril-public/internal/updatecontrol"
)

type installedService struct{ name, binary, config string }
type installedFile struct{ role, path string }
type installationChange struct {
	Role   string `json:"role"`
	Before string `json:"before_sha256"`
	After  string `json:"after_sha256"`
}
type installationTransaction struct {
	Expires time.Time            `json:"expires,omitempty"`
	Result  string               `json:"result,omitempty"`
	Attempt string               `json:"attempt"`
	Release string               `json:"release_sha256"`
	Changes []installationChange `json:"changes"`
}
type installation struct {
	config   Config
	files    []installedFile
	services []installedService // stop the endpoint before its optional local broker
}

func openInstallation(ctx context.Context, c Config) (*installation, error) {
	i := c.Installation
	if i != nil && i.ControllerInbox != "" {
		self, err := os.Executable()
		if err != nil || samePath(self, i.HostBinary) {
			return nil, errors.New("controller manager must run independently of the broker")
		}
		if err := distinctFiles(self, i.HostBinary, i.HostConfig, i.HostClientConfig, c.PublicKey); err != nil {
			return nil, err
		}
		return &installation{config: c, files: []installedFile{{"tendril-host", i.HostBinary}}, services: []installedService{{"tendril-host", i.HostBinary, i.HostConfig}}}, nil
	}
	if i == nil || !c.ManualOnly || !c.SupervisorControl || c.AllowStalledRecovery || c.endpoint.Route == "adb" {
		return nil, errors.New("installation management requires an enrolled manual-update configuration")
	}
	nested, err := Load(i.SupervisorConfig)
	if err != nil {
		return nil, err
	}
	if !samePath(c.Binary, nested.Binary) || !samePath(c.EndpointConfig, nested.EndpointConfig) ||
		samePath(c.StateDir, nested.StateDir) || !nested.ManualOnly || nested.Installation != nil {
		return nil, errors.New("managed supervisor must use the same manual endpoint and a separate state directory")
	}
	v := &installation{config: c, files: []installedFile{{"tendril-endpoint", c.Binary}, {"tendril-updater", i.SupervisorBinary}},
		services: []installedService{{"tendril-endpoint", i.SupervisorBinary, i.SupervisorConfig}}}
	if i.HostBinary != "" || i.HostConfig != "" || i.HostClientConfig != "" {
		if runtime.GOOS != "windows" || i.HostBinary == "" || i.HostConfig == "" || i.HostClientConfig == "" {
			return nil, errors.New("controller management requires a local Windows controller and its protected client configuration")
		}
		v.files = append(v.files, installedFile{"tendril-host", i.HostBinary})
		v.services = append(v.services, installedService{"tendril-host", i.HostBinary, i.HostConfig})
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	paths := []string{self, c.PublicKey, c.EndpointConfig, i.SupervisorConfig}
	for _, f := range v.files {
		paths = append(paths, f.path)
	}
	if i.HostConfig != "" {
		paths = append(paths, i.HostConfig, i.HostClientConfig)
	}
	return v, distinctFiles(paths...)
}

func distinctFiles(paths ...string) error {
	var seen []os.FileInfo
	for _, p := range paths {
		canon, e := filepath.EvalSymlinks(p)
		st, se := os.Lstat(p)
		if !filepath.IsAbs(p) || e != nil || se != nil || !samePath(canon, p) || !st.Mode().IsRegular() {
			return errors.New("installation manager requires independent canonical installed files")
		}
		for _, prior := range seen {
			if os.SameFile(prior, st) {
				return errors.New("installation input files must be distinct")
			}
		}
		seen = append(seen, st)
	}
	return nil
}

func (v *installation) pending() string {
	return filepath.Join(v.config.StateDir, "installation-pending.json")
}
func (v *installation) cache(digest string) string {
	return filepath.Join(v.config.StateDir, "release-"+digest)
}
func (v *installation) rejection() string {
	return filepath.Join(v.config.StateDir, "installation-rejected.sha256")
}
func (v *installation) file(role string) (installedFile, error) {
	for _, f := range v.files {
		if f.role == role {
			return f, nil
		}
	}
	return installedFile{}, errors.New("unconfigured installation component")
}

// signedComponents applies the same trust, target and downgrade rules to
// diagnostics and installation. An operator cannot supply a different feed.
func (v *installation) signedComponents(ctx context.Context) ([]update.InstalledComponent, map[string]string, error) {
	c := v.config
	reader, err := c.open(ctx, c.Feed)
	if err != nil {
		return nil, nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, 1<<20+1))
	if err != nil || len(data) > 1<<20 {
		return nil, nil, errors.New("invalid installation feed")
	}
	var env update.SignedInstallation
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&env); err != nil {
		return nil, nil, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, nil, errors.New("unexpected trailing installation data")
	}
	pub, err := update.LoadKeyFile(c.PublicKey, false)
	if err != nil {
		return nil, nil, err
	}
	versions := map[string]string{}
	for _, f := range v.files {
		i, e := inspect(ctx, f.path)
		if e != nil || !i.Known || i.Modified {
			return nil, nil, fmt.Errorf("unverified installed build for %s", f.role)
		}
		versions[f.role] = i.Version
	}
	components, err := env.Select(ed25519.PublicKey(pub), versions, runtime.GOOS, runtime.GOARCH, time.Now())
	if err != nil {
		return nil, nil, err
	}
	return components, versions, nil
}

// CheckInstallationFeed verifies the signed native artifacts using temporary
// candidates. It does not drain an endpoint, request a swap, or change receipts.
func CheckInstallationFeed(ctx context.Context, c Config) (string, error) {
	v, err := openInstallation(ctx, c)
	if err != nil {
		return "", err
	}
	parts, versions, err := v.signedComponents(ctx)
	if err != nil {
		return "", err
	}
	for _, part := range parts {
		m, a := part.Manifest, part.Artifact
		f, err := v.file(m.Component)
		if err != nil {
			return "", err
		}
		if versions[f.role] == m.Version {
			installed, err := digest(f.path)
			if err != nil {
				return "", err
			}
			if installed != a.SHA256 {
				return "", fmt.Errorf("UPDATE_VERSION_REUSED: %s", f.role)
			}
		}
		candidate, _, err := c.stageArtifact(ctx, c.Feed, m, a, nil)
		if err != nil {
			return "", err
		}
		if err = os.Remove(candidate); err != nil {
			return "", err
		}
	}
	return parts[0].Manifest.Version, nil
}

func (v *installation) stage(ctx context.Context, id string, report func(protocol.UpdateProgress)) (installationTransaction, error) {
	c := v.config
	tx := installationTransaction{Attempt: id}
	components, versions, err := v.signedComponents(ctx)
	if err != nil {
		return tx, err
	}
	// Re-signing the same broken binaries under new dates must not clear quarantine.
	hashes := map[string]string{}
	for _, part := range components {
		hashes[part.Manifest.Component] = part.Artifact.SHA256
	}
	tx.Release = protocol.Digest(hashes)
	tx.Expires = components[0].Manifest.Expires
	rejected, err := os.ReadFile(v.rejection())
	if err != nil && !os.IsNotExist(err) {
		return tx, err
	}
	if strings.TrimSpace(string(rejected)) == tx.Release {
		return tx, errors.New("installation release quarantined after failed activation")
	}
	for _, part := range components {
		m, a := part.Manifest, part.Artifact
		f, _ := v.file(m.Component)
		before, err := digest(f.path)
		if err != nil {
			return tx, err
		}
		if versions[f.role] == m.Version {
			if before != a.SHA256 {
				return tx, fmt.Errorf("UPDATE_VERSION_REUSED: %s", f.role)
			}
			continue
		}
		path, _, err := c.stageArtifact(ctx, c.Feed, m, a, report)
		if err != nil {
			return tx, err
		}
		if err = replace(path, v.cache(a.SHA256)); err != nil {
			os.Remove(path)
			return tx, err
		}
		if err = copyReplace(f.path, v.cache(before)); err != nil {
			return tx, err
		}
		tx.Changes = append(tx.Changes, installationChange{Role: f.role, Before: before, After: a.SHA256})
	}
	return tx, nil
}

func (v *installation) verifyFiles(tx installationTransaction, rollback bool) error {
	if !validDigest(tx.Release) || !validAttemptID(tx.Attempt) || len(tx.Changes) == 0 || len(tx.Changes) > len(v.files) {
		return errors.New("invalid installation transaction")
	}
	seen := map[string]bool{}
	for _, t := range tx.Changes {
		f, err := v.file(t.Role)
		if err != nil || seen[t.Role] || !validDigest(t.Before) || !validDigest(t.After) || t.Before == t.After {
			return errors.New("invalid installation change")
		}
		seen[t.Role] = true
		current, e := digest(f.path)
		if e != nil || (current != t.Before && !(rollback && current == t.After)) {
			return errors.New("installed component changed outside this transaction")
		}
		for _, hash := range []string{t.Before, t.After} {
			actual, e := digest(v.cache(hash))
			if e != nil || actual != hash {
				return errors.New("installation cache digest mismatch")
			}
		}
	}
	return nil
}

func validAttemptID(id string) bool {
	return id != "" && protocol.SafeUpdaterStatus(&protocol.UpdaterStatus{State: "checking", AttemptID: id}) != nil
}

func (v *installation) swap(ctx context.Context, tx installationTransaction, rollback bool) (time.Time, error) {
	if err := v.verifyFiles(tx, rollback); err != nil {
		return time.Time{}, err
	}
	for _, s := range v.services {
		if err := s.setRunning(ctx, false); err != nil {
			return time.Time{}, err
		}
	}
	for _, t := range tx.Changes {
		f, _ := v.file(t.Role)
		hash := t.After
		if rollback {
			hash = t.Before
		}
		if e := copyReplace(v.cache(hash), f.path); e != nil {
			return time.Time{}, e
		}
		if h, e := digest(f.path); e != nil || h != hash {
			return time.Time{}, errors.New("installed bytes did not match the staged artifact")
		}
	}
	started := time.Now()
	for i := len(v.services) - 1; i >= 0; i-- {
		if e := v.services[i].setRunning(ctx, true); e != nil {
			return time.Time{}, e
		}
	}
	return started, nil
}

func (v *installation) healthy(ctx context.Context, started time.Time, restoring bool) error {
	c := v.config
	if c.Installation.ControllerInbox != "" {
		ctx, cancel := context.WithTimeout(ctx, reconnectIdleTimeout)
		defer cancel()
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			if err := v.verifyHost(ctx, restoring); err == nil {
				return nil
			}
			select {
			case <-ctx.Done():
				return errors.New("controller API did not confirm the running release")
			case <-t.C:
			}
		}
	}
	expected, err := inspect(ctx, c.Binary)
	if err != nil {
		return err
	}
	sup, err := v.services[0].validate(ctx)
	if err != nil || sup <= 0 {
		return errors.New("updated supervisor is not running")
	}
	w := reconnectWatch{deadline: started.Add(reconnectIdleTimeout)}
	// Legacy endpoints cannot publish replay progress. A restored copy gets
	// time to replay its journal, and must still reach a verified connection.
	if restoring {
		w.deadline = started.Add(5 * time.Minute)
	}
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			now := time.Now()
			if !now.Before(w.deadline) {
				return errors.New("installation endpoint reconnect stalled")
			}
			s := presenceinfo.Read(c.endpoint.PresenceFile)
			if s.PID <= 0 || !ownedEndpoint(s.PID, sup, c.Binary) || !w.observe(s, s.PID, started, expected, now) {
				continue
			}
			current, e := v.services[0].validate(ctx)
			if e != nil || current != sup {
				return errors.New("supervisor identity changed during verification")
			}
			if len(v.services) > 1 {
				if e := v.verifyHost(ctx, restoring); e != nil {
					return e
				}
			}
			return nil
		}
	}
}

func (v *installation) verifyHost(ctx context.Context, restoring bool) error {
	c := v.config
	pid, err := v.services[len(v.services)-1].validate(ctx)
	if err != nil || pid <= 0 {
		return errors.New("controller is not running")
	}
	b, err := inspect(ctx, c.Installation.HostBinary)
	if err != nil {
		return err
	}
	api, err := client.New(c.Installation.HostClientConfig)
	if err != nil {
		return err
	}
	var result struct {
		Build buildinfo.Info `json:"build"`
		PID   int            `json:"pid"`
	}
	if err := api.Call(ctx, "GET", "/v1/build", nil, &result); err != nil {
		var code *client.HTTPError
		if restoring && errors.As(err, &code) && code.Status == 404 {
			// Only rollback of previously hash-verified bytes may use the
			// legacy authenticated inventory when the build API is absent.
			var devices []protocol.Device
			return api.Call(ctx, "GET", "/v1/devices", nil, &devices)
		}
		return err
	}
	if result.PID != pid || !result.Build.Known || result.Build.Modified || result.Build.Version != b.Version || result.Build.Commit != b.Commit {
		return errors.New("controller API identity does not match the running release")
	}
	return nil
}

func (v *installation) apply(ctx context.Context, id string, report func(protocol.UpdateProgress)) (bool, error) {
	if !validAttemptID(id) {
		return false, errors.New("invalid installation attempt")
	}
	if _, e := os.Stat(v.pending()); e == nil || !os.IsNotExist(e) {
		return false, errors.New("unreconciled installation transaction")
	}
	for _, s := range v.services {
		pid, e := s.validate(ctx)
		if e != nil || pid <= 0 {
			return false, errors.New("configured installation service is unavailable")
		}
	}
	tx, e := v.stage(ctx, id, report)
	defer func() {
		if _, err := os.Stat(v.pending()); os.IsNotExist(err) {
			v.pruneCache()
		}
	}()
	if e != nil || len(tx.Changes) == 0 {
		return false, e
	}
	if e = v.verifyFiles(tx, false); e != nil {
		return false, e
	}
	report(protocol.UpdateProgress{Stage: "waiting"})
	for {
		if !time.Now().Before(tx.Expires) {
			return false, errors.New("UPDATE_EXPIRED")
		}
		e = v.prepare(ctx, id)
		if e == nil {
			break
		}
		if updateErrorCode(e) != "UPDATE_BUSY" {
			return false, e
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	if v.config.Installation.ControllerInbox == "" {
		defer os.Remove(updatecontrol.RequestPath(v.config.endpoint.StateDir))
	}
	if e = writeJSON(v.pending(), tx); e != nil {
		return false, e
	}
	report(protocol.UpdateProgress{Stage: "installing"})
	started, e := v.swap(ctx, tx, false)
	if e == nil {
		report(protocol.UpdateProgress{Stage: "reconnecting"})
		e = v.healthy(ctx, started, false)
	}
	if e != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		report(protocol.UpdateProgress{Stage: "rolling_back"})
		at, rollback := v.swap(ctx, tx, true)
		if rollback == nil {
			rollback = v.healthy(ctx, at, true)
		}
		if rollback != nil {
			return false, fmt.Errorf("installation rollback needs attention: %w", rollback)
		}
		if err := os.WriteFile(v.rejection(), []byte(tx.Release), 0600); err != nil {
			return false, err
		}
		tx.Result = "failed"
		if err := writeJSON(v.pending(), tx); err != nil {
			return false, err
		}
		return false, fmt.Errorf("installation rolled back: %w", e)
	}
	tx.Result = "updated"
	return true, writeJSON(v.pending(), tx)
}

// Called under the manager lock only after the final receipt is durable.
// Object names can only be manager-created digests in its private cache.
func (v *installation) pruneCache() {
	entries, err := os.ReadDir(v.config.StateDir)
	if err != nil {
		return
	}
	for _, f := range entries {
		h, ok := strings.CutPrefix(f.Name(), "release-")
		if ok && validDigest(h) && f.Type().IsRegular() {
			_ = os.Remove(v.cache(h))
		}
	}
}

func (v *installation) acknowledge(id, result string) error {
	b, err := os.ReadFile(v.pending())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var tx installationTransaction
	if json.Unmarshal(b, &tx) != nil || tx.Attempt != id || tx.Result == "" || tx.Result != result {
		return errors.New("installation recovery must finish before acknowledging")
	}
	if err = os.Remove(v.pending()); err != nil {
		return err
	}
	v.pruneCache()
	return nil
}

func (v *installation) prepare(ctx context.Context, id string) error {
	c := v.config
	if c.Installation.HostBinary != "" {
		api, err := client.New(c.Installation.HostClientConfig)
		if err != nil {
			return err
		}
		var lease struct {
			Ready bool `json:"ready"`
		}
		err = api.Call(ctx, "POST", "/v1/controller-maintenance", map[string]string{"attempt_id": id}, &lease)
		if err == nil {
			if !lease.Ready {
				return errors.New("controller maintenance not acknowledged")
			}
			if c.Installation.ControllerInbox != "" {
				return nil
			}
			return Prepare(ctx, c)
		}
		var reply *client.HTTPError
		if !errors.As(err, &reply) || reply.Status != 404 {
			if errors.As(err, &reply) && reply.Status == 409 {
				return errors.New("UPDATE_BUSY: controller has live work")
			}
			return err
		}
		// The local operator retains persistent jobs. Active terminal sessions,
		// transfers and unrelated issued jobs must finish before replacement.
		var sessions struct {
			Sessions []json.RawMessage `json:"sessions"`
		}
		if err := api.Call(ctx, "GET", "/v1/sessions", nil, &sessions); err != nil {
			return err
		}
		if len(sessions.Sessions) > 0 {
			return errors.New("UPDATE_BUSY: controller has active terminal sessions")
		}
		for offset := 0; ; {
			var transfers protocol.TransferList
			path := fmt.Sprintf("/v1/transfers?state=active&limit=100&offset=%d", offset)
			if err := api.Call(ctx, "GET", path, nil, &transfers); err != nil {
				return err
			}
			for _, t := range transfers.Transfers {
				// Legacy brokers persist the final byte offset before returning
				// the final chunk. An idle staged upload can resume finalization
				// under its original ID after a broker restart.
				if !idleStagedUpload(t, time.Now()) {
					return errors.New("UPDATE_BUSY: controller has active transfers")
				}
			}
			offset += len(transfers.Transfers)
			if offset >= transfers.Total {
				break
			}
			if len(transfers.Transfers) == 0 {
				return errors.New("incomplete transfer inventory")
			}
		}
		var jobs protocol.JobList
		if err := api.Call(ctx, "GET", "/v1/jobs?state=active&limit=2", nil, &jobs); err != nil {
			return err
		}
		for _, j := range jobs.Jobs {
			if j.ID != id {
				return errors.New("UPDATE_BUSY: controller has active work")
			}
		}
	}
	if c.Installation.ControllerInbox != "" {
		return nil
	}
	return Prepare(ctx, c)
}

func idleStagedUpload(t protocol.Transfer, now time.Time) bool {
	return t.State == "staged" && t.Direction == "upload" && t.Size > 0 && t.Offset == t.Size && !t.Updated.IsZero() && now.Sub(t.Updated) > 90*time.Second
}

// A crash never resubmits the operator's request. Reconcile the recorded
// transaction to its saved binaries before accepting another button press.
func (v *installation) recover(ctx context.Context) (string, string, error) {
	b, e := os.ReadFile(v.pending())
	if os.IsNotExist(e) {
		return "", "", nil
	}
	if e != nil {
		return "", "", e
	}
	var tx installationTransaction
	if len(b) > 8192 || json.Unmarshal(b, &tx) != nil {
		return "", "", errors.New("unreadable installation recovery record")
	}
	if e = v.verifyFiles(tx, true); e != nil {
		return "", "", e
	}
	if tx.Result == "updated" || tx.Result == "failed" {
		for _, change := range tx.Changes {
			f, _ := v.file(change.Role)
			hash, e := digest(f.path)
			want := change.After
			if tx.Result == "failed" {
				want = change.Before
			}
			if e != nil || hash != want {
				return tx.Attempt, "", errors.New("final installation receipt disagrees with installed bytes")
			}
		}
		return tx.Attempt, tx.Result, nil
	}
	if tx.Result != "" {
		return tx.Attempt, "", errors.New("unknown installation recovery phase")
	}
	pid, e := v.services[0].validate(ctx)
	if e != nil {
		return tx.Attempt, "", e
	}
	if pid > 0 {
		if e = v.prepare(ctx, tx.Attempt); e != nil {
			return tx.Attempt, "", e
		}
		if v.config.Installation.ControllerInbox == "" {
			defer os.Remove(updatecontrol.RequestPath(v.config.endpoint.StateDir))
		}
	}
	at, e := v.swap(ctx, tx, true)
	if e == nil {
		e = v.healthy(ctx, at, true)
	}
	if e == nil {
		e = os.WriteFile(v.rejection(), []byte(tx.Release), 0600)
	}
	if e == nil {
		tx.Result = "failed"
		e = writeJSON(v.pending(), tx)
	}
	return tx.Attempt, tx.Result, e
}

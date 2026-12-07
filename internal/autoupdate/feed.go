package autoupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/protocol"
	"github.com/thortain/tendril-public/internal/update"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const maxBinary = int64(256 << 20)

func (c Config) open(ctx context.Context, location string) (io.ReadCloser, error) {
	if filepath.IsAbs(location) {
		return os.Open(location)
	}
	if strings.HasPrefix(location, "broker://release/") && c.Installation != nil && c.Installation.ControllerInbox == "" {
		return c.openBrokerRelease(ctx, strings.TrimPrefix(location, "broker://release/"))
	}
	u, e := url.Parse(location)
	if e != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("release URL must not contain credentials, query or fragment")
	}
	if u.Scheme != "https" {
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "http" || ip == nil || (!ip.IsLoopback() && !ip.IsPrivate()) {
			return nil, errors.New("release feed requires HTTPS or an explicit private/loopback HTTP address")
		}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // Do not send a private release feed through a proxy.
	if c.CAFile != "" {
		pem, e := os.ReadFile(c.CAFile)
		if e != nil {
			return nil, e
		}
		pool, e := x509.SystemCertPool()
		if e != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("invalid release CA")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	client := &http.Client{Transport: transport, Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("release redirects are not allowed") }}
	req, e := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if e != nil {
		return nil, e
	}
	res, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, fmt.Errorf("release fetch HTTP %d", res.StatusCode)
	}
	return res.Body, nil
}
func (c Config) stage(ctx context.Context, current buildinfo.Info) (string, update.Manifest, error) {
	return c.stageProgress(ctx, current, nil)
}

func (c Config) stageProgress(ctx context.Context, current buildinfo.Info, report func(protocol.UpdateProgress)) (string, update.Manifest, error) {
	var env update.Envelope
	r, e := c.open(ctx, c.Feed)
	if e != nil {
		return "", env.Manifest, e
	}
	b, e := io.ReadAll(io.LimitReader(r, (1<<20)+1))
	r.Close()
	if e != nil {
		return "", env.Manifest, e
	}
	if len(b) > 1<<20 {
		return "", env.Manifest, errors.New("manifest too large")
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if e = d.Decode(&env); e != nil {
		return "", env.Manifest, e
	}
	if e = d.Decode(new(any)); e != io.EOF {
		return "", env.Manifest, errors.New("trailing manifest data")
	}
	key, e := update.LoadKeyFile(c.PublicKey, false)
	if e != nil {
		return "", env.Manifest, e
	}
	m, e := update.Verify(env, ed25519.PublicKey(key), current.Version, false, time.Now())
	if e != nil {
		return "", m, e
	}
	if m.Component != "tendril-endpoint" || !regexp.MustCompile("^[0-9a-f]{40}$").MatchString(m.SourceCommit) {
		return "", m, errors.New("automatic releases must identify tendril-endpoint and a source commit")
	}
	if update.CompareVersions(m.Version, current.Version) <= 0 {
		return "", m, nil
	}
	a, e := m.PickArtifact(runtime.GOOS, runtime.GOARCH)
	if e != nil {
		return "", m, e
	}
	rejected, _ := os.ReadFile(filepath.Join(c.StateDir, "rejected.sha256"))
	if strings.TrimSpace(string(rejected)) == a.SHA256 {
		return "", m, errors.New("candidate quarantined after failed health check; publish a different release")
	}
	return c.stageArtifact(ctx, c.Feed, m, a, report)
}

func (c Config) stageArtifact(ctx context.Context, feed string, m update.Manifest, a update.Artifact, report func(protocol.UpdateProgress)) (string, update.Manifest, error) {
	if a.Size > maxBinary {
		return "", m, errors.New("release exceeds binary size limit")
	}
	location := filepath.Join(filepath.Dir(feed), a.File)
	if !filepath.IsAbs(feed) {
		u, _ := url.Parse(feed)
		location = u.ResolveReference(&url.URL{Path: a.File}).String()
	}
	r, e := c.open(ctx, location)
	if e != nil {
		return "", m, e
	}
	defer r.Close()
	pattern := "candidate-*"
	if runtime.GOOS == "windows" {
		pattern += ".exe"
	}
	f, e := os.CreateTemp(c.StateDir, pattern)
	if e != nil {
		return "", m, e
	}
	path := f.Name()
	keep := false
	defer func() {
		f.Close()
		if !keep {
			os.Remove(path)
		}
	}()
	h := sha256.New()
	p := &downloadProgress{total: a.Size, report: report}
	p.publish()
	n, e := io.Copy(io.MultiWriter(f, h, p), io.LimitReader(r, a.Size+1))
	if e != nil {
		return "", m, e
	}
	if report != nil {
		report(protocol.UpdateProgress{Stage: "verifying"})
	}
	if n != a.Size || hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
		return "", m, errors.New("UPDATE_CANDIDATE_MISMATCH")
	}
	if e = f.Chmod(0700); e != nil {
		return "", m, e
	}
	if e = f.Sync(); e != nil {
		return "", m, e
	}
	if e = f.Close(); e != nil {
		return "", m, e
	}
	if e = update.VerifyComponent(m, a, path, m.Component); e != nil {
		return "", m, e
	}
	info, e := inspect(ctx, path)
	if e != nil {
		return "", m, e
	}
	if !info.Known || info.Modified || info.Commit != m.SourceCommit || info.Version != m.Version || info.OS != runtime.GOOS || info.Arch != runtime.GOARCH {
		return "", m, errors.New("candidate provenance does not match the signed release")
	}
	keep = true
	return path, m, nil
}

type downloadProgress struct {
	done, total int64
	last        time.Time
	report      func(protocol.UpdateProgress)
}

func (p *downloadProgress) publish() {
	if p.report != nil {
		p.report(protocol.UpdateProgress{Stage: "downloading", BytesDone: min(p.done, p.total), BytesTotal: p.total})
	}
	p.last = time.Now()
}
func (p *downloadProgress) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	if p.done >= p.total || time.Since(p.last) >= 250*time.Millisecond {
		p.publish()
	}
	return len(b), nil
}

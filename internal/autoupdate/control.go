package autoupdate

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"github.com/thortain/tendril-public/internal/protocol"
	"github.com/thortain/tendril-public/internal/updatecontrol"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (c Config) controlLoop(ctx context.Context) {
	for ctx.Err() == nil {
		_ = c.controlSession(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}
func (c Config) deviceConnection() (*grpc.ClientConn, error) {
	ca, e := os.ReadFile(c.endpoint.CAFile)
	if e != nil {
		return nil, e
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid CA")
	}
	cert, e := tls.LoadX509KeyPair(c.endpoint.CertFile, c.endpoint.KeyFile)
	if e != nil {
		return nil, e
	}
	leaf, e := x509.ParseCertificate(cert.Certificate[0])
	if e != nil {
		return nil, e
	}
	if leaf.Subject.CommonName != c.endpoint.DeviceID || len(leaf.Subject.OrganizationalUnit) != 1 || leaf.Subject.OrganizationalUnit[0] != c.endpoint.Route {
		return nil, errors.New("supervisor enrollment mismatch")
	}
	return grpc.NewClient(c.endpoint.Broker, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, ServerName: c.endpoint.ServerName, Certificates: []tls.Certificate{cert}})), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(65536), grpc.MaxCallSendMsgSize(65536)))
}
func (c Config) controlSession(ctx context.Context) error {
	conn, e := c.deviceConnection()
	if e != nil {
		return e
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, e := protocol.Connect(ctx, conn)
	if e != nil {
		return e
	}
	public := func() (*protocol.Device, error) {
		b, e := os.ReadFile(updatecontrol.StatusPath(c.controlDir()))
		if e != nil {
			return nil, e
		}
		var status protocol.UpdaterStatus
		if len(b) > 8192 || json.Unmarshal(b, &status) != nil || protocol.SafeUpdaterStatus(&status) == nil || time.Since(status.Updated) < 0 || time.Since(status.Updated) > 15*time.Second {
			return nil, errors.New("invalid local updater status")
		}
		status.Independent = true
		return &protocol.Device{ID: c.endpoint.DeviceID, Route: c.endpoint.Route, Profile: c.endpoint.Profile, Updater: &status}, nil
	}
	d, e := public()
	if e != nil {
		return e
	}
	hello := "supervisor-hello"
	if c.installationManager {
		hello = "installation-hello"
	}
	if e = protocol.Send(stream, protocol.Message{Kind: hello, Device: d}); e != nil {
		return e
	}
	messages := make(chan protocol.Message)
	errs := make(chan error, 1)
	go func() {
		for {
			m, e := protocol.Recv(stream)
			if e != nil {
				errs <- e
				return
			}
			select {
			case messages <- m:
			case <-ctx.Done():
				return
			}
		}
	}()
	var welcome protocol.Message
	select {
	case <-ctx.Done():
		return ctx.Err()
	case e := <-errs:
		return e
	case <-time.After(15 * time.Second):
		return errors.New("supervisor handshake timeout")
	case welcome = <-messages:
	}
	expected, e := os.ReadFile(filepath.Join(c.endpoint.StateDir, "broker-id"))
	if e != nil || strings.TrimSpace(string(expected)) == "" || welcome.Kind != "supervisor-welcome" || welcome.BrokerID != strings.TrimSpace(string(expected)) || welcome.Epoch == "" {
		return errors.New("BROKER_IDENTITY_MISMATCH")
	}
	lastStatus := d.Updater.Updated
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e := <-errs:
			return e
		case <-tick.C:
			d, e := public()
			if e != nil {
				return e
			}
			if d.Updater.Updated.Equal(lastStatus) {
				continue
			}
			if e = protocol.Send(stream, protocol.Message{Kind: "supervisor-status", Epoch: welcome.Epoch, Device: d}); e != nil {
				return e
			}
			lastStatus = d.Updater.Updated
		case m := <-messages:
			if m.Kind != "supervisor-update" || m.Epoch != welcome.Epoch || m.Version != protocol.Version || m.Job == nil {
				return errors.New("invalid maintenance request")
			}
			j := m.Job
			if !j.Supervisor || j.InstallationUpdate != c.installationManager || j.Request.Operation != "agent.update" || j.Request.Validate() != nil || j.Request.DeviceID != c.endpoint.DeviceID || j.Request.Route != c.endpoint.Route || j.Request.Profile != c.endpoint.Profile || j.Digest != protocol.Digest(j.Request) || !time.Now().Before(j.Expires) || j.Expires.After(time.Now().Add(time.Minute)) {
				return errors.New("invalid maintenance target")
			}
			if protocol.SafeUpdaterStatus(&protocol.UpdaterStatus{State: "checking", AttemptID: j.ID}) == nil {
				return errors.New("invalid maintenance ID")
			}
			a, e := c.loadAttempts()
			if e != nil {
				return e
			}
			consumed := false
			for _, prior := range a.Consumed {
				if prior.JobID == j.ID {
					consumed = true
				}
			}
			if consumed {
				continue
			}
			if _, e := os.Stat(updatecontrol.SignalPath(c.controlDir())); e == nil {
				return errors.New("another update signal is pending")
			}
			if e = writeJSON(updatecontrol.SignalPath(c.controlDir()), updatecontrol.Signal{JobID: j.ID, Expires: j.Expires, Recover: j.Request.Recover}); e != nil {
				return e
			}
		}
	}
}

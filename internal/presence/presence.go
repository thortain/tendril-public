// Package presence supplies the unprivileged desktop/notification companion.
package presence

import (
	"context"
	"errors"
	"fmt"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"net"
	"path/filepath"
	"strconv"
	"time"

	"github.com/thortain/tendril-public/internal/client"
	"github.com/thortain/tendril-public/internal/dashboard"
	"github.com/thortain/tendril-public/internal/presenceinfo"
	"github.com/thortain/tendril-public/internal/protocol"
)

type Options struct {
	Config, StatusFile, StateDir string
	Headless                     bool
}
type App struct {
	Options
	client *client.Client
}

func New(o Options) (*App, error) {
	if !filepath.IsAbs(o.StateDir) {
		return nil, errors.New("absolute -state-dir required")
	}
	if (o.Config == "") == (o.StatusFile == "") {
		return nil, errors.New("select controller -config or endpoint -status-file")
	}
	a := &App{Options: o}
	if o.Config != "" {
		if !filepath.IsAbs(o.Config) {
			return nil, errors.New("absolute controller -config required")
		}
		var err error
		a.client, err = client.New(o.Config)
		if err != nil {
			return nil, err
		}
	}
	if o.StatusFile != "" && !filepath.IsAbs(o.StatusFile) {
		return nil, errors.New("absolute -status-file required")
	}
	return a, nil
}

func (a *App) Status() presenceinfo.Status {
	if a.client == nil {
		return presenceinfo.Read(a.StatusFile)
	}
	build := buildinfo.Current(protocol.BuildVersion)
	s := presenceinfo.Status{Build: &build, Role: "Controller", State: "Broker unavailable", Version: protocol.BuildVersion, Updated: time.Now().UTC()}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var devices []protocol.Device
	if a.client.Call(ctx, "GET", "/v1/devices", nil, &devices) == nil {
		online := 0
		for _, d := range devices {
			if d.Online {
				online++
			}
		}
		s.State = fmt.Sprintf("%d of %d routes online", online, len(devices))
	}
	return s
}

// Start owns a dashboard when one is not already running. An existing process
// must prove access to the same protected launcher key; a random listener fails.
func (a *App) Start(ctx context.Context) (<-chan error, error) {
	return a.start(ctx, "127.0.0.1:9460")
}

// The address is internal so integration checks can use an available loopback
// port without interfering with an installed dashboard. Start stays fixed.
func (a *App) start(ctx context.Context, address string) (<-chan error, error) {
	var s *dashboard.Server
	var err error
	if a.client != nil {
		s, err = dashboard.New(a.client, address)
	} else {
		s, err = dashboard.NewLocal(address, func() any { return a.Status() })
	}
	if err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, a.StateDir) }()
	timer := time.NewTimer(6 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			// Reuse the operator-started dashboard without replacing it.
			if _, e := launchURLAt(a.StateDir, address); e == nil {
				return make(chan error), nil
			}
			return nil, err
		case <-tick.C:
			if _, err := launchURLAt(a.StateDir, address); err == nil {
				return done, nil
			}
		case <-timer.C:
			return nil, errors.New("local dashboard did not become ready")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func launchURL(state string) (string, error) {
	return launchURLAt(state, "127.0.0.1:9460")
}

// LaunchURL issues a one-use localhost ticket for a trusted local presence
// surface. The caller must not persist or log it. No long-lived key is returned.
func LaunchURL(state string) (string, error) { return launchURL(state) }

func launchURLAt(state, address string) (string, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" {
		return "", errors.New("invalid dashboard address")
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return "", errors.New("invalid dashboard port")
	}
	return dashboard.LaunchTicket(context.Background(), state, n)
}

// Open never prints the launcher key or one-use browser ticket.
func Open(state string) error {
	u, err := launchURL(state)
	if err != nil {
		return err
	}
	return openBrowser(u)
}

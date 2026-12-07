package endpoint

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// Local presence surface: an endpoint reports only its own agent health to
// the machine it runs on — loopback-only, no credentials, no broker data
// beyond reachability the endpoint itself observed. Trays and notifications
// poll this; the browser page is plain text humans can read.

type Health struct {
	DeviceID         string     `json:"device_id"`
	Name             string     `json:"name"`
	Route            string     `json:"route"`
	Profile          string     `json:"profile"`
	Broker           string     `json:"broker"`
	Connected        bool       `json:"connected"`
	LastRegistered   *time.Time `json:"last_registered,omitempty"`
	TerminalSessions int        `json:"terminal_sessions"`
	Version          string     `json:"version"`
	Started          time.Time  `json:"started"`
}

func (r *runner) healthSnapshot() Health {
	r.mu.Lock()
	defer r.mu.Unlock()
	var registered *time.Time
	if !r.lastRegistered.IsZero() {
		copy := r.lastRegistered
		registered = &copy
	}
	return Health{
		DeviceID:         r.config.DeviceID,
		Name:             r.config.Name,
		Route:            r.config.Route,
		Profile:          r.config.Profile,
		Broker:           r.config.Broker,
		Connected:        r.presenceConnected.Load(),
		LastRegistered:   registered,
		TerminalSessions: len(r.sessions),
		Version:          protocol.BuildVersion,
		Started:          r.started,
	}
}

type healthServer struct {
	http    *http.Server
	address string
}

// newHealthServer binds strictly to loopback and starts serving.
func newHealthServer(addr string, r *runner) (*healthServer, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return nil, errors.New("health address must be host:port")
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return nil, errors.New("health listener must bind a loopback address")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	m := http.NewServeMux()
	m.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(r.healthSnapshot())
	})
	m.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		h := r.healthSnapshot()
		status := "disconnected (last attempt could not register)"
		if h.Connected {
			status = "connected"
		} else if h.LastRegistered != nil {
			status = fmt.Sprintf("disconnected (last registered %s)", h.LastRegistered.Format(time.RFC3339))
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "Tendril endpoint agent on this machine\n\ndevice:  %s (%s)\nroute:   %s\nprofile: %s\nbroker:  %s\nstate:   %s\nsessions: %d open terminal sessions\nversion: %s\nstarted: %s\n", h.DeviceID, h.Name, h.Route, h.Profile, h.Broker, status, h.TerminalSessions, h.Version, h.Started.Format(time.RFC3339))
	})
	srv := &http.Server{Handler: m, ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	return &healthServer{http: srv, address: ln.Addr().String()}, nil
}

func (h *healthServer) shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	h.http.Shutdown(ctx)
}

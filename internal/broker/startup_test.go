package broker

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func startupPrivateIP(t *testing.T) string {
	t.Helper()
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range addresses {
		ip, _, err := net.ParseCIDR(address.String())
		if err == nil && ip.To4() != nil && ip.IsPrivate() {
			probe, err := net.Listen("tcp4", ip.String()+":0")
			if err == nil {
				probe.Close()
				return ip.String()
			}
		}
	}
	t.Skip("a private IPv4 interface is required for listener integration")
	return ""
}

func TestBrokerReadinessRequiresBothListenersAndReleasesPartialBind(t *testing.T) {
	h := fixture(t)
	privateIP := startupPrivateIP(t)
	device, err := net.Listen("tcp4", privateIP+":0")
	if err != nil {
		t.Fatal(err)
	}
	address := device.Addr().String()
	device.Close()
	occupied, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	h.cfg.Listen, h.cfg.API = address, occupied.Addr().String()
	h.cfg.AllowedCIDRs = []string{privateIP + "/32"}
	ready := false
	h.OnReady = func() { ready = true }
	err = h.Serve(context.Background())
	if err == nil || !strings.Contains(err.Error(), "client API bind") || ready {
		t.Fatalf("partial bind claimed ready: %v, ready=%v", err, ready)
	}
	released, err := net.Listen("tcp4", address)
	if err != nil {
		t.Fatalf("failed startup leaked device listener: %v", err)
	}
	released.Close()
	occupied.Close()
	// Retry the same host instance: background workers and listener ownership
	// from the failed attempt must not prevent a subsequent healthy start.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	h.OnReady = func() { close(started) }
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx) }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("retry failed: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("retry not ready")
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, Timeout: time.Second}
	defer client.CloseIdleConnections()
	response, err := client.Get("https://" + h.cfg.API + "/v1/devices")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("API readiness did not reach its authentication boundary: %d", response.StatusCode)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("normal stop: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("normal stop blocked")
	}
	for _, addr := range []string{address, h.cfg.API} {
		listener, err := net.Listen("tcp4", addr)
		if err != nil {
			t.Fatalf("normal stop leaked %s: %v", addr, err)
		}
		listener.Close()
	}
}

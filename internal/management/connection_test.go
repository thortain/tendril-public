package management

import (
	"context"
	"errors"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPrivateDialResolvesAndValidatesBeforeConnecting(t *testing.T) {
	ip := func(s string) net.IPAddr { return net.IPAddr{IP: net.ParseIP(s)} }
	tests := []struct {
		name      string
		answers   []net.IPAddr
		failDial  string
		wantDials []string
		wantErr   string
	}{
		{
			name:      "link-local ipv6 ignored beside private ipv4",
			answers:   []net.IPAddr{{IP: net.ParseIP("fe80::1234"), Zone: "12"}, ip("192.168.10.1")},
			wantDials: []string{"192.168.10.1:9443"},
		},
		{
			name:      "link-local ignored beside ipv6 loopback",
			answers:   []net.IPAddr{ip("fe80::1"), ip("::1")},
			wantDials: []string{"[::1]:9443"},
		},
		{
			name:      "fallback uses next allowed address only",
			answers:   []net.IPAddr{ip("192.168.10.1"), ip("fe80::1"), ip("10.2.3.4")},
			failDial:  "192.168.10.1:9443",
			wantDials: []string{"192.168.10.1:9443", "10.2.3.4:9443"},
		},
		{
			name:    "only link-local ipv6",
			answers: []net.IPAddr{ip("fe80::1")},
			wantErr: "only to IPv6 link-local addresses",
		},
		{
			name:    "mixed public ipv4 rejected before any dial",
			answers: []net.IPAddr{ip("192.168.10.1"), ip("fe80::1"), ip("8.8.8.8")},
			wantErr: "disallowed address 8.8.8.8",
		},
		{
			name:    "mixed public ipv6 rejected before any dial",
			answers: []net.IPAddr{ip("192.168.10.1"), ip("2001:db8::1")},
			wantErr: "disallowed address 2001:db8::1",
		},
		{
			name:    "ipv6 unique-local still rejected",
			answers: []net.IPAddr{ip("fd00::1")},
			wantErr: "disallowed address fd00::1",
		},
		{
			name:    "ipv4 link-local still rejected",
			answers: []net.IPAddr{ip("169.254.1.2")},
			wantErr: "disallowed address 169.254.1.2",
		},
		{
			name:    "mapped public ipv4 still rejected",
			answers: []net.IPAddr{ip("::ffff:8.8.8.8")},
			wantErr: "disallowed address 8.8.8.8",
		},
		{
			name:      "mapped private ipv4 allowed",
			answers:   []net.IPAddr{ip("::ffff:10.2.3.4")},
			wantDials: []string{"10.2.3.4:9443"},
		},
		{
			name:      "ipv4 loopback allowed",
			answers:   []net.IPAddr{ip("127.0.0.1")},
			wantDials: []string{"127.0.0.1:9443"},
		},
		{name: "empty answer", wantErr: "controller address has no IPs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var dials []string
			lookup := func(_ context.Context, host string) ([]net.IPAddr, error) {
				if host != "controller.example" {
					t.Fatalf("unexpected lookup host %q", host)
				}
				return tt.answers, nil
			}
			dial := func(_ context.Context, network, address string) (net.Conn, error) {
				if network != "tcp" {
					t.Fatalf("unexpected network %q", network)
				}
				dials = append(dials, address)
				if address == tt.failDial {
					return nil, errors.New("unreachable")
				}
				client, peer := net.Pipe()
				peer.Close()
				return client, nil
			}
			conn, err := privateDial(context.Background(), "controller.example:9443", lookup, dial)
			if conn != nil {
				conn.Close()
			}
			if tt.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("error = %v, want substring %q", err, tt.wantErr)
			}
			if !reflect.DeepEqual(dials, tt.wantDials) {
				t.Fatalf("dialed %v, want %v", dials, tt.wantDials)
			}
		})
	}
}

func TestPrivateDialLinkLocalWithRealConnection(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			err = conn.Close()
		}
		accepted <- err
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lookup := func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("fe80::1"), Zone: "12"}, {IP: net.ParseIP("127.0.0.1")}}, nil
	}
	conn, err := privateDial(ctx, net.JoinHostPort("controller.example", port), lookup, (&net.Dialer{}).DialContext)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	select {
	case err := <-accepted:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestPrivateDialPropagatesLookupAndDialErrors(t *testing.T) {
	lookupErr := errors.New("lookup failed")
	dialErr := errors.New("dial failed")
	for _, tt := range []struct {
		name    string
		address string
		lookup  func(context.Context, string) ([]net.IPAddr, error)
		wantErr error
	}{
		{"lookup", "controller.example:9443", func(context.Context, string) ([]net.IPAddr, error) { return nil, lookupErr }, lookupErr},
		{"dial", "controller.example:9443", func(context.Context, string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("10.0.0.1")}}, nil
		}, dialErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conn, err := privateDial(context.Background(), tt.address, tt.lookup, func(context.Context, string, string) (net.Conn, error) { return nil, dialErr })
			if conn != nil || !errors.Is(err, tt.wantErr) {
				t.Fatalf("connection = %v, error = %v; want %v", conn, err, tt.wantErr)
			}
		})
	}
}

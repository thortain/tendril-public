package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSessionPollKeepsTheShedCount pins that the broker's shed accounting
// survives the trip through the client. A terminal transcript with frames
// missing looks exactly like a complete one unless someone carries the count,
// and the poll reply is the only place that count is ever reported.
func TestSessionPollKeepsTheShedCount(t *testing.T) {
	cases := []struct {
		name        string
		body        string
		wantFrames  int
		wantClosed  bool
		wantDropped int64
		wantReason  string
	}{
		{"counter survives decoding", `{"frames":[{"op":"output","data":"aGkK"}],"closed":false,"dropped_output":44}`, 1, false, 44, ""},
		{"a reply without the field reads as nothing shed", `{"frames":[],"closed":true}`, 0, true, 0, ""},
		{"the broker's own reason survives decoding", `{"frames":[],"closed":true,"reason":"SESSION_LOST: device stream ended"}`, 0, true, 0, "SESSION_LOST: device stream ended"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/sessions/s-1/poll" {
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, tc.body)
			}))
			defer s.Close()
			c := &Client{URL: s.URL, HTTP: s.Client()}
			frames, closed, dropped, reason, e := c.SessionPoll(context.Background(), "s-1", "1s")
			if e != nil {
				t.Fatal(e)
			}
			if len(frames) != tc.wantFrames || closed != tc.wantClosed || dropped != tc.wantDropped {
				t.Fatalf("frames %d want %d, closed %v want %v, dropped %d want %d", len(frames), tc.wantFrames, closed, tc.wantClosed, dropped, tc.wantDropped)
			}
			if reason != tc.wantReason {
				t.Fatalf("reason %q, want %q: the CLI cannot explain a closed session without it", reason, tc.wantReason)
			}
		})
	}
}

// TestTerminalFailuresKeepTheirMachineTokens pins the agent-facing contract for
// terminal calls: when the broker refuses, the refusal must arrive with its
// machine token and its figures intact. An agent chooses its next action from
// that text - "table full, 64/64 held, a poller drains one and the next open is
// admitted" leads to a different action than "device stream busy" - so a client
// that flattens the body into a bare status code destroys the only guidance the
// broker bothered to give.
func TestTerminalFailuresKeepTheirMachineTokens(t *testing.T) {
	cases := []struct {
		name string
		call func(c *Client) error
		path string
		code int
		body string
		want []string
	}{
		{"open on an offline device", func(c *Client) error {
			_, e := c.SessionOpen(context.Background(), "dev-1", "native", "operator", "", 80, 24)
			return e
		}, "/v1/sessions", 409, `{"error":"DEVICE_OFFLINE: terminal sessions need a live ready stream"}`, []string{"409", "DEVICE_OFFLINE", "live ready stream"}},
		{"open against a jammed device stream", func(c *Client) error {
			_, e := c.SessionOpen(context.Background(), "dev-1", "native", "operator", "", 80, 24)
			return e
		}, "/v1/sessions", 429, `{"error":"RESOURCE_LIMIT: device stream busy"}`, []string{"429", "RESOURCE_LIMIT", "device stream busy"}},
		{"open at the relay ceiling carries its accounting", func(c *Client) error {
			_, e := c.SessionOpen(context.Background(), "dev-1", "native", "operator", "", 80, 24)
			return e
		}, "/v1/sessions", 429, `{"error":"RESOURCE_LIMIT: broker session table full (64/64 held, 64 closed and awaiting a poller's drain; a closed session frees its slot when a poller drains it or after 30 minutes idle)"}`, []string{"64/64 held", "awaiting a poller", "30 minutes idle"}},
		{"input on a jammed stream", func(c *Client) error {
			return c.SessionInput(context.Background(), "s-1", []byte("ls\n"))
		}, "/v1/sessions/s-1/input", 429, `{"error":"RESOURCE_LIMIT: device stream busy"}`, []string{"429", "RESOURCE_LIMIT", "device stream busy"}},
		{"close of a gone session", func(c *Client) error {
			return c.SessionClose(context.Background(), "s-1")
		}, "/v1/sessions/s-1/close", 404, `{"error":"SESSION_CLOSED"}`, []string{"404", "SESSION_CLOSED"}},
		{"resize across a reconnect", func(c *Client) error {
			return c.SessionResize(context.Background(), "s-1", 100, 40)
		}, "/v1/sessions/s-1/resize", 409, `{"error":"SESSION_LOST: device stream ended"}`, []string{"409", "SESSION_LOST", "device stream ended"}},
		{"poll of a vanished session", func(c *Client) error {
			_, _, _, _, e := c.SessionPoll(context.Background(), "s-1", "1s")
			return e
		}, "/v1/sessions/s-1/poll", 404, `{"error":"SESSION_CLOSED"}`, []string{"404", "SESSION_CLOSED"}},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					t.Errorf("path %s, want %s", r.URL.Path, tc.path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.code)
				fmt.Fprint(w, tc.body)
			}))
			defer s.Close()
			c := &Client{URL: s.URL, HTTP: s.Client()}
			e := tc.call(c)
			if e == nil {
				t.Fatalf("want an error carrying %v, got nil", tc.want)
			}
			for _, needle := range tc.want {
				if !strings.Contains(e.Error(), needle) {
					t.Fatalf("error %q lost %q", e.Error(), needle)
				}
			}
		})
	}
}

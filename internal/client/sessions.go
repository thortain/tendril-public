package client

import (
	"context"
	"fmt"
	"net/url"
)

// Terminal session client surface. Frames are ordered per session; Data is
// raw output bytes destined for the terminal, never a transport detail.

type SessionFrame struct {
	Op    string `json:"op"`
	Exit  int32  `json:"exit,omitempty"`
	Error string `json:"error,omitempty"`
	Data  []byte `json:"data,omitempty"`
}

func (c *Client) SessionOpen(ctx context.Context, deviceID, route, profile, shell string, cols, rows int32) (string, error) {
	var out struct {
		SessionID string `json:"session_id"`
	}
	body := map[string]any{"device_id": deviceID, "route": route, "profile": profile, "cols": cols, "rows": rows}
	if shell != "" {
		body["shell"] = shell
	}
	if e := c.Call(ctx, "POST", "/v1/sessions", body, &out); e != nil {
		return "", e
	}
	if out.SessionID == "" {
		return "", fmt.Errorf("SESSION_OPEN_FAILED: empty session id")
	}
	return out.SessionID, nil
}

func (c *Client) SessionInput(ctx context.Context, id string, data []byte) error {
	return c.Call(ctx, "POST", "/v1/sessions/"+url.PathEscape(id)+"/input", map[string]any{"data": data}, nil)
}

func (c *Client) SessionResize(ctx context.Context, id string, cols, rows int32) error {
	return c.Call(ctx, "POST", "/v1/sessions/"+url.PathEscape(id)+"/resize", map[string]any{"cols": cols, "rows": rows}, nil)
}

func (c *Client) SessionClose(ctx context.Context, id string) error {
	return c.Call(ctx, "POST", "/v1/sessions/"+url.PathEscape(id)+"/close", nil, nil)
}

// SessionPoll returns the delivered frames, whether the session ended, the
// broker's cumulative count of output frames it discarded for this session
// because nobody was polling fast enough, and the broker's token for *why* the
// session closed. The count is not optional: a transcript with holes in it is
// otherwise indistinguishable from a complete one. The reason is not optional
// either (#154): a device stream that vanished must not be reported as a clean
// exit, and the broker is the only party that saw which it was.
func (c *Client) SessionPoll(ctx context.Context, id, wait string) ([]SessionFrame, bool, int64, string, error) {
	var out struct {
		Frames  []SessionFrame `json:"frames"`
		Closed  bool           `json:"closed"`
		Dropped int64          `json:"dropped_output"`
		Reason  string         `json:"reason"`
	}
	if e := c.Call(ctx, "GET", "/v1/sessions/"+url.PathEscape(id)+"/poll?wait="+url.QueryEscape(wait), nil, &out); e != nil {
		return nil, false, 0, "", e
	}
	return out.Frames, out.Closed, out.Dropped, out.Reason, nil
}

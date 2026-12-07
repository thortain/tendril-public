package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/thortain/tendril-public/internal/management"
	"github.com/thortain/tendril-public/internal/protocol"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Management *management.Connection `json:"management,omitempty"`
	URL        string                 `json:"url"`
	CAFile     string                 `json:"ca_file"`
	TokenFile  string                 `json:"token_file"`
}
type Client struct {
	URL, Token string
	HTTP       *http.Client
}

type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string { return fmt.Sprintf("broker %d: %s", e.Status, e.Body) }

func New(path string) (*Client, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	var c Config
	if e = json.Unmarshal(b, &c); e != nil {
		return nil, e
	}
	if c.Management != nil {
		if c.URL != "" || c.TokenFile != "" || c.CAFile != "" {
			return nil, errors.New("select one management transport")
		}
		if _, err := management.Load(*c.Management); err != nil {
			return nil, err
		}
		return &Client{URL: "https://127.0.0.1", HTTP: &http.Client{Timeout: 35 * time.Second, Transport: &managementTransport{config: *c.Management}}}, nil
	}
	u, e := url.Parse(c.URL)
	if e != nil || u.Scheme != "https" || u.Hostname() != "127.0.0.1" {
		return nil, errors.New("client API must be https on 127.0.0.1")
	}
	ca, e := os.ReadFile(c.CAFile)
	if e != nil {
		return nil, e
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid CA")
	}
	token, e := os.ReadFile(c.TokenFile)
	if e != nil {
		return nil, e
	}
	return &Client{URL: strings.TrimSuffix(c.URL, "/"), Token: strings.TrimSpace(string(token)), HTTP: &http.Client{Timeout: 35 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13}, Proxy: nil}}}, nil
}
func (c *Client) Call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, e := json.Marshal(in)
		if e != nil {
			return e
		}
		body = bytes.NewReader(b)
	}
	r, e := http.NewRequestWithContext(ctx, method, c.URL+path, body)
	if e != nil {
		return e
	}
	r.Header.Set("Authorization", "Bearer "+c.Token)
	r.Header.Set("Content-Type", "application/json")
	res, e := c.HTTP.Do(r)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	b, e := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if e != nil {
		return e
	}
	if res.StatusCode >= 300 {
		return &HTTPError{Status: res.StatusCode, Body: strings.TrimSpace(string(b))}
	}
	if out == nil {
		// Calls with no response shape (input/close/resize) must not fail
		// unmarshalling into nothing; the status code already decided.
		return nil
	}
	return json.Unmarshal(b, out)
}

// TransferListFilter narrows the retained-transfer list. Empty fields and a
// zero limit are omitted from the request so broker defaults and broker-side
// validation apply, and the broker's own refusal tokens reach the caller
// intact: this is a transport, not a second place to decide what is valid.
type TransferListFilter struct {
	DeviceID  string
	Route     string
	Direction string
	State     string
	Limit     int
	Offset    int
}

func (c *Client) ListTransfers(ctx context.Context, f TransferListFilter) (protocol.TransferList, error) {
	q := url.Values{}
	if f.DeviceID != "" {
		q.Set("device_id", f.DeviceID)
	}
	if f.Route != "" {
		q.Set("route", f.Route)
	}
	if f.Direction != "" {
		q.Set("direction", f.Direction)
	}
	if f.State != "" {
		q.Set("state", f.State)
	}
	if f.Limit != 0 {
		q.Set("limit", strconv.Itoa(f.Limit))
	}
	if f.Offset != 0 {
		q.Set("offset", strconv.Itoa(f.Offset))
	}
	path := "/v1/transfers"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out protocol.TransferList
	if e := c.Call(ctx, "GET", path, nil, &out); e != nil {
		return protocol.TransferList{}, e
	}
	return out, nil
}

func (c *Client) Submit(ctx context.Context, r protocol.Request) (protocol.Job, error) {
	var j protocol.Job
	e := c.Call(ctx, "POST", "/v1/jobs", r, &j)
	return j, e
}

// JobListFilter carries the optional GET /v1/jobs filters. Empty fields and
// zero limits are omitted rather than sent as empty values, so the broker's
// defaults and its state-token validation apply: an unknown state must arrive
// as the broker's own refusal, not a locally invented pre-check.
type JobListFilter struct {
	DeviceID  string
	Route     string
	State     string
	RequestID string
	Since     string // RFC3339; the broker normalizes it to whole-second UTC
	Until     string
	Limit     int
	Offset    int
}

// ListJobs returns one page of retained job history with the broker's global
// counts. State accepts an exact job state or the aggregates "active" and
// "attention"; attention selects exactly the outcomes counted by
// counts.attention, so a caller can page through the same set a summary card
// advertises instead of re-deriving it.
func (c *Client) ListJobs(ctx context.Context, f JobListFilter) (protocol.JobList, error) {
	q := url.Values{}
	if f.DeviceID != "" {
		q.Set("device_id", f.DeviceID)
	}
	if f.Route != "" {
		q.Set("route", f.Route)
	}
	if f.State != "" {
		q.Set("state", f.State)
	}
	if f.RequestID != "" {
		q.Set("request_id", f.RequestID)
	}
	if f.Since != "" {
		q.Set("since", f.Since)
	}
	if f.Until != "" {
		q.Set("until", f.Until)
	}
	if f.Limit != 0 {
		q.Set("limit", strconv.Itoa(f.Limit))
	}
	if f.Offset != 0 {
		q.Set("offset", strconv.Itoa(f.Offset))
	}
	path := "/v1/jobs"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var out protocol.JobList
	if e := c.Call(ctx, "GET", path, nil, &out); e != nil {
		return protocol.JobList{}, e
	}
	return out, nil
}

func (c *Client) Job(ctx context.Context, id string) (protocol.Job, error) {
	var j protocol.Job
	e := c.Call(ctx, "GET", "/v1/jobs/"+url.PathEscape(id), nil, &j)
	return j, e
}
func (c *Client) Wait(ctx context.Context, j protocol.Job, wait time.Duration) (protocol.Job, error) {
	until := time.Now().Add(wait)
	for !protocol.Terminal(j.State) && time.Now().Before(until) {
		select {
		case <-ctx.Done():
			return j, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		var e error
		var fetched protocol.Job
		fetched, e = c.Job(ctx, j.ID)
		if e != nil {
			return j, e
		}
		j = fetched
	}
	return j, nil
}

// Independent Go SDK client against the disposable fixture created by the
// PowerShell drill. No installed configuration or device is accepted here.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type auth struct {
	token string
	base  http.RoundTripper
}

func (a auth) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+a.token)
	return a.base.RoundTrip(r)
}

func run(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var f struct {
		Disposable bool   `json:"disposable_mcp_fixture"`
		URL        string `json:"http_url"`
		TokenFile  string `json:"http_token_file"`
		DeviceID   string `json:"device_id"`
		Scratch    string `json:"scratch"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	if !f.Disposable || !strings.HasPrefix(f.URL, "http://127.0.0.1:") {
		return errors.New("disposable loopback fixture required")
	}
	token, err := os.ReadFile(f.TokenFile)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	base := &http.Transport{Proxy: nil}
	defer base.CloseIdleConnections()
	s, err := mcp.NewClient(&mcp.Implementation{Name: "tendril-go-acceptance", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: f.URL, HTTPClient: &http.Client{Timeout: 20 * time.Second, Transport: auth{strings.TrimSpace(string(token)), base}},
	}, nil)
	if err != nil {
		return err
	}
	defer s.Close()
	call := func(name string, args any) (map[string]any, error) {
		r, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			return nil, err
		}
		if r.IsError {
			return nil, errors.New("fixture tool failed")
		}
		b, _ := json.Marshal(r.StructuredContent)
		var out map[string]any
		err = json.Unmarshal(b, &out)
		return out, err
	}
	ds, err := call("devices", map[string]any{})
	if err != nil {
		return err
	}
	found := false
	for _, raw := range ds["devices"].([]any) {
		d := raw.(map[string]any)
		if d["device_id"] == f.DeviceID && d["route"] == "native" && d["profile"] == "operator" && d["online"] == true && d["identity"].(map[string]any)["home"] == f.Scratch {
			found = true
		}
	}
	if !found {
		return errors.New("fixture identity not observed")
	}
	var id [16]byte
	rand.Read(id[:])
	rid := "go-sdk-" + hex.EncodeToString(id[:])
	marker := filepath.Join(f.Scratch, rid+".txt")
	w, err := call("files_write", map[string]any{"device_id": f.DeviceID, "route": "native", "profile": "operator", "request_id": rid, "path": marker, "mode": "create", "content": "independent Go client\n"})
	if err != nil {
		return err
	}
	if w["state"] != "succeeded" {
		return errors.New("fixture write did not complete")
	}
	r, err := call("files_read", map[string]any{"device_id": f.DeviceID, "route": "native", "profile": "operator", "path": marker})
	if err != nil {
		return err
	}
	persisted, err := os.ReadFile(marker)
	if err != nil || r["content"] != string(persisted) || string(persisted) != "independent Go client\n" {
		return errors.New("Go SDK persisted readback mismatch")
	}
	if err := os.Remove(marker); err != nil {
		return err
	}
	fmt.Println("Observed: Go MCP SDK over HTTP, exact fixture identity, persisted file write/readback.")
	return nil
}

func main() {
	f := flag.String("fixture", "", "private disposable fixture manifest")
	flag.Parse()
	if err := run(*f); err != nil {
		fmt.Fprintln(os.Stderr, "Go SDK acceptance failed; inspect the private fixture")
		os.Exit(1)
	}
}

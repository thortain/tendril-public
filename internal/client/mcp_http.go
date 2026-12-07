package client

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ValidateMCPListen deliberately accepts only literal IPv4 loopback. No DNS,
// wildcard, proxy or LAN listener is part of this single-operator transport.
func ValidateMCPListen(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" {
		return errors.New("MCP HTTP listen must be 127.0.0.1:<port>")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 || strconv.Itoa(n) != port {
		return errors.New("invalid MCP HTTP port")
	}
	return nil
}

func loadMCPToken(path, operatorToken string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open MCP HTTP token file: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 4096 {
		return "", errors.New("MCP HTTP token file must be a regular file of at most 4096 bytes")
	}
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return "", errors.New("read MCP HTTP token file failed")
	}
	token := strings.TrimSpace(string(b))
	if len(token) < 32 || len(token) > 4096 {
		return "", errors.New("MCP HTTP requires a separate random token of at least 32 characters")
	}
	for _, ch := range token {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~+/=", ch) {
			return "", errors.New("MCP HTTP token must contain only bearer-token ASCII characters")
		}
	}
	if token == operatorToken {
		return "", errors.New("MCP HTTP token must differ from the broker operator token")
	}
	return token, nil
}

func (c *Client) mcpHTTPHandler(addr, token string) http.Handler {
	s := c.NewMCPServer()
	next := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 1 << 20,
	})
	want := sha256.Sum256([]byte(token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Do not trust forwarded headers or enable CORS. All callers must be on
		// this host and possess the separate MCP credential.
		if r.Host != addr || (len(r.Header.Values("Origin")) != 0 &&
			(len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != "http://"+addr)) {
			http.Error(w, "forbidden origin or host", http.StatusForbidden)
			return
		}
		auth := r.Header.Get("Authorization")
		got := sha256.Sum256([]byte(strings.TrimPrefix(auth, "Bearer ")))
		if len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(auth, "Bearer ") || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="tendril-mcp"`)
			http.Error(w, "MCP authentication required", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/mcp" || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RunMCPHTTP is optional, loopback-only and single-operator. It does not expose
// the broker token, implement OAuth, or authorize publishing a reverse proxy.
func (c *Client) RunMCPHTTP(ctx context.Context, addr, tokenFile string) error {
	if err := ValidateMCPListen(addr); err != nil {
		return err
	}
	token, err := loadMCPToken(tokenFile, c.Token)
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp4", addr)
	if err != nil {
		return err
	}
	defer l.Close()
	s := &http.Server{
		Handler:           c.mcpHTTPHandler(l.Addr().String(), token),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	stopped := make(chan struct{})
	defer close(stopped)
	go func() {
		select {
		case <-ctx.Done():
			// Closing MCP connections does not issue remote job cancellations.
			_ = s.Close()
		case <-stopped:
		}
	}()
	log.Printf("Tendril MCP listening on http://%s/mcp (loopback, bearer authentication)", l.Addr())
	err = s.Serve(l)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

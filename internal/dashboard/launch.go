package dashboard

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// LaunchTicket is the shared ownership handshake for the CLI, desktop tray
// and notification. The listener must prove possession of the protected key
// before receiving it. Older listeners without proof must be upgraded.
func LaunchTicket(ctx context.Context, stateDir string, port int) (string, error) {
	if stateDir == "" {
		return "", errors.New("launch requires the dashboard state directory")
	}
	if port < 1 || port > 65535 {
		return "", errors.New("dashboard port out of range")
	}
	b, err := os.ReadFile(filepath.Join(stateDir, fmt.Sprintf("launcher-%d.key", port)))
	if err != nil {
		return "", fmt.Errorf("launcher key unreadable for dashboard port %d: %w", port, err)
	}
	key := strings.TrimSpace(string(b))
	if len(key) < 32 || len(key) > 512 || strings.ContainsAny(key, " \t\r\n") {
		return "", errors.New("invalid launcher key")
	}
	address := fmt.Sprintf("127.0.0.1:%d", port)
	c := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer c.CloseIdleConnections()
	var nonceBytes [32]byte
	if _, err := rand.Read(nonceBytes[:]); err != nil {
		return "", errors.New("launcher randomness unavailable")
	}
	nonce := base64.RawURLEncoding.EncodeToString(nonceBytes[:])
	proofRequest, _ := http.NewRequestWithContext(ctx, "POST", "http://"+address+"/api/launch-proof", nil)
	proofRequest.Header.Set("X-Tendril-Nonce", nonce)
	proofResponse, err := c.Do(proofRequest)
	if err != nil {
		return "", errors.New("local dashboard unavailable")
	}
	var proof struct {
		Proof string `json:"proof"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(proofResponse.Body, 4096)).Decode(&proof)
	proofResponse.Body.Close()
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("tendril-launch-proof-v1:" + nonce))
	got, proofErr := base64.RawURLEncoding.Strict().DecodeString(proof.Proof)
	if proofResponse.StatusCode != http.StatusOK || decodeErr != nil || proofErr != nil || !hmac.Equal(got, mac.Sum(nil)) {
		return "", errors.New("dashboard ownership proof failed; refusing to send the launcher key")
	}
	request, _ := http.NewRequestWithContext(ctx, "POST", "http://"+address+"/api/launch", nil)
	request.Header.Set("Authorization", "Bearer "+key)
	r, err := c.Do(request)
	if err != nil {
		return "", errors.New("local dashboard unavailable")
	}
	defer r.Body.Close()
	var result struct {
		URL string `json:"url"`
	}
	if r.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&result) != nil {
		return "", errors.New("dashboard authorization failed")
	}
	if !validLaunchURL(result.URL, address) {
		return "", errors.New("invalid dashboard destination")
	}
	return result.URL, nil
}

func validLaunchURL(raw, address string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Host != address || u.User != nil || u.Path != "/" || u.ForceQuery || !strings.HasPrefix(u.Fragment, "connect=") {
		return false
	}
	// Only this canonical public cache nonce is allowed. The authorization
	// ticket stays in the fragment, never in a query or a foreign destination.
	if u.RawQuery == "" {
		return true
	}
	if !strings.HasPrefix(u.RawQuery, "launch=") {
		return false
	}
	nonce := strings.TrimPrefix(u.RawQuery, "launch=")
	if len(nonce) != 43 {
		return false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(nonce)
	return err == nil && len(decoded) == 32
}

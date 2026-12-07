package dashboard

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

type operatorConfig struct {
	Issuer     string            `json:"issuer"`
	ClientID   string            `json:"client_id"`
	MFAContext string            `json:"mfa_acr"`
	Operators  map[string]string `json:"operators"` // Immutable provider subject to display name.
}

type signInAttempt struct {
	browser, nonce, verifier string
	started                  time.Time
}

type operatorSignIn struct {
	config   operatorConfig
	oauth    oauth2.Config
	verify   *oidc.IDTokenVerifier
	client   *http.Client
	attempts map[string]signInAttempt // protected by Server.mu
}

const signInWindow = 5 * time.Minute

func httpsEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

// EnableOperatorSignIn selects named sign-in exclusively for this listener.
// Use a registered public loopback client. No client secret or refresh grant
// is needed by the dashboard. Configure before serving any requests.
func (s *Server) EnableOperatorSignIn(ctx context.Context, settings io.Reader) error {
	return s.enableOperatorSignIn(ctx, settings, http.DefaultTransport)
}

func (s *Server) enableOperatorSignIn(ctx context.Context, settings io.Reader, transport http.RoundTripper) error {
	var cfg operatorConfig
	raw, err := io.ReadAll(io.LimitReader(settings, 65537))
	if err != nil || len(raw) > 65536 {
		return errors.New("invalid operator sign-in configuration")
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if d.Decode(&cfg) != nil || d.Decode(new(any)) != io.EOF || !httpsEndpoint(cfg.Issuer) || strings.Contains(cfg.Issuer, "?") || cfg.ClientID == "" || strings.TrimSpace(cfg.MFAContext) == "" || len(cfg.Operators) == 0 || s.localStatus != nil {
		return errors.New("operator sign-in requires an HTTPS issuer, client ID, MFA context and named subjects")
	}
	for sub, name := range cfg.Operators {
		if strings.TrimSpace(sub) == "" || strings.TrimSpace(name) == "" {
			return errors.New("operator subject and display name are required")
		}
	}
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, client), cfg.Issuer)
	if err != nil {
		return errors.New("could not verify operator issuer discovery")
	}
	endpoint := provider.Endpoint()
	var metadata struct {
		Keys string `json:"jwks_uri"`
	}
	if provider.Claims(&metadata) != nil || !httpsEndpoint(endpoint.AuthURL) || !httpsEndpoint(endpoint.TokenURL) || !httpsEndpoint(metadata.Keys) {
		return errors.New("operator endpoints must use HTTPS")
	}
	endpoint.AuthStyle = oauth2.AuthStyleInParams
	// The signing key cache must outlive the startup discovery context.
	s.signIn = &operatorSignIn{config: cfg, client: client, attempts: make(map[string]signInAttempt),
		verify: provider.VerifierContext(oidc.ClientContext(context.Background(), client), &oidc.Config{ClientID: cfg.ClientID}),
		oauth:  oauth2.Config{ClientID: cfg.ClientID, Endpoint: endpoint, RedirectURL: "http://" + s.address + "/auth/callback", Scopes: []string{oidc.ScopeOpenID}}}
	return nil
}

func (s *Server) flowCookie(value string, age int) *http.Cookie {
	// The IdP returns by top-level GET. Only this short-lived correlation
	// cookie needs Lax. The operator session itself remains Strict.
	return &http.Cookie{Name: "tendril_signin_" + s.port, Value: value, Path: "/auth/callback", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: age}
}

func (s *Server) startOperatorSignIn(w http.ResponseWriter) {
	p := s.signIn
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for state, attempt := range p.attempts {
		if !now.Before(attempt.started.Add(signInWindow)) {
			delete(p.attempts, state)
		}
	}
	if len(p.attempts) >= 64 {
		failure(w, 429, "Too many pending sign-ins.")
		return
	}
	state := secret()
	attempt := signInAttempt{browser: secret(), nonce: secret(), verifier: oauth2.GenerateVerifier(), started: now}
	p.attempts[state] = attempt
	http.SetCookie(w, s.flowCookie(attempt.browser, int(signInWindow.Seconds())))
	location := p.oauth.AuthCodeURL(state, oidc.Nonce(attempt.nonce), oauth2.S256ChallengeOption(attempt.verifier),
		oauth2.SetAuthURLParam("max_age", "0"), oauth2.SetAuthURLParam("prompt", "login"), oauth2.SetAuthURLParam("acr_values", p.config.MFAContext))
	reply(w, 200, map[string]string{"url": location})
}

func (s *Server) takeSignInAttempt(r *http.Request, state string) (signInAttempt, bool) {
	cookie, err := r.Cookie(s.flowCookie("", 0).Name)
	if err != nil {
		return signInAttempt{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	attempt, ok := s.signIn.attempts[state]
	if !ok || subtle.ConstantTimeCompare([]byte(attempt.browser), []byte(cookie.Value)) != 1 {
		return signInAttempt{}, false
	}
	delete(s.signIn.attempts, state)
	return attempt, s.now().Before(attempt.started.Add(signInWindow))
}

func (s *Server) operatorCallback(w http.ResponseWriter, r *http.Request) {
	// Keep codes, raw claims and provider error details out of pages and logs.
	reject := func() { http.Redirect(w, r, "/?signin=failed", http.StatusSeeOther) }
	q := r.URL.Query()
	if len(q["state"]) != 1 {
		reject()
		return
	}
	attempt, ok := s.takeSignInAttempt(r, q.Get("state"))
	if !ok {
		reject()
		return
	}
	http.SetCookie(w, s.flowCookie("", -1))
	if q.Has("error") || len(q["code"]) != 1 || q.Get("code") == "" {
		reject()
		return
	}
	p := s.signIn
	ctx, cancel := context.WithTimeout(oidc.ClientContext(r.Context(), p.client), 12*time.Second)
	defer cancel()
	token, err := p.oauth.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(attempt.verifier))
	if err != nil {
		reject()
		return
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := p.verify.Verify(ctx, raw)
	if err != nil || id.Nonce != attempt.nonce || id.Issuer != p.config.Issuer {
		reject()
		return
	}
	var claims struct {
		ACR      string `json:"acr"`
		Party    string `json:"azp"`
		AuthTime int64  `json:"auth_time"`
	}
	now := s.now()
	if id.Claims(&claims) != nil || !p.permits(id, claims.ACR, claims.Party, time.Unix(claims.AuthTime, 0), attempt.started, now) {
		reject()
		return
	}
	digest := sha256.Sum256([]byte(id.Issuer + "\x00" + id.Subject))
	actor := hex.EncodeToString(digest[:16])
	s.mu.Lock()
	s.prune()
	verified := time.Unix(claims.AuthTime, 0)
	if verified.After(now) {
		verified = now
	}
	_, ok = s.issueSession(w, r, verified, p.config.Operators[id.Subject], actor)
	s.mu.Unlock()
	if !ok {
		return
	}
	s.diagnostics.record(diagnosticEvent{Kind: "http", Resource: "session", Code: "OK", Method: "POST", Status: 200, Actor: actor}, false)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (p *operatorSignIn) permits(id *oidc.IDToken, acr, party string, authenticated, started, now time.Time) bool {
	if p.config.Operators[id.Subject] == "" || acr != p.config.MFAContext || !slices.Contains(id.Audience, p.config.ClientID) {
		return false
	}
	if party != "" && party != p.config.ClientID || len(id.Audience) > 1 && party == "" {
		return false
	}
	return !authenticated.Before(started.Add(-time.Minute)) && !authenticated.After(now.Add(time.Minute)) &&
		!id.IssuedAt.Before(authenticated.Add(-time.Minute)) && !id.IssuedAt.After(now.Add(time.Minute)) && now.Before(id.Expiry)
}

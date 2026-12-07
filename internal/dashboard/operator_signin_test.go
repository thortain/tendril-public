package dashboard

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

// This disposable HTTPS issuer exchanges a real S256-bound authorization code
// and publishes its signing key through discovery. No live account is involved.
func TestNamedOperatorSignIn(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var issuer, nonce, challenge, issuedCode, scenario string
	var exchanges int
	enc := base64.RawURLEncoding.EncodeToString
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]any{"keys": []any{map[string]string{"kty": "RSA", "alg": "RS256", "kid": "fixture", "use": "sig", "n": enc(key.N.Bytes()), "e": enc(big.NewInt(int64(key.E)).Bytes())}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		exchanges++
		if r.FormValue("client_id") != "console" || r.FormValue("redirect_uri") != "http://127.0.0.1:9460/auth/callback" || r.FormValue("code") != issuedCode || issuedCode == "" || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != challenge {
			failure(w, 400, "invalid grant")
			return
		}
		issuedCode = ""
		now := time.Now()
		claims := map[string]any{"iss": issuer, "sub": "operator-123", "aud": "console", "nonce": nonce, "acr": "fixture-mfa", "iat": now.Unix(), "auth_time": now.Unix(), "exp": now.Add(time.Minute).Unix()}
		switch scenario {
		case "no-mfa":
			delete(claims, "acr")
		case "weak":
			claims["acr"] = "password"
		case "unlisted":
			claims["sub"] = "other"
		case "nonce":
			claims["nonce"] = "other"
		case "issuer":
			claims["iss"] = "https://other.invalid"
		case "audience":
			claims["aud"] = "another-client"
		case "party":
			claims["azp"] = "another-client"
		case "ambiguous-audience":
			claims["aud"] = []string{"console", "another-client"}
		case "stale-login":
			claims["auth_time"] = now.Add(-time.Hour).Unix()
		case "expired-token":
			claims["exp"] = now.Add(-time.Minute).Unix()
		}
		body, _ := json.Marshal(claims)
		signing := enc([]byte(`{"alg":"RS256","kid":"fixture"}`)) + "." + enc(body)
		hash := sha256.Sum256([]byte(signing))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
		if err != nil {
			t.Error(err)
			return
		}
		if scenario == "signature" {
			sig[0] ^= 1
		}
		reply(w, 200, map[string]string{"access_token": "disposable", "token_type": "Bearer", "id_token": signing + "." + enc(sig)})
	})
	provider := httptest.NewTLSServer(mux)
	defer provider.Close()
	issuer = provider.URL
	cfg, _ := json.Marshal(operatorConfig{Issuer: issuer, ClientID: "console", MFAContext: "fixture-mfa", Operators: map[string]string{"operator-123": "Operator 1"}})
	s, _ := New(&fakeBroker{}, "127.0.0.1:9460")
	if err = s.enableOperatorSignIn(t.Context(), strings.NewReader(string(cfg)), provider.Client().Transport); err != nil {
		t.Fatal(err)
	}
	if r := request(s, "GET", "/", "", map[string]string{"Host": "localhost:9460"}, nil); r.Code != 303 || r.Header().Get("Location") != "http://127.0.0.1:9460/" {
		t.Fatal("named sign-in must begin on the registered callback host")
	}
	if r := request(s, "POST", "/api/launch", "", map[string]string{"Authorization": "Bearer " + s.launchKey}, nil); r.Code != 403 {
		t.Fatal("launcher enabled on named-only listener")
	}
	if r := request(s, "POST", "/api/sign-in", "{}", nil, nil); r.Code != 403 {
		t.Fatal("foreign sign-in initiation")
	}
	for _, test := range []string{"success", "no-mfa", "weak", "unlisted", "nonce", "issuer", "audience", "party", "ambiguous-audience", "stale-login", "expired-token", "signature", "expired-flow", "wrong-browser"} {
		t.Run(test, func(t *testing.T) {
			scenario = test
			start := request(s, "POST", "/api/sign-in", "{}", browserHeaders(""), nil)
			if start.Code != 200 {
				t.Fatal("start", start.Code)
			}
			var link map[string]string
			json.Unmarshal(start.Body.Bytes(), &link)
			u, err := url.Parse(link["url"])
			if err != nil {
				t.Fatal(err)
			}
			q := u.Query()
			nonce = q.Get("nonce")
			challenge = q.Get("code_challenge")
			if u.Scheme != "https" || u.Path != "/authorize" || q.Get("code_challenge_method") != "S256" || q.Get("prompt") != "login" || q.Get("max_age") != "0" || nonce == "" || q.Get("acr_values") != "fixture-mfa" {
				t.Fatal("authorization request")
			}
			cookie := start.Result().Cookies()[0]
			if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/auth/callback" {
				t.Fatal("correlation cookie scope")
			}
			issuedCode = secret()
			callback := "/auth/callback?code=" + issuedCode + "&state=" + q.Get("state")
			before := exchanges
			if test == "expired-flow" {
				s.now = func() time.Time { return time.Now().Add(signInWindow) }
				defer func() { s.now = time.Now }()
			}
			if test == "wrong-browser" {
				cookie.Value = secret()
			}
			result := request(s, "GET", callback, "", nil, cookie)
			if result.Code != 303 {
				t.Fatal("callback", result.Code)
			}
			if test == "success" {
				if result.Header().Get("Location") != "/" {
					t.Fatal("valid operator rejected")
				}
				var sessionCookie *http.Cookie
				for _, c := range result.Result().Cookies() {
					if c.Name == s.cookieName() {
						sessionCookie = c
					}
				}
				if sessionCookie == nil || !sessionCookie.HttpOnly || sessionCookie.SameSite != http.SameSiteStrictMode {
					t.Fatal("missing protected operator session")
				}
				reopen := request(s, "POST", "/api/session", "{}", browserHeaders(""), sessionCookie)
				var session map[string]string
				json.Unmarshal(reopen.Body.Bytes(), &session)
				if reopen.Code != 200 || session["operator"] != "Operator 1" || request(s, "GET", "/api/devices", "", nil, sessionCookie).Code != 200 {
					t.Fatal("named operator could not use dashboard")
				}
				if request(s, "POST", "/api/session/logout", "{}", browserHeaders(session["csrf_token"]), sessionCookie).Code != 204 || request(s, "GET", "/api/devices", "", nil, sessionCookie).Code != 401 {
					t.Fatal("named logout")
				}
			} else {
				if result.Header().Get("Location") != "/?signin=failed" {
					t.Fatal("unexpected sign-in")
				}
				for _, c := range result.Result().Cookies() {
					if c.Name == s.cookieName() {
						t.Fatal("rejected operator obtained cookie")
					}
				}
			}
			if test == "expired-flow" || test == "wrong-browser" {
				if exchanges != before {
					t.Fatal("unbound/expired callback exchanged code")
				}
			}
			before = exchanges
			if r := request(s, "GET", callback, "", nil, cookie); r.Header().Get("Location") != "/?signin=failed" || exchanges != before {
				t.Fatal("callback replay")
			}
		})
	}
}

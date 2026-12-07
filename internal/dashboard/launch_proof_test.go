package dashboard

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestLaunchProofBindsCanonicalNonceAndRejectsBrowserRequests(t *testing.T) {
	s, _ := NewLocal("127.0.0.1:9460", func() any { return nil })
	nonce := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	r := request(s, "POST", "/api/launch-proof", "", map[string]string{"X-Tendril-Nonce": nonce}, nil)
	if r.Code != 200 {
		t.Fatalf("proof status=%d", r.Code)
	}
	var response map[string]string
	if err := json.Unmarshal(r.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte(s.launchKey))
	mac.Write([]byte("tendril-launch-proof-v1:" + nonce))
	proof, err := base64.RawURLEncoding.Strict().DecodeString(response["proof"])
	if err != nil || !hmac.Equal(proof, mac.Sum(nil)) {
		t.Fatal("proof did not bind nonce to this server key")
	}
	if strings.Contains(r.Body.String(), s.launchKey) || len(s.launches) != 0 || len(s.sessions) != 0 {
		t.Fatal("proof disclosed a key or granted authentication")
	}
	for _, headers := range []map[string]string{
		{"X-Tendril-Nonce": nonce, "Origin": "http://127.0.0.1:9460"},
		{"X-Tendril-Nonce": nonce, "Sec-Fetch-Site": "same-origin"},
		{"X-Tendril-Nonce": nonce, "Origin": "https://foreign.invalid"},
	} {
		if got := request(s, "POST", "/api/launch-proof", "", headers, nil); got.Code != 401 {
			t.Fatal("browser origin obtained proof")
		}
	}
	for _, invalid := range []string{"", strings.Repeat("A", 42), strings.Repeat("A", 4096), strings.Repeat("!", 43), strings.Repeat("A", 42) + "B"} {
		if got := request(s, "POST", "/api/launch-proof", "", map[string]string{"X-Tendril-Nonce": invalid}, nil); got.Code != 400 {
			t.Fatal("invalid nonce accepted")
		}
	}
}

func TestLaunchNavigationNonceIsFreshAndCannotAuthorize(t *testing.T) {
	s, _ := NewLocal("127.0.0.1:9460", func() any { return nil })
	previous := ""
	for i := 0; i < 2; i++ {
		r := request(s, "POST", "/api/launch", "", map[string]string{"Authorization": "Bearer " + s.launchKey}, nil)
		if r.Code != 200 {
			t.Fatal("owner launch failed")
		}
		var response map[string]string
		if err := json.Unmarshal(r.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(response["url"])
		if err != nil {
			t.Fatal(err)
		}
		nonce := u.Query().Get("launch")
		decoded, err := base64.RawURLEncoding.Strict().DecodeString(nonce)
		if err != nil || len(decoded) != 32 || len(u.Query()) != 1 || nonce == previous {
			t.Fatal("navigation nonce missing, malformed or reused")
		}
		code := strings.TrimPrefix(u.Fragment, "connect=")
		if code == nonce || !strings.HasPrefix(u.Fragment, "connect=") {
			t.Fatal("authorization code exposed in document query")
		}
		if _, ok := s.launches[nonce]; ok {
			t.Fatal("navigation nonce became an authorization ticket")
		}
		if got := request(s, "POST", "/api/session", `{"code":"`+nonce+`"}`, browserHeaders(""), nil); got.Code != 401 {
			t.Fatal("navigation nonce authorized browser")
		}
		if got := request(s, "POST", "/api/session", `{"code":"`+code+`"}`, browserHeaders(""), nil); got.Code != 200 {
			t.Fatal("fragment ticket did not authorize browser")
		}
		previous = nonce
	}
}

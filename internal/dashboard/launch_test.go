package dashboard

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLaunchTicketOwnershipAndRedirectBoundary(t *testing.T) {
	const key = "test-launcher-key-with-at-least-32-characters"
	for _, scenario := range []string{"owned", "404", "405", "wrong-proof", "proof-redirect", "launch-redirect", "foreign-destination"} {
		t.Run(scenario, func(t *testing.T) {
			var bearer, foreignRequests atomic.Int32
			foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { foreignRequests.Add(1); w.WriteHeader(200) }))
			defer foreign.Close()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" {
					bearer.Add(1)
				}
				switch r.URL.Path {
				case "/api/launch-proof":
					if r.Header.Get("Authorization") != "" {
						t.Error("proof request disclosed bearer")
					}
					if scenario == "404" {
						http.NotFound(w, r)
						return
					}
					if scenario == "405" {
						w.WriteHeader(405)
						return
					}
					if scenario == "proof-redirect" {
						http.Redirect(w, r, foreign.URL, 307)
						return
					}
					mac := hmac.New(sha256.New, []byte(key))
					mac.Write([]byte("tendril-launch-proof-v1:" + r.Header.Get("X-Tendril-Nonce")))
					proof := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
					if scenario == "wrong-proof" {
						proof = "untrusted"
					}
					json.NewEncoder(w).Encode(map[string]string{"proof": proof})
				case "/api/launch":
					if r.Header.Get("Authorization") != "Bearer "+key {
						t.Error("wrong launcher key")
					}
					if scenario == "launch-redirect" {
						http.Redirect(w, r, foreign.URL, 307)
						return
					}
					destination := "http://" + r.Host + "/#connect=ticket"
					if scenario == "foreign-destination" {
						destination = foreign.URL + "/#connect=ticket"
					}
					json.NewEncoder(w).Encode(map[string]string{"url": destination})
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			u, _ := url.Parse(srv.URL)
			port, _ := strconv.Atoi(u.Port())
			state := t.TempDir()
			if err := os.WriteFile(filepath.Join(state, "launcher-"+u.Port()+".key"), []byte(key+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := LaunchTicket(context.Background(), state, port)
			if scenario == "owned" {
				if err != nil || got != srv.URL+"/#connect=ticket" || bearer.Load() != 1 {
					t.Fatalf("owned launch failed: %v", err)
				}
				if _, err := LaunchTicket(context.Background(), filepath.Join(state, "missing"), port); err == nil || !strings.Contains(err.Error(), "launcher key unreadable") {
					t.Fatalf("missing key: %v", err)
				}
			} else if err == nil {
				t.Fatal("untrusted launch accepted")
			}
			if scenario != "owned" && scenario != "launch-redirect" && scenario != "foreign-destination" && bearer.Load() != 0 {
				t.Fatal("key sent without ownership proof")
			}
			if foreignRequests.Load() != 0 {
				t.Fatal("launcher followed a redirect")
			}
		})
	}
}

func TestLaunchDestinationAcceptsOnlyExpectedPublicNonce(t *testing.T) {
	const address = "127.0.0.1:9460"
	nonce := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for _, raw := range []string{"http://" + address + "/#connect=ticket", "http://" + address + "/?launch=" + nonce + "#connect=ticket"} {
		if !validLaunchURL(raw, address) {
			t.Fatal("valid protected launch destination rejected")
		}
	}
	for _, raw := range []string{
		"https://" + address + "/?launch=" + nonce + "#connect=ticket",
		"http://foreign.invalid:9460/?launch=" + nonce + "#connect=ticket",
		"http://user@" + address + "/?launch=" + nonce + "#connect=ticket",
		"http://" + address + "/other?launch=" + nonce + "#connect=ticket",
		"http://" + address + "/?other=" + nonce + "#connect=ticket",
		"http://" + address + "/?launch=" + nonce + "&launch=" + nonce + "#connect=ticket",
		"http://" + address + "/?launch=" + nonce + "&extra=yes#connect=ticket",
		"http://" + address + "/?launch=%41" + nonce[1:] + "#connect=ticket",
		"http://" + address + "/?launch=" + nonce[:42] + "B#connect=ticket",
		"http://" + address + "/?launch=short#connect=ticket",
		"http://" + address + "/?#connect=ticket",
	} {
		if validLaunchURL(raw, address) {
			t.Fatalf("unsafe launch destination accepted: %s", raw)
		}
	}
}

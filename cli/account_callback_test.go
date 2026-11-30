package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCallbackRejectsInvalidRequestsAndConsumesOnce(t *testing.T) {
	state, code := strings.Repeat("s", 43), strings.Repeat("c", 43)
	callback, err := newLoginCallback(state)
	if err != nil {
		t.Fatal(err)
	}
	defer callback.close()
	var exchanges atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	callback.serve(context.Background(), func(received string) error {
		exchanges.Add(1)
		if received != code {
			t.Error("unexpected authorization code")
		}
		close(entered)
		<-release
		return nil
	})
	address, _ := url.Parse(callback.redirectURI())
	if address.Hostname() != "127.0.0.1" || !callback.listener.Addr().(*net.TCPAddr).IP.IsLoopback() {
		t.Fatal("listener was not bound to loopback")
	}
	validQuery := "?code=" + code + "&state=" + state
	for _, test := range []struct{ method, path, query, host string }{
		{"GET", "/callback", "?code=" + code + "&state=wrong", ""},
		{"GET", "/callback", validQuery + "&state=" + state, ""},
		{"GET", "/callback", validQuery + "&code=" + code, ""},
		{"GET", "/callback", validQuery + "&error=access_denied", ""},
		{"GET", "/callback", validQuery + "&extra=value", ""},
		{"GET", "/callback", "?code=short&state=" + state, ""},
		{"GET", "/callback", "?error=unknown&state=" + state, ""},
		{"GET", "/callback", validQuery, "evil.example"},
		{"GET", "/elsewhere", validQuery, ""},
		{"GET", "/%63allback", validQuery, ""},
		{"POST", "/callback", validQuery, ""},
		{"OPTIONS", "/callback", validQuery, ""},
	} {
		req, _ := http.NewRequest(test.method, address.Scheme+"://"+address.Host+test.path+test.query, nil)
		if test.host != "" {
			req.Host = test.host
		}
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if response.StatusCode < 400 || exchanges.Load() != 0 {
			t.Fatalf("accepted invalid callback: %s %s", test.method, test.path)
		}
	}
	finished := make(chan error, 1)
	go func() {
		response, err := http.Get(callback.redirectURI() + validQuery)
		if err == nil {
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if response.StatusCode != 200 || !strings.Contains(string(body), "Build something great.") ||
				strings.Contains(string(body), code) || strings.Contains(string(body), state) ||
				response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Referrer-Policy") != "no-referrer" {
				err = errors.New("unsafe or incorrect callback page")
			}
		}
		finished <- err
	}()
	<-entered
	response, err := http.Get(callback.redirectURI() + validQuery)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusConflict || exchanges.Load() != 1 {
		t.Error("concurrent callback was accepted")
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if err := <-callback.result; err != nil {
		t.Fatal(err)
	}
}

func TestCallbackDenialNeverExchangesCredentials(t *testing.T) {
	callback, err := newLoginCallback(strings.Repeat("s", 43))
	if err != nil {
		t.Fatal(err)
	}
	defer callback.close()
	callback.serve(context.Background(), func(string) error { t.Error("denied callback exchanged credentials"); return nil })
	response, err := http.Get(callback.redirectURI() + "?error=access_denied&state=" + callback.state)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if err := <-callback.result; err == nil || !strings.Contains(string(body), "Connection canceled") {
		t.Fatal("cancellation was not reported")
	}
}

type failingLoginStore struct{ memoryAccountStore }

func (*failingLoginStore) Save(accountCredentials) error { return errors.New("keyring unavailable") }

func TestDesktopLoginExchangesCallbackAndClosesListener(t *testing.T) {
	for _, failSave := range []bool{false, true} {
		for _, noBrowser := range []bool{false, true} {
			t.Run(map[bool]string{false: "success", true: "save failure"}[failSave]+map[bool]string{false: " with browser", true: " without browser"}[noBrowser], func(t *testing.T) {
				var store accountStore = &memoryAccountStore{}
				if failSave {
					store = &failingLoginStore{}
				}
				var output bytes.Buffer
				var redirect, state, challenge string
				var exchanges, completed atomic.Int32
				code := strings.Repeat("c", 43)
				started, browserFinished := make(chan struct{}), make(chan struct{})
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var body map[string]string
					json.NewDecoder(r.Body).Decode(&body)
					switch body["action"] {
					case "start":
						redirect, state, challenge = body["redirectUri"], body["state"], body["codeChallenge"]
						if body["mode"] != "callback" || !callbackCodePattern.MatchString(state) {
							t.Error("desktop login did not request a secure callback")
						}
						json.NewEncoder(w).Encode(map[string]any{"mode": "callback", "sessionId": strings.Repeat("s", 32), "deviceCode": strings.Repeat("d", 43), "userCode": "ABCD-EFGH", "expiresIn": 30, "interval": 1})
						close(started)
					case "exchange":
						exchanges.Add(1)
						proof := sha256.Sum256([]byte(body["codeVerifier"]))
						if body["authorizationCode"] != code || body["redirectUri"] != redirect ||
							body["deviceCode"] != strings.Repeat("d", 43) || base64.RawURLEncoding.EncodeToString(proof[:]) != challenge {
							t.Error("callback exchange lost its proof or redirect binding")
						}
						json.NewEncoder(w).Encode(struct {
							Status string `json:"status"`
							accountCredentials
						}{"authorized", testCredentials()})
					case "complete":
						completed.Add(1)
						stored, _ := store.Load()
						if failSave || stored.IDToken != "private-id-token" || r.Header.Get("Authorization") != "Bearer private-id-token" {
							t.Error("server completion preceded credential storage")
						}
						json.NewEncoder(w).Encode(map[string]string{"status": "complete"})
					default:
						t.Error("unexpected action")
					}
				}))
				defer server.Close()
				visit := func(openCtx context.Context, link string) error {
					defer close(browserFinished)
					<-started
					if strings.Contains(link, state) || strings.Contains(link, "redirectUri") || strings.Contains(link, "ABCD") {
						t.Error("browser login link contains unnecessary secrets")
					}
					response, err := http.Get(redirect + "?code=" + code + "&state=" + state)
					if err != nil {
						t.Error(err)
						return err
					}
					body, _ := io.ReadAll(response.Body)
					response.Body.Close()
					if strings.Contains(string(body), "Build something great.") == failSave {
						t.Error("browser success did not reflect credential storage")
					}
					// A browser launcher may stay alive after successfully opening the tab.
					if !noBrowser {
						<-openCtx.Done()
					}
					return nil
				}
				client := &accountClient{config: accountConfig{APIURL: server.URL, LoginURL: "https://glowbom.com/draw/"},
					http: server.Client(), store: store, out: &output, open: visit}
				if noBrowser {
					client.open = func(context.Context, string) error { t.Error("--no-browser called the opener"); return nil }
					go visit(context.Background(), "manual browser")
				}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				err := client.login(ctx, noBrowser, false, "")
				<-browserFinished
				if (err != nil) != failSave || exchanges.Load() != 1 || (completed.Load() == 1) == failSave {
					t.Fatalf("unexpected login outcome: %v", err)
				}
				address, _ := url.Parse(redirect)
				connection, err := net.DialTimeout("tcp", address.Host, time.Second)
				if err == nil {
					connection.Close()
					t.Error("listener remained open after login")
				}
				for _, secret := range []string{code, state, "private-", "ABCD-EFGH", strings.Repeat("d", 43)} {
					if strings.Contains(output.String(), secret) {
						t.Error("desktop login printed a secret or unused terminal code")
					}
				}
			})
		}
	}
}

func TestDesktopLoginCancellationClosesListenerWithoutPolling(t *testing.T) {
	var redirect string
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		if body["action"] != "start" {
			t.Error("callback flow polled the server")
		}
		redirect = body["redirectUri"]
		json.NewEncoder(w).Encode(map[string]any{"mode": "callback", "sessionId": strings.Repeat("s", 32), "deviceCode": strings.Repeat("d", 43), "userCode": "ABCD-EFGH", "expiresIn": 30, "interval": 1})
	}))
	defer server.Close()
	client := &accountClient{config: accountConfig{APIURL: server.URL, LoginURL: "https://glowbom.com/draw/"},
		http: server.Client(), store: &memoryAccountStore{}, out: io.Discard, open: func(openCtx context.Context, _ string) error {
			cancel()
			<-openCtx.Done()
			return openCtx.Err()
		}}
	if err := client.login(ctx, false, false, ""); err == nil {
		t.Fatal("canceled login succeeded")
	}
	address, _ := url.Parse(redirect)
	connection, err := net.DialTimeout("tcp", address.Host, time.Second)
	if err == nil {
		connection.Close()
		t.Fatal("listener remained open after cancellation")
	}
}

func TestLoginCallbackCloseReleasesListenerBeforeServeBegins(t *testing.T) {
	callback, err := newLoginCallback("fixture-state")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = callback.listener.Close() })
	address := callback.listener.Addr().String()
	// Shutdown can finish before Serve registers the reserved listener.
	callback.server = &http.Server{}
	callback.close()
	connection, err := net.DialTimeout("tcp", address, time.Second)
	if err == nil {
		_ = connection.Close()
		t.Fatal("callback reservation remained open before Serve began")
	}
}

func TestPrivateReviewLoginBindsBrowserAndPreservesAccountUntilApproval(t *testing.T) {
	invite := "GBR-" + strings.Repeat("a", 43)
	handoff := strings.Repeat("b", 43)
	for _, tc := range []struct {
		name, audience, label string
		deny, omitProof       bool
	}{
		{"apple", "apple", "Apple Review", false, false},
		{"yc", "yc", "YC Demo", false, false},
		{"sfp", "sfp", "Solo Founders Program", false, false},
		{"speedrun", "speedrun", "a16z Speedrun", false, false},
		{"experiential", "experiential", "Experiential Labs", false, false},
		{"denied", "yc", "", true, false},
		{"old service", "", "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := testCredentials()
			previous.UID = "previous"
			store := &memoryAccountStore{}
			_ = store.Save(previous)
			starts := make(chan map[string]string, 1)
			var output bytes.Buffer
			var exchanges atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if body["action"] != "start" && body["reviewCode"] != "" {
					t.Error("private invite was sent after start")
				}
				switch body["action"] {
				case "start":
					if body["mode"] != "callback" || body["reviewCode"] != invite {
						t.Error("did not start private callback")
					}
					starts <- body
					reply := map[string]any{"mode": "callback", "sessionId": strings.Repeat("s", 32), "deviceCode": strings.Repeat("d", 43),
						"userCode": "ABCD-EFGH", "expiresIn": 10, "interval": 1}
					if !tc.omitProof {
						reply["reviewProof"], reply["reviewAudience"] = handoff, tc.audience
					}
					json.NewEncoder(w).Encode(reply)
				case "exchange":
					exchanges.Add(1)
					json.NewEncoder(w).Encode(struct {
						Status string `json:"status"`
						accountCredentials
					}{"authorized", testCredentials()})
				case "complete":
					io.WriteString(w, "{}")
				default:
					t.Error("unexpected action")
				}
			}))
			defer server.Close()
			browserDone := make(chan struct{})
			client := &accountClient{config: accountConfig{APIURL: server.URL, LoginURL: "https://glowbom.com/draw/"},
				http: server.Client(), store: store, out: &output, open: func(_ context.Context, link string) error {
					defer close(browserDone)
					if tc.omitProof {
						t.Error("opened ordinary login for a private invite")
						return errors.New("unexpected browser")
					}
					u, err := url.Parse(link)
					if err != nil || strings.Contains(link, invite) || strings.Contains(u.RawQuery, handoff) ||
						u.Path != "/draw/desktop-review/" || u.Query().Get("flow") != "cli" || u.Fragment != "review="+handoff {
						t.Error("browser did not receive the isolated review URL")
					}
					before, _ := store.Load()
					if before.UID != previous.UID {
						t.Error("replaced the active account before approval")
					}
					req := <-starts
					query := url.Values{"state": {req["state"]}}
					if tc.deny {
						query.Set("error", "access_denied")
					} else {
						query.Set("code", strings.Repeat("c", 43))
					}
					response, err := http.Get(req["redirectUri"] + "?" + query.Encode())
					if err != nil {
						t.Error(err)
						return err
					}
					defer response.Body.Close()
					page, _ := io.ReadAll(response.Body)
					expected := "Connection canceled"
					if !tc.deny {
						expected = "Signed in as " + tc.label
					}
					if !strings.Contains(string(page), expected) || strings.Contains(string(page), handoff) {
						t.Error("incorrect callback page")
					}
					return nil
				}}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			err := client.login(ctx, false, false, invite)
			success := !tc.deny && !tc.omitProof
			if !tc.omitProof {
				<-browserDone
			}
			saved, _ := store.Load()
			if tc.deny && !errors.Is(err, errBrowserLoginDenied) {
				t.Fatal("browser cancellation looked like a service failure")
			}
			if (err == nil) != success || (saved.UID == testCredentials().UID) != success || (exchanges.Load() == 1) != success {
				t.Fatalf("incorrect login result: %v", err)
			}
			if strings.Contains(output.String(), handoff) || strings.Contains(output.String(), invite) {
				t.Error("private login data appeared in CLI output")
			}
		})
	}
}

func TestReadPrivateReviewInvite(t *testing.T) {
	code := "GBR-" + strings.Repeat("A", 43)
	for _, value := range []string{code, code + "\n", code + "\r\n"} {
		if got, err := readReviewCode(strings.NewReader(value)); err != nil || got != code {
			t.Fatal("valid private invite was rejected")
		}
	}
	for _, value := range []string{"", "GLOWBOM-APPLE", strings.ToLower(code), code + "\nextra", "GBR-" + strings.Repeat("$", 43)} {
		if _, err := readReviewCode(strings.NewReader(value)); err == nil {
			t.Fatal("invalid private invite was accepted")
		}
	}
}

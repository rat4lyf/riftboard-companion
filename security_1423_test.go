package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCredentialClientsNeverFollowRedirects(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer target.Close()
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", target.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	roots := x509.NewCertPool()
	roots.AddCert(source.Certificate())
	backend := backendHTTPClient()
	backend.Transport = source.Client().Transport
	clients := map[string]*http.Client{"backend": backend, "LCU": localLCUClient(), "Riot": riotHTTPClient(roots)}
	for name, client := range clients {
		t.Run(name, func(t *testing.T) {
			request, err := http.NewRequest(http.MethodPost, source.URL, strings.NewReader(`{"snapshot":null}`))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Authorization", "Bearer private-test-credential")
			response, err := client.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusTemporaryRedirect {
				t.Fatalf("redirect followed: HTTP %d", response.StatusCode)
			}
		})
	}
	if redirected.Load() != 0 {
		t.Fatal("redirect target received a request")
	}
}

func TestLocalQuestControlsRejectBrowserAttacksAndInvalidJSON(t *testing.T) {
	controls := newLocalQuestControls()
	handler := questControlsHandler(controls)
	tests := []struct {
		name, method, host, origin, body string
		status                           int
	}{
		{"DNS rebinding", "GET", "hostile.example:18765", "", "", 403},
		{"cross-origin read", "GET", questControlAddress, "https://hostile.example", "", 403},
		{"cross-origin write", "POST", questControlAddress, "https://hostile.example", `{"key":"BLUE:UTILITY","value":2}`, 403},
		{"origin required", "POST", questControlAddress, "", `{"key":"BLUE:UTILITY","value":2}`, 403},
		{"trailing JSON", "POST", questControlAddress, "http://" + questControlAddress, `{"key":"BLUE:UTILITY","value":2} {}`, 400},
		{"unknown fields", "POST", questControlAddress, "http://" + questControlAddress, `{"key":"BLUE:UTILITY","value":2,"extra":true}`, 400},
		{"valid write", "POST", questControlAddress, "http://" + questControlAddress, `{"key":"BLUE:UTILITY","value":2}`, 200},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, "http://"+test.host+"/api", strings.NewReader(test.body))
			request.Host = test.host
			request.Header.Set("Origin", test.origin)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("HTTP %d; wanted %d: %s", response.Code, test.status, response.Body.String())
			}
			if response.Header().Get("X-Frame-Options") != "DENY" {
				t.Fatal("page can be framed")
			}
		})
	}
	if controls.valuesCopy()["BLUE:UTILITY"] != 2 {
		t.Fatal("valid override missing")
	}
}

func TestRecoveryStateIsScopedToBroadcasterAndBackend(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	now := time.Now().UTC()
	first := Config{ChannelID: "123", EBSURL: "https://one.example"}
	tracker, restored := restoreSessionTracker(now, recoveryScopeForConfig(first))
	if restored {
		t.Fatal("unexpected existing state")
	}
	if err := tracker.saveRecoveryState(); err != nil {
		t.Fatal(err)
	}
	if _, ok := restoreSessionTracker(now.Add(time.Second), recoveryScopeForConfig(first)); !ok {
		t.Fatal("same channel did not restore")
	}
	for _, config := range []Config{{ChannelID: "456", EBSURL: first.EBSURL}, {ChannelID: first.ChannelID, EBSURL: "https://two.example"}} {
		if _, ok := restoreSessionTracker(now.Add(time.Second), recoveryScopeForConfig(config)); ok {
			t.Fatal("different channel/backend restored previous results")
		}
	}
}

func TestPollDelayCanBeCancelledImmediately(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	if sleepUntilNext(ctx, 10000) {
		t.Fatal("cancelled worker continued")
	}
	if time.Since(started) > time.Second {
		t.Fatal("stop waited for polling interval")
	}
}

func TestLCUTransportReusedAndIdleConnectionsExpire(t *testing.T) {
	first := localLCUClient()
	if first != localLCUClient() {
		t.Fatal("each poll creates an orphaned connection pool")
	}
	transport, ok := first.Transport.(*http.Transport)
	if !ok || transport.IdleConnTimeout <= 0 || transport.MaxConnsPerHost <= 0 {
		t.Fatal("LCU connection pool has no lifetime or concurrency bound")
	}
}

func TestSavedConfigTokenMatchesServerRules(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	for _, token := range []string{"valid-companion-token-123", "invalid:companion-token", "invalid\tcompanion-token", "invalid\fcompanion-token", "invalid\u00a0companion-token", "invalid\ufeffcompanion-token"} {
		t.Run(token, func(t *testing.T) {
			encoded, err := json.Marshal(Config{ChannelID: "123456", EBSURL: "https://riftboard.example", Token: token})
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(configPath(), encoded, 0600); err != nil {
				t.Fatal(err)
			}
			_, err = readConfig()
			if token == "valid-companion-token-123" && err != nil {
				t.Fatal(err)
			}
			if token != "valid-companion-token-123" && err == nil {
				t.Fatal("invalid token accepted")
			}
		})
	}
}

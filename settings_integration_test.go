package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNativeSetupConfigValidationMatchesWorker(t *testing.T) {
	base := Config{ChannelID: "123456", EBSURL: "https://scoreboard.example", Token: strings.Repeat("a", 64), PollMS: 2000}
	cases := []struct {
		name  string
		edit  func(*Config)
		valid bool
	}{
		{"same existing identity", func(c *Config) {}, true},
		{"normalize before saving", func(c *Config) { c.ChannelID = " 123456 "; c.EBSURL = " https://scoreboard.example/ " }, true},
		{"http backend", func(c *Config) { c.EBSURL = "http://scoreboard.example" }, false},
		{"credentials in URL", func(c *Config) { c.EBSURL = "https://user:password@scoreboard.example" }, false},
		{"path in origin", func(c *Config) { c.EBSURL = "https://scoreboard.example/health" }, false},
		{"query in origin", func(c *Config) { c.EBSURL = "https://scoreboard.example?token=x" }, false},
		{"fragment in origin", func(c *Config) { c.EBSURL = "https://scoreboard.example#fragment" }, false},
		{"username not numeric ID", func(c *Config) { c.ChannelID = "streamer" }, false},
		{"empty token", func(c *Config) { c.Token = "" }, false},
		{"token separator", func(c *Config) { c.Token = "token:should-not-pass" }, false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			c := base
			tt.edit(&c)
			got, err := validateConfig(c)
			if (err == nil) != tt.valid {
				t.Fatalf("valid=%v, error=%v", tt.valid, err)
			}
			if err == nil && recoveryScopeForConfig(got) != recoveryScopeForConfig(base) {
				t.Fatal("setup normalization changed existing session identity")
			}
		})
	}
}

func TestNativeConnectionCheckRejectsRedirectAndCanBeCancelled(t *testing.T) {
	var targetHits int
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	}))
	defer target.Close()
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", target.URL)
		w.WriteHeader(http.StatusFound)
	}))
	defer source.Close()
	client := backendHTTPClient()
	client.Transport = source.Client().Transport
	c := Config{EBSURL: source.URL}
	if err := healthCheck(context.Background(), c, client); err == nil {
		t.Fatal("redirect accepted")
	}
	if targetHits != 0 {
		t.Fatal("redirect target contacted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if err := healthCheck(ctx, c, client); err == nil {
		t.Fatal("cancelled request accepted")
	}
	if time.Since(start) > time.Second {
		t.Fatal("cancellation delayed")
	}
}

//go:build windows

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsDPAPIRoundTripAndLegacyMigration(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	c := Config{ChannelID: "123456", EBSURL: "https://backend.example", Token: strings.Repeat("a", 64), PollMS: 2000}
	original, _ := json.Marshal(c)
	if err := os.WriteFile(configPath(), original, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := readConfig()
	if err != nil || got != c {
		t.Fatalf("legacy load failed: %v", err)
	}
	data, err := os.ReadFile(configPath())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(c.Token)) || bytes.Contains(data, []byte(`"token":`)) {
		t.Fatal("legacy plaintext not migrated")
	}
	var envelope storedSettings
	if err := json.Unmarshal(data, &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.TokenProtection != settingsProtection || envelope.ProtectedToken == "" || envelope.Token != "" {
		t.Fatal("incorrect protected envelope")
	}
	if got, err = readConfig(); err != nil || got != c {
		t.Fatalf("DPAPI reload failed: %v", err)
	}
	if recoveryScopeForConfig(got) != recoveryScopeForConfig(c) {
		t.Fatal("settings upgrade changed session identity")
	}

	// Test real DPAPI authentication, not a fake codec provider.
	ciphertext, err := base64.StdEncoding.DecodeString(envelope.ProtectedToken)
	if err != nil || len(ciphertext) == 0 {
		t.Fatal("missing DPAPI ciphertext")
	}
	ciphertext[0] ^= 0xff
	envelope.ProtectedToken = base64.StdEncoding.EncodeToString(ciphertext)
	damaged, _ := json.Marshal(envelope)
	if err := os.WriteFile(configPath(), damaged, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := loadSettings(); err == nil || got.Token != "" {
		t.Fatal("damaged DPAPI accepted")
	}
	unchanged, err := os.ReadFile(configPath())
	if err != nil || !bytes.Equal(unchanged, damaged) {
		t.Fatal("failed unlock modified saved settings")
	}
}

func TestWindowsInvalidLegacySettingsRemainUnchanged(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	original := []byte(`{"channelId":"123456","ebsUrl":"http://invalid.example","token":"synthetic-private-token","pollMs":2000}`)
	if err := os.WriteFile(configPath(), original, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSettings(); err == nil {
		t.Fatal("invalid legacy settings migrated")
	}
	got, err := os.ReadFile(configPath())
	if err != nil || !bytes.Equal(got, original) {
		t.Fatal("invalid legacy settings overwritten")
	}
}

func TestWindowsNativeProcessPath(t *testing.T) {
	want, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	got, err := leagueProcessImage(uint32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(filepath.Clean(got), filepath.Clean(want)) {
		t.Fatalf("native process path mismatch: %q != %q", got, want)
	}
}

func TestWindowsStartupOptInLifecycle(t *testing.T) {
	if os.Getenv("RIFTBOARD_TEST_ISOLATED_PROFILE") != "1" {
		t.Skip("requires explicitly isolated Windows user profile")
	}
	enabled, err := startupEnabled()
	if err != nil {
		t.Fatal(err)
	}
	if enabled {
		t.Skip("existing startup choice must not be modified by this test")
	}
	t.Cleanup(func() {
		if err := setStartup(false); err != nil {
			t.Error(err)
		}
	})
	if err := setStartup(true); err != nil {
		t.Fatal(err)
	}
	if enabled, err = startupEnabled(); err != nil || !enabled {
		t.Fatalf("startup not enabled: %v", err)
	}
	if err := setStartup(false); err != nil {
		t.Fatal(err)
	}
	if enabled, err = startupEnabled(); err != nil || enabled {
		t.Fatalf("startup not disabled: %v", err)
	}
	if err := setStartup(false); err != nil {
		t.Fatal("disabling missing startup value must be idempotent", err)
	}
}

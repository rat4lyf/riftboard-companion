package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProtectedSettingsRejectAmbiguityAndCorruption(t *testing.T) {
	good := storedSettings{ChannelID: "123", EBSURL: "https://backend.example", ProtectedToken: base64.StdEncoding.EncodeToString([]byte("ciphertext")), TokenProtection: settingsProtection, PollMS: 2000}
	cases := []struct {
		name   string
		edit   func(*storedSettings)
		unlock func([]byte) ([]byte, error)
	}{
		{"plaintext and ciphertext", func(s *storedSettings) { s.Token = "legacy-secret-token" }, nil},
		{"unknown protection", func(s *storedSettings) { s.TokenProtection = "unknown" }, nil},
		{"missing protection", func(s *storedSettings) { s.TokenProtection = "" }, nil},
		{"missing ciphertext", func(s *storedSettings) { s.ProtectedToken = "" }, nil},
		{"invalid base64", func(s *storedSettings) { s.ProtectedToken = "%%%" }, nil},
		{"wrong user or damaged ciphertext", func(s *storedSettings) {}, func([]byte) ([]byte, error) { return nil, errors.New("fake-native-error-must-not-leak") }},
		{"empty decrypted token", func(s *storedSettings) {}, func([]byte) ([]byte, error) { return nil, nil }},
		{"oversized decrypted token", func(s *storedSettings) {}, func([]byte) ([]byte, error) { return bytes.Repeat([]byte{'a'}, 257), nil }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			s := good
			tt.edit(&s)
			data, _ := json.Marshal(s)
			unlock := tt.unlock
			if unlock == nil {
				unlock = func([]byte) ([]byte, error) {
					t.Fatal("protection provider called for malformed settings")
					return nil, nil
				}
			}
			got, err := decodeSettings(data, unlock)
			if err == nil || got.Token != "" {
				t.Fatal("invalid protected settings accepted or token leaked")
			}
			if strings.Contains(err.Error(), "fake-native-error") {
				t.Fatal("provider details leaked")
			}
			if got.ChannelID != s.ChannelID || got.EBSURL != s.EBSURL {
				t.Fatal("nonsecret recovery details were lost")
			}
		})
	}
}

func TestSettingsCodecRoundTripStoresOnlyProtectedToken(t *testing.T) {
	c := Config{ChannelID: "123456", EBSURL: "https://backend.example", Token: "synthetic-private-token-for-codec-only", PollMS: 2000}
	// Stub protection verifies the serialization contract; native DPAPI has separate Windows tests.
	protect := func(in []byte) ([]byte, error) {
		if string(in) != c.Token {
			t.Fatal("wrong provider input")
		}
		return []byte("test-ciphertext"), nil
	}
	data, err := encodeSettings(c, protect)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(c.Token)) || bytes.Contains(data, []byte(`"token":`)) {
		t.Fatal("plaintext token persisted")
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		t.Fatal(err)
	}
	if _, ok := envelope["token"]; ok {
		t.Fatal("legacy plaintext field persisted")
	}
	got, err := decodeSettings(data, func(in []byte) ([]byte, error) {
		if string(in) != "test-ciphertext" {
			t.Fatal("wrong protected input")
		}
		return []byte(c.Token), nil
	})
	if err != nil || got != c {
		t.Fatalf("roundtrip failed: %v", err)
	}
}

func TestSettingsProtectionFailureProducesNoWritableData(t *testing.T) {
	c := Config{ChannelID: "123", Token: "new-synthetic-token"}
	data, err := encodeSettings(c, func([]byte) ([]byte, error) { return nil, errors.New("unavailable") })
	if err == nil || data != nil {
		t.Fatal("failed protection produced persistent data")
	}
}

func TestInvalidSettingsSavePreservesPreviousFile(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	original := []byte(`{"token":"old-synthetic-token"}`)
	if err := os.WriteFile(configPath(), original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := saveSettings(Config{ChannelID: "123", Token: ""}); err == nil {
		t.Fatal("empty token save accepted")
	}
	got, err := os.ReadFile(configPath())
	if err != nil || !bytes.Equal(got, original) {
		t.Fatal("failed save changed previous settings")
	}
}

func TestSettingsAtomicWriterReplacesAndCleansTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeSettingsFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "new" {
		t.Fatal("settings were not replaced")
	}
	badTarget := filepath.Join(dir, "directory")
	if err := os.Mkdir(badTarget, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(badTarget, "keep")
	if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeSettingsFile(badTarget, []byte("must-fail")); err == nil {
		t.Fatal("replaced non-empty directory")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("failed replacement removed prior contents")
	}
	temps, err := filepath.Glob(filepath.Join(dir, ".settings-*.tmp"))
	if err != nil || len(temps) != 0 {
		t.Fatal("temporary settings files left behind")
	}
}

func TestSettingsReadLimitsAndLegacyCompatibility(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	c := Config{ChannelID: "123456", EBSURL: "https://backend.example", Token: "legacy-synthetic-private-token", PollMS: 2000}
	data, _ := json.Marshal(c)
	got, err := decodeSettings(data, func([]byte) ([]byte, error) { t.Fatal("legacy data sent to provider"); return nil, nil })
	if err != nil || got != c {
		t.Fatalf("legacy config no longer compatible: %v", err)
	}
	if err := os.WriteFile(configPath(), bytes.Repeat([]byte{' '}, maxSettingsBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSettings(); err == nil {
		t.Fatal("oversized file accepted")
	}
}

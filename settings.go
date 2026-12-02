package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const settingsProtection = "windows-dpapi-v1"
const maxSettingsBytes = 64 * 1024

// The legacy token field is accepted for upgrades. New Windows saves persist
// only protectedToken, protected to the current Windows user by DPAPI.
type storedSettings struct {
	ChannelID       string `json:"channelId"`
	Token           string `json:"token,omitempty"`
	ProtectedToken  string `json:"protectedToken,omitempty"`
	TokenProtection string `json:"tokenProtection,omitempty"`
	EBSURL          string `json:"ebsUrl"`
	PollMS          int    `json:"pollMs"`
	Region          string `json:"region,omitempty"`
}

func loadSettings() (Config, error) {
	file, err := os.Open(configPath())
	if err != nil {
		return Config{}, err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxSettingsBytes+1))
	file.Close()
	if err != nil {
		return Config{}, fmt.Errorf("cannot read settings: %w", err)
	}
	if len(data) > maxSettingsBytes {
		return Config{}, errors.New("settings file exceeds size limit")
	}
	config, err := decodeSettings(data, unprotectSettingsToken)
	if err != nil {
		return config, err
	}
	if settingsMigrateLegacy {
		var stored storedSettings
		// decodeSettings already checked this JSON and its protection metadata.
		_ = json.Unmarshal(data, &stored)
		if stored.Token != "" {
			normalized, err := validateConfig(config)
			if err != nil {
				return config, err
			}
			if err := saveSettings(normalized); err != nil {
				return config, fmt.Errorf("could not upgrade legacy token storage: %w", err)
			}
			config = normalized
		}
	}
	return config, nil
}

func decodeSettings(data []byte, unprotect func([]byte) ([]byte, error)) (Config, error) {
	var stored storedSettings
	if err := json.Unmarshal(data, &stored); err != nil {
		return Config{}, errors.New("cannot read settings JSON")
	}
	config := Config{ChannelID: stored.ChannelID, EBSURL: stored.EBSURL, PollMS: stored.PollMS, Region: stored.Region}
	if stored.TokenProtection == "" && stored.ProtectedToken == "" {
		config.Token = stored.Token
		return config, nil
	}
	if stored.TokenProtection != settingsProtection || stored.ProtectedToken == "" || stored.Token != "" {
		return config, errors.New("invalid protected token settings; enter the companion token again")
	}
	protected, err := base64.StdEncoding.Strict().DecodeString(stored.ProtectedToken)
	if err != nil || len(protected) == 0 {
		return config, errors.New("invalid protected token data; enter the companion token again")
	}
	token, err := unprotect(protected)
	if err != nil {
		return config, errors.New("cannot unlock the companion token for this Windows user; enter it again in Setup")
	}
	defer clear(token)
	if len(token) == 0 || len(token) > 256 {
		return config, errors.New("invalid protected companion token length")
	}
	config.Token = string(token)
	return config, nil
}

func encodeSettings(config Config, protect func([]byte) ([]byte, error)) ([]byte, error) {
	if len(config.Token) == 0 || len(config.Token) > 256 {
		return nil, errors.New("invalid companion token length")
	}
	token := []byte(config.Token)
	defer clear(token)
	protected, err := protect(token)
	if err != nil {
		return nil, errors.New("could not protect the companion token with Windows DPAPI; settings were not changed")
	}
	if len(protected) == 0 {
		return nil, errors.New("Windows token protection returned no data; settings were not changed")
	}
	stored := storedSettings{
		ChannelID: config.ChannelID, ProtectedToken: base64.StdEncoding.EncodeToString(protected),
		TokenProtection: settingsProtection, EBSURL: config.EBSURL, PollMS: config.PollMS, Region: config.Region,
	}
	data, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func saveSettings(config Config) error {
	data, err := encodeSettings(config, protectSettingsToken)
	if err != nil {
		return err
	}
	return writeSettingsFile(configPath(), data)
}

// Write and flush a sibling temporary file first. A failed replacement must
// leave the previous settings (including any legacy token) intact.
func writeSettingsFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".settings-*.tmp")
	if err != nil {
		return fmt.Errorf("cannot create settings file: %w", err)
	}
	name := file.Name()
	defer os.Remove(name)
	if err = file.Chmod(0600); err != nil {
		file.Close()
		return err
	}
	if _, err = file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err = file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err = replaceSettingsFile(name, path); err != nil {
		return fmt.Errorf("cannot replace settings file; previous settings retained: %w", err)
	}
	return nil
}

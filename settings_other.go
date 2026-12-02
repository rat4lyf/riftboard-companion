//go:build !windows

package main

import (
	"errors"
	"os"
)

const settingsMigrateLegacy = false

// The companion is distributed for Windows. These stubs permit portable data
// tests without pretending that non-Windows saves can use Windows DPAPI.
func protectSettingsToken([]byte) ([]byte, error) {
	return nil, errors.New("Windows DPAPI is unavailable on this platform")
}
func unprotectSettingsToken([]byte) ([]byte, error) {
	return nil, errors.New("Windows DPAPI is unavailable on this platform")
}
func replaceSettingsFile(from, to string) error { return os.Rename(from, to) }

//go:build !windows

package main

import "errors"

func startupEnabled() (bool, error) { return false, nil }
func setStartup(bool) error {
	return errors.New("Windows startup registration is unavailable on this platform")
}

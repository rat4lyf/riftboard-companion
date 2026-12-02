//go:build !windows

package main

import "errors"

func setup() error {
	return errors.New("the companion setup window requires Windows 10 or later")
}

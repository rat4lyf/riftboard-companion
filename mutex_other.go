//go:build !windows

package main

import (
	"fmt"
	"os/exec"
)

func acquireSingleInstance() (func(), error) { return func() {}, nil }
func setHideWindow(cmd *exec.Cmd)            {}
func showError(msg string)                   { fmt.Println(msg) }

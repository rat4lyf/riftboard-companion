//go:build windows

package main

import (
	"errors"
	"os/exec"
	"syscall"
	"unsafe"
)

func acquireSingleInstance() (func(), error) {
	dll := syscall.NewLazyDLL("kernel32.dll")
	proc := dll.NewProc("CreateMutexW")
	name, _ := syscall.UTF16PtrFromString("Local\\RiftboardLiveCompanion_v1")
	h, _, lastErr := proc.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return nil, errors.New("could not create process lock")
	}
	if errno, ok := lastErr.(syscall.Errno); ok && errno == 183 {
		syscall.CloseHandle(syscall.Handle(h))
		return nil, errors.New("companion is already running")
	}
	return func() { syscall.CloseHandle(syscall.Handle(h)) }, nil
}
func setHideWindow(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }
func showError(msg string) {
	dll := syscall.NewLazyDLL("user32.dll")
	title, _ := syscall.UTF16PtrFromString("Riftboard Companion")
	s, _ := syscall.UTF16PtrFromString(msg)
	dll.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(s)), uintptr(unsafe.Pointer(title)), 0x10)
}

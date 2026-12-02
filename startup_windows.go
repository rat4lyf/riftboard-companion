//go:build windows

package main

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

const startupRunPath = `Software\Microsoft\Windows\CurrentVersion\Run`
const startupRunName = "RiftboardCompanion"

var startupAdvapi32 = syscall.NewLazyDLL("advapi32.dll")
var startupCreateKey = startupAdvapi32.NewProc("RegCreateKeyExW")
var startupSetValue = startupAdvapi32.NewProc("RegSetValueExW")
var startupDeleteValue = startupAdvapi32.NewProc("RegDeleteValueW")

// Reading setup state never creates a Run key or changes startup preference.
func startupEnabled() (bool, error) {
	path, _ := syscall.UTF16PtrFromString(startupRunPath)
	var key syscall.Handle
	err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, path, 0, syscall.KEY_QUERY_VALUE, &key)
	if err == syscall.ERROR_FILE_NOT_FOUND {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer syscall.RegCloseKey(key)
	name, _ := syscall.UTF16PtrFromString(startupRunName)
	var kind, size uint32
	err = syscall.RegQueryValueEx(key, name, nil, &kind, nil, &size)
	if err == syscall.ERROR_FILE_NOT_FOUND {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return (kind == syscall.REG_SZ || kind == syscall.REG_EXPAND_SZ) && size > 2, nil
}

func setStartup(enabled bool) error {
	path, _ := syscall.UTF16PtrFromString(startupRunPath)
	name, _ := syscall.UTF16PtrFromString(startupRunName)
	if !enabled {
		var key syscall.Handle
		err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, path, 0, syscall.KEY_SET_VALUE, &key)
		if err == syscall.ERROR_FILE_NOT_FOUND {
			return nil
		}
		if err != nil {
			return err
		}
		defer syscall.RegCloseKey(key)
		result, _, _ := startupDeleteValue.Call(uintptr(key), uintptr(unsafe.Pointer(name)))
		if result != 0 && syscall.Errno(result) != syscall.ERROR_FILE_NOT_FOUND {
			return syscall.Errno(result)
		}
		return nil
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	for _, ch := range executable {
		if ch == '"' {
			return errors.New("executable path contains an invalid quote")
		}
	}
	value, err := syscall.UTF16FromString(`"` + executable + `" --run`)
	if err != nil {
		return err
	}
	var key syscall.Handle
	result, _, _ := startupCreateKey.Call(syscall.HKEY_CURRENT_USER, uintptr(unsafe.Pointer(path)), 0, 0, 0, syscall.KEY_SET_VALUE, 0, uintptr(unsafe.Pointer(&key)), 0)
	if result != 0 {
		return syscall.Errno(result)
	}
	defer syscall.RegCloseKey(key)
	result, _, _ = startupSetValue.Call(uintptr(key), uintptr(unsafe.Pointer(name)), 0, syscall.REG_SZ, uintptr(unsafe.Pointer(&value[0])), uintptr(len(value)*2))
	if result != 0 {
		return syscall.Errno(result)
	}
	return nil
}

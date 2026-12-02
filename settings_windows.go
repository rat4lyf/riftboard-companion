//go:build windows

package main

import (
	"errors"
	"runtime"
	"syscall"
	"unsafe"
)

const settingsMigrateLegacy = true

var settingsCrypt32 = syscall.NewLazyDLL("crypt32.dll")
var settingsProtectData = settingsCrypt32.NewProc("CryptProtectData")
var settingsUnprotectData = settingsCrypt32.NewProc("CryptUnprotectData")
var settingsKernel32 = syscall.NewLazyDLL("kernel32.dll")
var settingsLocalFree = settingsKernel32.NewProc("LocalFree")
var settingsMoveFileEx = settingsKernel32.NewProc("MoveFileExW")

type settingsDataBlob struct {
	Size uint32
	Data *byte
}

func protectSettingsToken(token []byte) ([]byte, error)       { return settingsDPAPI(token, true) }
func unprotectSettingsToken(protected []byte) ([]byte, error) { return settingsDPAPI(protected, false) }

func settingsDPAPI(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 || len(data) > maxSettingsBytes {
		return nil, errors.New("invalid token protection input size")
	}
	input := settingsDataBlob{Size: uint32(len(data)), Data: &data[0]}
	var output settingsDataBlob
	const cryptprotectUIForbidden = 0x1
	var result uintptr
	var callErr error
	if protect {
		description, _ := syscall.UTF16PtrFromString("Riftboard Companion token")
		// Deliberately no CRYPTPROTECT_LOCAL_MACHINE: protection belongs to this user.
		result, _, callErr = settingsProtectData.Call(uintptr(unsafe.Pointer(&input)), uintptr(unsafe.Pointer(description)), 0, 0, 0, cryptprotectUIForbidden, uintptr(unsafe.Pointer(&output)))
	} else {
		result, _, callErr = settingsUnprotectData.Call(uintptr(unsafe.Pointer(&input)), 0, 0, 0, 0, cryptprotectUIForbidden, uintptr(unsafe.Pointer(&output)))
	}
	runtime.KeepAlive(data)
	if result == 0 {
		if callErr == syscall.Errno(0) {
			callErr = syscall.EINVAL
		}
		return nil, callErr
	}
	if output.Data == nil {
		return nil, errors.New("Windows token protection returned no data")
	}
	defer settingsLocalFree.Call(uintptr(unsafe.Pointer(output.Data)))
	if output.Size == 0 || output.Size > maxSettingsBytes {
		return nil, errors.New("Windows token protection returned invalid data length")
	}
	resultBytes := unsafe.Slice(output.Data, int(output.Size))
	defer clear(resultBytes)
	return append([]byte(nil), resultBytes...), nil
}

func replaceSettingsFile(from, to string) error {
	source, err := syscall.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	target, err := syscall.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	const movefileReplaceExisting = 0x1
	const movefileWriteThrough = 0x8
	ok, _, callErr := settingsMoveFileEx.Call(uintptr(unsafe.Pointer(source)), uintptr(unsafe.Pointer(target)), movefileReplaceExisting|movefileWriteThrough)
	if ok == 0 {
		if callErr == syscall.Errno(0) {
			callErr = syscall.EINVAL
		}
		return callErr
	}
	return nil
}

//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var processLockfileProbe struct {
	sync.Mutex
	last time.Time
	path string
}

var queryLeagueProcessImage = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryFullProcessImageNameW")

// Only invoked after the usual install paths fail. Native process APIs support
// installations on other drives without launching a shell or inspecting any
// process command line (which could contain authentication tokens).
func discoverLeagueLockfile() string {
	processLockfileProbe.Lock()
	defer processLockfileProbe.Unlock()
	if time.Since(processLockfileProbe.last) < 60*time.Second {
		return processLockfileProbe.path
	}
	processLockfileProbe.last = time.Now()
	processLockfileProbe.path = ""
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(snapshot)
	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = syscall.Process32First(snapshot, &entry); err == nil; err = syscall.Process32Next(snapshot, &entry) {
		if !strings.EqualFold(syscall.UTF16ToString(entry.ExeFile[:]), "LeagueClient.exe") {
			continue
		}
		image, err := leagueProcessImage(entry.ProcessID)
		if err != nil || !strings.EqualFold(filepath.Base(image), "LeagueClient.exe") {
			continue
		}
		lock := filepath.Join(filepath.Dir(image), "lockfile")
		if info, err := os.Stat(lock); err == nil && info.Mode().IsRegular() {
			processLockfileProbe.path = lock
			return lock
		}
	}
	return ""
}

func leagueProcessImage(pid uint32) (string, error) {
	const processQueryLimitedInformation = 0x1000
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, pid)
	if err != nil {
		return "", err
	}
	defer syscall.CloseHandle(handle)
	buffer := make([]uint16, 32768)
	size := uint32(len(buffer))
	ok, _, callErr := queryLeagueProcessImage.Call(uintptr(handle), 0, uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		if callErr == syscall.Errno(0) {
			callErr = syscall.EINVAL
		}
		return "", callErr
	}
	return syscall.UTF16ToString(buffer[:size]), nil
}

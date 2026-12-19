//go:build windows

package ports

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

const (
	lockfileExclusiveLock          = 0x00000002
	processQueryLimitedInformation = 0x1000
	stillActive                    = 259
)

var (
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx         = kernel32.NewProc("LockFileEx")
	procUnlockFileEx       = kernel32.NewProc("UnlockFileEx")
	procOpenProcess        = kernel32.NewProc("OpenProcess")
	procGetExitCodeProcess = kernel32.NewProc("GetExitCodeProcess")
)

func lockFile(f *os.File) error {
	var ol syscall.Overlapped
	r1, _, err := procLockFileEx.Call(
		f.Fd(),
		lockfileExclusiveLock,
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ol)),
	)
	if r1 == 0 {
		return err
	}
	return nil
}

func unlockFile(f *os.File) {
	var ol syscall.Overlapped
	_, _, _ = procUnlockFileEx.Call(
		f.Fd(),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ol)),
	)
}

func isPIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, _, err := procOpenProcess.Call(
		processQueryLimitedInformation,
		0,
		uintptr(uint32(pid)),
	)
	if h == 0 {
		return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
	}
	defer func() {
		_ = syscall.CloseHandle(syscall.Handle(h))
	}()

	var exitCode uint32
	r1, _, _ := procGetExitCodeProcess.Call(
		h,
		uintptr(unsafe.Pointer(&exitCode)),
	)
	if r1 == 0 {
		return false
	}
	return exitCode == stillActive
}

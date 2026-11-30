// SPDX-License-Identifier: MIT

//go:build windows

package lease

import (
	"context"
	"errors"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32       = syscall.NewLazyDLL("kernel32.dll")
	lockFileExProc = kernel32.NewProc("LockFileEx")
	unlockFileProc = kernel32.NewProc("UnlockFileEx")
)

const (
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002
	errorLockViolation      = syscall.Errno(33)
)

func lockFile(ctx context.Context, file *os.File) (func() error, error) {
	var overlapped syscall.Overlapped
	ticker := time.NewTicker(lockPollInterval)
	defer ticker.Stop()
	for {
		result, _, callErr := lockFileExProc.Call(
			file.Fd(),
			lockfileExclusiveLock|lockfileFailImmediately,
			0,
			1,
			0,
			uintptr(unsafe.Pointer(&overlapped)),
		)
		runtime.KeepAlive(&overlapped)
		if result != 0 {
			return func() error {
				unlocked, _, unlockErr := unlockFileProc.Call(file.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&overlapped)))
				runtime.KeepAlive(&overlapped)
				if unlocked == 0 {
					if unlockErr != nil && !errors.Is(unlockErr, syscall.Errno(0)) {
						return unlockErr
					}
					return syscall.EINVAL
				}
				return nil
			}, nil
		}
		if !errors.Is(callErr, errorLockViolation) && !errors.Is(callErr, syscall.Errno(0)) {
			return nil, callErr
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// Windows FlushFileBuffers on the data file plus same-directory atomic rename
// protects process-crash recovery. The standard library does not expose a
// portable directory fsync contract on Windows.
func syncDirectory(string) error { return nil }

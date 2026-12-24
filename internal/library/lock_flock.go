//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package library

import (
	"errors"
	"os"
	"syscall"
)

func lockCacheFile(f *os.File) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return ErrCacheLocked
		}
		return err
	}
	return nil
}

func unlockCacheFile(f *os.File) {
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly)

package library

import "os"

// Locking is unavailable on this platform; one writer per cache is still
// expected by convention and the SQLite transaction keeps generations atomic.
func lockCacheFile(*os.File) error { return nil }

func unlockCacheFile(*os.File) {}

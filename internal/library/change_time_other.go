//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris)

package library

import (
	"os"
	"time"
)

// fileChangeTime is unavailable on this platform; OpenSource verifies the
// content digest instead.
func fileChangeTime(os.FileInfo) (time.Time, bool) {
	return time.Time{}, false
}

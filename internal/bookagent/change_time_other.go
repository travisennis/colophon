//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris)

package bookagent

import (
	"os"
	"time"
)

// fileChangeTime is unavailable on this platform, so Read verifies the
// contents with a second read instead.
func fileChangeTime(os.FileInfo) (time.Time, bool) {
	return time.Time{}, false
}

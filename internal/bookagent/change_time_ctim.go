//go:build linux || dragonfly || openbsd || solaris

package bookagent

import (
	"os"
	"syscall"
	"time"
)

// fileChangeTime returns the inode change time when the platform exposes it.
func fileChangeTime(info os.FileInfo) (time.Time, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(st.Ctim.Unix()), true
}

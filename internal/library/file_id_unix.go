//go:build unix

package library

import (
	"os"
	"syscall"
)

// fileIdentity returns the platform's stable file identity (device and inode)
// when available. Callers compare it together with size and timestamps before
// treating a file as unchanged.
func fileIdentity(info os.FileInfo) fileIdentityValue {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileIdentityValue{}
	}
	return fileIdentityValue{
		Device: uint64(st.Dev),
		Inode:  uint64(st.Ino),
		Known:  true,
	}
}

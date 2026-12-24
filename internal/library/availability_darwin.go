//go:build darwin

package library

import (
	"os"
	"syscall"
)

// darwinSFDataLess is Darwin's SF_DATALESS file flag from <sys/stat.h>:
// the file is a dataless object whose contents are stored elsewhere (for
// example, an evicted iCloud Drive placeholder). The standard syscall package
// does not export this constant.
const darwinSFDataLess = 0x40000000

// isPlaceholder reports whether the file is known to lack local contents.
//
// On macOS a placeholder carries the SF_DATALESS flag. When that flag is not
// present, a regular file with a nonzero logical size and zero allocated
// blocks is treated as an evicted or sparse placeholder. This fallback is
// conservative: it avoids classifying empty files and directories, and leaves
// any ambiguous case to the caller's normal open path. It performs no I/O and
// never hydrates a cloud file.
func isPlaceholder(info os.FileInfo) bool {
	if info == nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	if st.Flags&darwinSFDataLess != 0 {
		return true
	}
	return info.Mode().IsRegular() && st.Size > 0 && st.Blocks == 0
}

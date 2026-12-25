package library

import (
	"os"
	"syscall"
	"time"
)

// Birth time is available from the existing stat, including for iCloud
// placeholders. Ctime tracks inode changes and is not a creation date.
func fileBirthTime(info os.FileInfo) time.Time {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Birthtimespec.Sec > 0 {
		return time.Unix(st.Birthtimespec.Unix()).UTC()
	}
	return time.Time{}
}

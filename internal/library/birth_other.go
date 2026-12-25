//go:build !darwin

package library

import (
	"os"
	"time"
)

// Like book-agent, fall back to mtime where stat omits birth time.
func fileBirthTime(os.FileInfo) time.Time { return time.Time{} }

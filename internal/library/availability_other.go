//go:build !darwin

package library

import "os"

// isPlaceholder is only detectable on macOS. Other platforms report false and
// leave cloud or network hydration behavior to the filesystem. No files are
// opened or inspected here.
func isPlaceholder(os.FileInfo) bool {
	return false
}

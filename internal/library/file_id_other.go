//go:build !unix

package library

import "os"

// fileIdentity is unavailable on this platform. Source fingerprints then
// depend on name, size, timestamps and the content digest.
func fileIdentity(os.FileInfo) fileIdentityValue {
	return fileIdentityValue{}
}

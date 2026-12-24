//go:build !unix

package library

import "os"

func openNoFollow(root *os.Root, name string) (*os.File, error) {
	return root.Open(name)
}

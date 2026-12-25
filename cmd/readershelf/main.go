// Command readershelf prepares a disposable compatibility shelf for developers.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/travisennis/colophon/internal/readershelf"
)

func main() {
	add := flag.Bool("add", false, "publish Beacon 33 for the refresh check")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: readershelf [-add] DIRECTORY")
		os.Exit(2)
	}
	if err := readershelf.Write(flag.Arg(0), *add); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

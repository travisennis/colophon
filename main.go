package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/travisennis/colophon/internal/httpserver"
	"github.com/travisennis/colophon/internal/library"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "colophon:", err)
		os.Exit(1)
	}
}

func countBooks(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || !strings.EqualFold(filepath.Ext(e.Name()), ".epub") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return 0, err
		}
		if info.Mode().IsRegular() {
			count++
		}
	}
	return count, nil
}

func run(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("colophon", flag.ContinueOnError)
	flags.SetOutput(out)
	addr := flags.String("listen", "127.0.0.1:8766", "HTTP listen address")
	check := flags.Bool("check", false, "count top-level EPUB candidates and exit")
	flags.Usage = func() { fmt.Fprintln(out, "Usage: colophon [flags] DIRECTORY"); flags.PrintDefaults() }
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return errors.New("expected one library directory (see -help)")
	}
	dir := flags.Arg(0)
	if *check {
		n, err := countBooks(dir)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%d EPUB candidates\n", n)
		return nil
	}

	lib, err := library.Open(dir)
	if err != nil {
		return err
	}
	defer lib.Close()
	for _, warning := range lib.Warnings() {
		fmt.Fprintf(out, "warning: %s: %s\n", warning.Name, warning.Message)
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           httpserver.New(lib),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	fmt.Fprintf(out, "Catalog: http://%s/opds\n", ln.Addr())
	fmt.Fprintf(out, "Health check: http://%s/healthz\n", ln.Addr())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}

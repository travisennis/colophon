package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/travisennis/colophon/internal/httpserver"
	"github.com/travisennis/colophon/internal/library"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "colophon:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("colophon", flag.ContinueOnError)
	flags.SetOutput(out)
	addr := flags.String("listen", "127.0.0.1:8766", "HTTP listen address")
	cacheDir := flags.String("cache-dir", "", "base directory for private per-root caches (default: OS user cache)")
	check := flags.Bool("check", false, "inspect EPUB metadata and report diagnostics")
	jsonOut := flags.Bool("json", false, "emit -check diagnostics as JSON")
	resetCache := flags.Bool("reset-cache", false, "remove this library's private cache and exit")
	flags.Usage = func() { fmt.Fprintln(out, "Usage: colophon [flags] DIRECTORY"); flags.PrintDefaults() }
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return errors.New("expected one library directory (see -help)")
	}
	dir := flags.Arg(0)
	if *jsonOut && !*check {
		return errors.New("-json requires -check")
	}
	if *resetCache && *check {
		return errors.New("-reset-cache cannot be combined with -check")
	}
	if *resetCache {
		if err := library.ResetCache(dir, *cacheDir); err != nil {
			return err
		}
		fmt.Fprintln(out, "Cache reset.")
		return nil
	}
	if *check {
		report, err := library.Check(dir)
		if err != nil {
			return err
		}
		if *jsonOut {
			enc := json.NewEncoder(out)
			enc.SetEscapeHTML(false)
			enc.SetIndent("", "  ")
			return enc.Encode(report)
		}
		writeCheckText(out, report)
		return nil
	}

	lib, err := library.Open(dir, library.WithCacheDir(*cacheDir))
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

func writeCheckText(out io.Writer, report library.CheckReport) {
	for _, file := range report.Files {
		switch file.Status {
		case library.StatusError:
			fmt.Fprintf(out, "%s: error: %s\n", file.Name, file.Error)
		case library.StatusWarning:
			for _, warning := range file.Warnings {
				fmt.Fprintf(out, "%s: warning: %s\n", file.Name, warning)
			}
		}
	}
	totals := report.Totals
	fmt.Fprintf(out, "Checked %s: %s, %s, %s\n",
		plural(totals.Files, "EPUB file", "EPUB files"),
		plural(totals.Books, "book", "books"),
		plural(totals.Warnings, "warning", "warnings"),
		plural(totals.Errors, "error", "errors"))
}

func plural(n int, singular, plural string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %s", n, plural)
}

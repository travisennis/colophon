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

	"github.com/travisennis/colophon/internal/config"
	"github.com/travisennis/colophon/internal/httpserver"
	"github.com/travisennis/colophon/internal/library"
)

var (
	version = "dev"
	commit  = "unknown"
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
	showVersion := flags.Bool("version", false, "print version and commit and exit")
	configFile := flags.String("config", "", "optional JSON configuration file (empty disables; default: ~/.config/colophon/colophon.json or $XDG_CONFIG_HOME/colophon/colophon.json when present)")
	addr := flags.String("listen", "127.0.0.1:8766", "HTTP listen address")
	cacheDir := flags.String("cache-dir", "", "base directory for private per-root caches (default: OS user cache)")
	interval := flags.Duration("rescan-interval", time.Minute, "time between library scans")
	verify := flags.Bool("verify", false, "re-read all local EPUBs during the first scan")
	check := flags.Bool("check", false, "inspect EPUB metadata and report diagnostics")
	jsonOut := flags.Bool("json", false, "emit -check diagnostics as JSON")
	resetCache := flags.Bool("reset-cache", false, "remove this library's private cache and exit")
	flags.Usage = func() { _, _ = fmt.Fprintln(out, "Usage: colophon [flags] DIRECTORY"); flags.PrintDefaults() }
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		_, _ = fmt.Fprintf(out, "colophon %s (%s)\n", version, commit)
		return nil
	}
	if flags.NArg() != 1 {
		return errors.New("expected one library directory (see -help)")
	}
	dir := flags.Arg(0)
	explicit := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	explicitConfig := explicit["config"]
	configPath := *configFile
	if !explicitConfig {
		configPath = config.DefaultPath()
	}
	cfg, err := config.Load(configPath)
	if !explicitConfig && config.IsNotExist(err) {
		// The default configuration file is optional, but keep its path
		// configured so the poller observes later creation.
		err = nil
	}
	if err != nil {
		return err
	}
	if !explicit["listen"] && cfg.Listen != "" {
		*addr = cfg.Listen
	}
	if !explicit["cache-dir"] && cfg.CacheDir != "" {
		*cacheDir = cfg.CacheDir
	}
	if !explicit["rescan-interval"] && cfg.RescanInterval != 0 {
		*interval = cfg.RescanInterval
	}
	if *interval <= 0 {
		return errors.New("-rescan-interval must be positive")
	}
	if *verify && (*check || *resetCache) {
		return errors.New("-verify is for server startup only")
	}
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
		_, _ = fmt.Fprintln(out, "Cache reset.")
		return nil
	}
	if *check {
		if err := library.CheckReading(cfg.Reading); err != nil {
			return err
		}
		report, err := library.CheckWithCSV(dir, cfg.LibraryCSV)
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

	live := library.NewLive()
	if *verify {
		live.Verify()
	}
	prepared, err := library.Prepare(dir, library.WithCacheDir(*cacheDir), library.WithConfigFile(configPath))
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		_ = prepared.Close()
		return err
	}
	srv := &http.Server{
		Handler:           httpserver.NewLive(live),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	_, _ = fmt.Fprintf(out, "Catalog: http://%s/opds\n", ln.Addr())
	_, _ = fmt.Fprintf(out, "Library: http://%s/\n", ln.Addr())
	_, _ = fmt.Fprintf(out, "Health check: http://%s/healthz\n", ln.Addr())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	indexCtx, stop := context.WithCancel(context.Background())
	defer stop()
	indexed := make(chan error, 1)
	go func() {
		indexed <- live.RunPrepared(indexCtx, prepared, *interval, out)
	}()
	recheck := make(chan os.Signal, 1)
	signal.Notify(recheck, syscall.SIGHUP)
	defer signal.Stop(recheck)
	var cause error
running:
	for {
		select {
		case <-recheck:
			live.Verify()
		case cause = <-done:
			break running
		case cause = <-indexed:
			indexed = nil
			break running
		case <-ctx.Done():
			break running
		}
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		_ = srv.Close()
		cause = errors.Join(cause, err)
	}
	stop()
	if indexed != nil {
		select {
		case err := <-indexed:
			cause = errors.Join(cause, err)
		case <-shutdown.Done():
			cause = errors.Join(cause, shutdown.Err())
		}
	}
	return cause
}

func writeCheckText(out io.Writer, report library.CheckReport) {
	for _, file := range report.Files {
		switch file.Status {
		case library.StatusError:
			_, _ = fmt.Fprintf(out, "%s: error: %s\n", file.Name, file.Error)
		case library.StatusUnavailable:
			_, _ = fmt.Fprintf(out, "%s: unavailable: %s\n", file.Name, file.Warnings[0])
		case library.StatusWarning:
			for _, warning := range file.Warnings {
				_, _ = fmt.Fprintf(out, "%s: warning: %s\n", file.Name, warning)
			}
		}
	}
	if c := report.Classifications; c != nil {
		_, _ = fmt.Fprintf(out, "Classifications: %d matched, %d unmatched rows, %d books with conflicts\n", c.Matched, c.Unmatched, c.Conflicts)
	}
	totals := report.Totals
	if totals.Unavailable > 0 {
		_, _ = fmt.Fprintf(out, "%d unavailable\n", totals.Unavailable)
	}
	_, _ = fmt.Fprintf(out, "Checked %s: %s, %s, %s\n",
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

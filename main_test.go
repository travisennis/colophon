package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/httpserver"
	"github.com/travisennis/colophon/internal/library"
)

func TestCheck(t *testing.T) {
	isolateConfig(t)
	dir := t.TempDir()
	for _, name := range []string{"a.EPUB", "b.epub", ".hidden.epub", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "folder.epub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("b.epub", filepath.Join(dir, "link.epub")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"-check", dir}, &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"a.EPUB: error:",
		"b.epub: error:",
		"Checked 2 EPUB files: 0 books, 0 warnings, 2 errors",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("output missing %q:\n%s", want, got)
		}
	}
	for _, absent := range []string{"link.epub", ".hidden.epub", "notes.txt", "folder.epub", dir} {
		if strings.Contains(got, absent) {
			t.Fatalf("output unexpectedly contains %q:\n%s", absent, got)
		}
	}
	for _, args := range [][]string{nil, {dir, dir}, {filepath.Join(dir, "absent")}, {filepath.Join(dir, "a.EPUB")}, {"-json", dir}} {
		if run(context.Background(), args, &out) == nil {
			t.Fatal(args)
		}
	}
}

func TestCheckDiagnosticsTextAndJSON(t *testing.T) {
	isolateConfig(t)
	dir := t.TempDir()
	good, err := epubtest.Build(epubtest.Book{Title: "Good Book"})
	if err != nil {
		t.Fatal(err)
	}
	warning, err := epubtest.Build(epubtest.Book{Creators: []string{"Anon"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "good.epub"), good, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "warning.epub"), warning, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.epub"), []byte("not an epub"), 0600); err != nil {
		t.Fatal(err)
	}

	var textOut bytes.Buffer
	if err := run(context.Background(), []string{"-check", dir}, &textOut); err != nil {
		t.Fatal(err)
	}
	text := textOut.String()
	for _, want := range []string{
		"broken.epub: error:",
		"warning.epub: warning: missing title; using filename",
		"Checked 3 EPUB files: 2 books, 1 warning, 1 error",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("text output missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "good.epub:") {
		t.Fatalf("healthy file printed as a problem:\n%s", text)
	}
	if strings.Contains(text, dir) {
		t.Fatalf("text output leaks absolute path:\n%s", text)
	}

	var jsonOut bytes.Buffer
	if err := run(context.Background(), []string{"-check", "-json", dir}, &jsonOut); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(jsonOut.String(), dir) {
		t.Fatalf("JSON output leaks absolute path:\n%s", jsonOut.String())
	}
	var wire struct {
		Totals map[string]int `json:"totals"`
	}
	if err := json.Unmarshal(jsonOut.Bytes(), &wire); err != nil || wire.Totals["errors"] != 1 {
		t.Fatalf("unexpected JSON totals: %s", jsonOut.String())
	}
	var report library.CheckReport
	if err := json.Unmarshal(jsonOut.Bytes(), &report); err != nil {
		t.Fatalf("parse JSON: %v\n%s", err, jsonOut.String())
	}
	if report.Totals != (library.CheckTotals{Files: 3, Books: 2, Warnings: 1, Errors: 1}) {
		t.Fatalf("totals = %+v", report.Totals)
	}
	if len(report.Files) != 3 {
		t.Fatalf("files = %+v", report.Files)
	}
	statuses := make(map[string]library.Diagnostic, len(report.Files))
	for _, file := range report.Files {
		statuses[file.Name] = file
	}
	if d := statuses["broken.epub"]; d.Status != library.StatusError || !d.Fatal || d.Error == "" {
		t.Fatalf("broken = %+v", d)
	}
	if d := statuses["warning.epub"]; d.Status != library.StatusWarning || d.Fatal || d.Error != "" || len(d.Warnings) != 1 {
		t.Fatalf("warning = %+v", d)
	}
	if d := statuses["good.epub"]; d.Status != library.StatusOK || d.Fatal || d.Error != "" || len(d.Warnings) != 0 {
		t.Fatalf("good = %+v", d)
	}
}

func TestCheckUnavailableTotalsTextAndJSON(t *testing.T) {
	isolateConfig(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "offline.epub"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(filepath.Join(dir, "offline.epub"), 1<<20); err != nil {
		t.Fatal(err)
	}
	report, err := library.Check(dir)
	if err != nil {
		t.Fatal(err)
	}
	if report.Totals.Unavailable == 0 {
		t.Skip("filesystem does not report this sparse file as unavailable")
	}
	if report.Totals.Warnings != report.Totals.Unavailable {
		t.Fatalf("totals = %+v", report.Totals)
	}

	var textOut bytes.Buffer
	if err := run(context.Background(), []string{"-check", dir}, &textOut); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"offline.epub: unavailable:",
		"1 unavailable",
		"Checked 1 EPUB file: 0 books, 1 warning, 0 errors",
	} {
		if !strings.Contains(textOut.String(), want) {
			t.Fatalf("text output missing %q:\n%s", want, textOut.String())
		}
	}

	var jsonOut bytes.Buffer
	if err := run(context.Background(), []string{"-check", "-json", dir}, &jsonOut); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(jsonOut.String(), dir) {
		t.Fatalf("JSON output leaks absolute path:\n%s", jsonOut.String())
	}
	var wire library.CheckReport
	if err := json.Unmarshal(jsonOut.Bytes(), &wire); err != nil {
		t.Fatalf("parse JSON: %v\n%s", err, jsonOut.String())
	}
	if wire.Totals.Warnings != report.Totals.Warnings || wire.Totals.Unavailable != 1 || len(wire.Files) != 1 || len(wire.Files[0].Warnings) != 1 {
		t.Fatalf("JSON report = %+v", wire)
	}
}

func TestResetCacheFlagUsesExplicitScope(t *testing.T) {
	isolateConfig(t)
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	data, err := epubtest.Build(epubtest.Book{Title: "Reset Me"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "book.epub"), data, 0600); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Open(dir, library.WithCacheDir(cacheBase))
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.Close(); err != nil {
		t.Fatal(err)
	}
	cacheDir, err := library.CacheDir(dir, cacheBase)
	if err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(cacheDir, "catalog.sqlite")
	if _, err := os.Stat(database); err != nil {
		t.Fatalf("cache database not created: %v", err)
	}
	keep := filepath.Join(cacheBase, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := run(context.Background(), []string{"-reset-cache", "-cache-dir", cacheBase, dir}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Cache reset.") {
		t.Fatalf("reset output = %q", out.String())
	}
	if _, err := os.Stat(database); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cache database still exists after reset: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("-reset-cache removed cache base contents: %v", err)
	}

	rebuilt, err := library.Open(dir, library.WithCacheDir(cacheBase))
	if err != nil {
		t.Fatal(err)
	}
	if opens := rebuilt.SourceOpens(); opens != 1 {
		t.Fatalf("rebuild after CLI reset opens = %d, want 1", opens)
	}
	if err := rebuilt.Close(); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"-reset-cache", "-check", dir},
		{"-reset-cache", "-cache-dir", filepath.Join(dir, "inside"), dir},
		{"-reset-cache", filepath.Join(dir, "missing")},
	} {
		if err := run(context.Background(), args, &out); err == nil {
			t.Errorf("run(%v) succeeded, want error", args)
		}
	}
	inside := filepath.Join(dir, "inside")
	if _, err := os.Stat(inside); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected cache inside library was created: %v", err)
	}
}

func TestRoutes(t *testing.T) {
	lib, err := library.Open(t.TempDir(), library.WithCacheDir(filepath.Join(t.TempDir(), "cache")))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lib.Close() }()
	handler := httpserver.New(lib)
	for path, want := range map[string]int{"/healthz": 200, "/": 200, "/api/books": 200, "/book.epub": 404, "/opds": 200, "/opds/books": 200} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Errorf("%s: got %d, want %d", path, w.Code, want)
		}
	}
}

func TestRunPrintsWarningsAndServesCatalog(t *testing.T) {
	isolateConfig(t)
	dir := t.TempDir()
	data, err := epubtest.Build(epubtest.Book{Title: "Good Book"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "good.epub"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.epub"), []byte("not an epub"), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	out := &safeBuffer{}
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"-listen", "127.0.0.1:0", "-cache-dir", cacheBase, dir}, out) }()

	catalogURL := waitForLine(t, out, "Catalog: ", 5*time.Second)
	waitForLine(t, out, "warning: broken.epub:", 5*time.Second)
	if warning := out.String(); !strings.Contains(warning, "warning: broken.epub:") {
		t.Fatalf("missing broken sibling warning: %q", warning)
	} else if strings.Contains(warning, dir) {
		t.Fatalf("output leaks absolute path: %q", warning)
	}

	resp, err := http.Get(catalogURL)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("All Books")) {
		t.Fatalf("catalog status = %d, body = %s", resp.StatusCode, body)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not stop after cancellation")
	}
}

// isolateConfig points HOME (~/.config) at an empty temporary directory so a
// real user configuration file cannot affect a test.
func isolateConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", "")
}

type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func waitForLine(t *testing.T, out *safeBuffer, prefix string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		for _, line := range strings.Split(out.String(), "\n") {
			if strings.HasPrefix(line, prefix) {
				return strings.TrimSpace(strings.TrimPrefix(line, prefix))
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q; output: %q", prefix, out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDefaultConfigNonDirectoryParentIsOptional(t *testing.T) {
	home, books := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	if err := os.MkdirAll(filepath.Join(home, ".config"), 0700); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(home, ".config", "colophon")
	if err := os.WriteFile(parent, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(t.Context(), []string{"-check", "-json", books}, &out); err != nil {
		t.Fatalf("implicit default config under a non-directory parent failed: %v", err)
	}
	explicit := filepath.Join(parent, "colophon.json")
	err := run(t.Context(), []string{"-config", explicit, "-check", books}, io.Discard)
	if err == nil {
		t.Fatal("explicit config under a non-directory parent was accepted")
	}
	for _, leak := range []string{home, parent, explicit} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("explicit config error leaked path %q: %v", leak, err)
		}
	}
}

func TestConfigCheckAndFlagPrecedence(t *testing.T) {
	state, books := t.TempDir(), t.TempDir()
	config := filepath.Join(state, "settings.json")
	write := func(name, body string) {
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(config, `{"libraryCSV":"data.csv","listen":"invalid","cacheDir":"not-used","rescanInterval":"1h"}`)
	csv := filepath.Join(state, "data.csv")
	write(csv, "filename,kind,genre,form,word_count,length_class,pages_est,pages_print,first_publish_year,series,series_index,ol_work_key,source\nother.epub,fiction,,,,,,,,,,,\n")
	var report bytes.Buffer
	if err := run(t.Context(), []string{"-config", config, "-check", "-json", books}, &report); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report.String(), `"unmatched": 1`) || strings.Contains(report.String(), "other.epub") {
		t.Fatalf("report %s", report.String())
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := &safeBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"-config", config, "-listen", "127.0.0.1:0", "-cache-dir", filepath.Join(state, "actual"), books}, out)
	}()
	waitForLine(t, out, "scan complete: ", 5*time.Second)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(state, "not-used")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ignored cache override %v", err)
	}
	write(csv, "filename,kind\ntruncated")
	if err := run(t.Context(), []string{"-config", config, "-check", books}, io.Discard); err == nil {
		t.Fatal("accepted incomplete CSV")
	}
	write(config, `{"libraryCsv":"data.csv"}`)
	if err := run(t.Context(), []string{"-config", config, "-check", books}, io.Discard); err == nil {
		t.Fatal("accepted unknown setting")
	}
}

func TestDefaultConfigLookup(t *testing.T) {
	home, books := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	configDir := filepath.Join(home, ".config", "colophon")
	if err := os.MkdirAll(configDir, 0700); err != nil {
		t.Fatal(err)
	}
	book, err := epubtest.Build(epubtest.Book{Title: "Default Config"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(books, "a.epub"), book, 0600); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const csvHeader = "filename,kind,genre,form,word_count,length_class,pages_est,pages_print,first_publish_year,series,series_index,ol_work_key,source\n"
	write(filepath.Join(configDir, "data.csv"), csvHeader+"a.epub,fiction,,,,,,,,,,,\n")

	// An existing config directory without the default file leaves the
	// EPUB-only behavior unchanged.
	var out bytes.Buffer
	if err := run(t.Context(), []string{"-check", "-json", books}, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "classifications") {
		t.Fatalf("unexpected classifications without default config: %s", out.String())
	}

	write(filepath.Join(configDir, "colophon.json"), `{"libraryCSV":"data.csv","listen":"127.0.0.1:0","cacheDir":"cache","rescanInterval":"1h"}`)
	out.Reset()
	if err := run(t.Context(), []string{"-check", "-json", books}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"matched": 1`) {
		t.Fatalf("default config not applied: %s", out.String())
	}

	// An explicit -config replaces the default file.
	explicit := filepath.Join(home, "explicit.json")
	write(explicit, `{}`)
	out.Reset()
	if err := run(t.Context(), []string{"-config", explicit, "-check", "-json", books}, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "classifications") {
		t.Fatalf("explicit config did not replace default: %s", out.String())
	}
	if err := run(t.Context(), []string{"-config", filepath.Join(home, "missing.json"), "-check", books}, io.Discard); err == nil {
		t.Fatal("accepted missing explicit config")
	}

	// Server settings from the default file apply when flags are omitted.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	serverOut := &safeBuffer{}
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{books}, serverOut) }()
	catalogURL := waitForLine(t, serverOut, "Catalog: ", 5*time.Second)
	waitForLine(t, serverOut, "scan complete: ", 5*time.Second)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if strings.HasSuffix(catalogURL, ":8766/opds") {
		t.Fatalf("default listen address used instead of default config: %s", catalogURL)
	}
	if _, err := os.Stat(filepath.Join(configDir, "cache")); err != nil {
		t.Fatalf("default config cacheDir not applied: %v", err)
	}

	// A malformed default file stops startup.
	write(filepath.Join(configDir, "colophon.json"), "{")
	if err := run(t.Context(), []string{"-check", books}, io.Discard); err == nil {
		t.Fatal("accepted malformed default config")
	}
}

func TestExplicitEmptyConfigDisablesDefault(t *testing.T) {
	home, books := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	configDir := filepath.Join(home, ".config", "colophon")
	if err := os.MkdirAll(configDir, 0700); err != nil {
		t.Fatal(err)
	}
	book, err := epubtest.Build(epubtest.Book{Title: "Configured Book"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(books, "a.epub"), book, 0600); err != nil {
		t.Fatal(err)
	}
	const csvHeader = "filename,kind,genre,form,word_count,length_class,pages_est,pages_print,first_publish_year,series,series_index,ol_work_key,source\n"
	if err := os.WriteFile(filepath.Join(configDir, "data.csv"), []byte(csvHeader+"a.epub,fiction,,,,,,,,,,,\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "colophon.json"), []byte(`{"libraryCSV":"data.csv"}`), 0600); err != nil {
		t.Fatal(err)
	}

	check := func(args ...string) string {
		t.Helper()
		all := append(append([]string{}, args...), "-check", "-json", books)
		var out bytes.Buffer
		if err := run(t.Context(), all, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := check(); !strings.Contains(got, `"matched": 1`) {
		t.Fatalf("default config was not loaded when -config was omitted: %s", got)
	}
	for _, args := range [][]string{{"-config", ""}, {"-config="}} {
		if got := check(args...); strings.Contains(got, "classifications") {
			t.Fatalf("explicit empty config %v loaded the default config: %s", args, got)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := &safeBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"-config", "", "-listen", "127.0.0.1:0", "-cache-dir", filepath.Join(t.TempDir(), "cache"), books}, out)
	}()
	catalogURL := waitForLine(t, out, "Catalog: ", 5*time.Second)
	waitForLine(t, out, "scan complete: ", 5*time.Second)
	resp, err := http.Get(catalogURL + "/genres")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("/opds/genres with explicit empty config = %d, want 404", resp.StatusCode)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestStartupFailuresPrintNoURLsAndHidePaths(t *testing.T) {
	t.Run("malformed config file", func(t *testing.T) {
		isolateConfig(t)
		books, state := t.TempDir(), t.TempDir()
		cfg := filepath.Join(state, "colophon.json")
		if err := os.WriteFile(cfg, []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err := run(t.Context(), []string{"-config", cfg, "-listen", "127.0.0.1:0", "-cache-dir", filepath.Join(t.TempDir(), "cache"), books}, &out)
		if err == nil {
			t.Fatal("run succeeded with a malformed config")
		}
		if out.Len() != 0 {
			t.Fatalf("startup failure printed output: %q", out.String())
		}
		for _, leak := range []string{state, cfg} {
			if strings.Contains(err.Error(), leak) {
				t.Fatalf("startup error leaked config path %q: %v", leak, err)
			}
		}
	})
	t.Run("missing library root", func(t *testing.T) {
		isolateConfig(t)
		parent := t.TempDir()
		missing := filepath.Join(parent, "missing-library")
		var out bytes.Buffer
		err := run(t.Context(), []string{"-listen", "127.0.0.1:0", "-cache-dir", filepath.Join(t.TempDir(), "cache"), missing}, &out)
		if err == nil {
			t.Fatal("run succeeded with a missing library root")
		}
		if out.Len() != 0 {
			t.Fatalf("startup failure printed output: %q", out.String())
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("missing root error = %v, want os.ErrNotExist", err)
		}
		for _, leak := range []string{parent, missing} {
			if strings.Contains(err.Error(), leak) {
				t.Fatalf("startup error leaked library path %q: %v", leak, err)
			}
		}

		var checkOut bytes.Buffer
		checkErr := run(t.Context(), []string{"-check", missing}, &checkOut)
		if checkErr == nil {
			t.Fatal("-check succeeded with a missing library root")
		}
		if strings.Contains(checkErr.Error(), parent) {
			t.Fatalf("-check error leaked library path %q: %v", parent, checkErr)
		}
	})

	t.Run("invalid cache path", func(t *testing.T) {
		isolateConfig(t)
		books := t.TempDir()
		cacheParent := t.TempDir()
		cacheFile := filepath.Join(cacheParent, "not-a-directory")
		if err := os.WriteFile(cacheFile, []byte("not a directory"), 0600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err := run(t.Context(), []string{"-listen", "127.0.0.1:0", "-cache-dir", cacheFile, books}, &out)
		if err == nil {
			t.Fatal("run succeeded with a cache path that is a file")
		}
		if out.Len() != 0 {
			t.Fatalf("startup failure printed output: %q", out.String())
		}
		if err.Error() != "cache base is not a directory" {
			t.Fatalf("cache error = %v", err)
		}
		for _, leak := range []string{books, cacheParent, cacheFile} {
			if strings.Contains(err.Error(), leak) {
				t.Fatalf("startup error leaked path %q: %v", leak, err)
			}
		}
	})

	t.Run("cache inside library", func(t *testing.T) {
		isolateConfig(t)
		books := t.TempDir()
		nested := filepath.Join(books, "cache")
		var out bytes.Buffer
		err := run(t.Context(), []string{"-listen", "127.0.0.1:0", "-cache-dir", nested, books}, &out)
		if !errors.Is(err, library.ErrCacheInsideLibrary) {
			t.Fatalf("nested cache error = %v, want ErrCacheInsideLibrary", err)
		}
		if out.Len() != 0 {
			t.Fatalf("startup failure printed output: %q", out.String())
		}
		if strings.Contains(err.Error(), books) {
			t.Fatalf("startup error leaked library path %q: %v", books, err)
		}
		if _, statErr := os.Stat(nested); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("rejected cache path was created: %v", statErr)
		}
	})

	t.Run("listen failure after preparation", func(t *testing.T) {
		isolateConfig(t)
		books := t.TempDir()
		cacheBase := filepath.Join(t.TempDir(), "cache")
		var out bytes.Buffer
		err := run(t.Context(), []string{"-listen", "invalid", "-cache-dir", cacheBase, books}, &out)
		if err == nil {
			t.Fatal("run succeeded with an invalid listen address")
		}
		if out.Len() != 0 {
			t.Fatalf("startup failure printed output: %q", out.String())
		}
		lib, openErr := library.Open(books, library.WithCacheDir(cacheBase))
		if openErr != nil {
			t.Fatalf("prepared cache remained locked after listen failure: %v", openErr)
		}
		if err := lib.Close(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestDefaultConfigCreatedWhileRunning(t *testing.T) {
	home, books, cache := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	configDir := filepath.Join(home, ".config", "colophon")
	if err := os.MkdirAll(filepath.Dir(configDir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configDir, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	book, err := epubtest.Build(epubtest.Book{Title: "Live Default Config"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(books, "a.epub"), book, 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := &safeBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"-listen", "127.0.0.1:0", "-cache-dir", cache, "-rescan-interval", "50ms", books}, out)
	}()
	catalogURL := waitForLine(t, out, "Catalog: ", 5*time.Second)
	waitForLine(t, out, "scan complete: ", 5*time.Second)
	client := &http.Client{Timeout: 2 * time.Second}
	status := func() (int, string) {
		t.Helper()
		resp, err := client.Get(catalogURL + "/genres")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(body)
	}
	if code, _ := status(); code != http.StatusNotFound {
		t.Fatalf("/opds/genres without config = %d, want 404", code)
	}
	// Let several polls observe the absent default path without logging errors.
	time.Sleep(200 * time.Millisecond)
	if logs := out.String(); strings.Contains(logs, "deferred") || strings.Contains(logs, "invalid") {
		t.Fatalf("absent default config produced errors: %q", logs)
	}

	if err := os.Remove(configDir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(configDir, 0700); err != nil {
		t.Fatal(err)
	}
	writeAtomic := func(name, body string) {
		t.Helper()
		tmp := name + ".tmp"
		if err := os.WriteFile(tmp, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, name); err != nil {
			t.Fatal(err)
		}
	}
	const csvHeader = "filename,kind,genre,form,word_count,length_class,pages_est,pages_print,first_publish_year,series,series_index,ol_work_key,source\n"
	writeAtomic(filepath.Join(configDir, "data.csv"), csvHeader+"a.epub,fiction,fantasy,,,,,,,,,,\n")
	configFile := filepath.Join(configDir, "colophon.json")
	writeAtomic(configFile, "{")
	waitForLine(t, out, "classifications deferred: invalid configuration", 5*time.Second)
	if code, _ := status(); code != http.StatusNotFound {
		t.Fatalf("/opds/genres with invalid config = %d, want 404", code)
	}

	writeAtomic(configFile, `{"libraryCSV":"data.csv"}`)
	deadline := time.Now().Add(5 * time.Second)
	for {
		code, body := status()
		if code == http.StatusOK {
			if !strings.Contains(body, "fantasy") {
				t.Fatalf("/opds/genres body = %q, want genre", body)
			}
			break
		}
		if code != http.StatusNotFound {
			t.Fatalf("/opds/genres after config = %d, want 404 or 200", code)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for live default config; output: %q", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestVersionWithoutLibrary(t *testing.T) {
	var out bytes.Buffer
	if err := run(t.Context(), []string{"-version"}, &out); err != nil || out.String() != "colophon "+version+" ("+commit+")\n" {
		t.Fatalf("%q: %v", out.String(), err)
	}
}

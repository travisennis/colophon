package main

import (
	"bytes"
	"context"
	"encoding/json"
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

func TestRoutes(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	handler := httpserver.New(lib)
	for path, want := range map[string]int{"/healthz": 200, "/": 404, "/book.epub": 404, "/opds": 200, "/opds/books": 200} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Errorf("%s: got %d, want %d", path, w.Code, want)
		}
	}
}

func TestRunPrintsWarningsAndServesCatalog(t *testing.T) {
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
	out := &safeBuffer{}
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"-listen", "127.0.0.1:0", dir}, out) }()

	catalogURL := waitForLine(t, out, "Catalog: ", 5*time.Second)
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
	resp.Body.Close()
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

//go:build darwin

package library

import (
	"context"
	"errors"
	"github.com/travisennis/colophon/internal/epub/epubtest"
	"os"
	"path/filepath"
	"testing"
)

func TestPlaceholderNeverOpenedEvenDuringVerification(t *testing.T) {
	dir := t.TempDir()
	data := writeInternalBook(t, dir, "cached.epub", epubtest.Book{Title: "The Book"})
	l, err := Open(dir, WithCacheDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	id := l.List()[0].ID
	for _, name := range []string{"cached.epub", "unknown.epub"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, int64(len(data))); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !isPlaceholder(info) {
			t.Skip("filesystem allocated blocks for sparse test file")
		}
	}
	if err := l.scan(context.Background(), l.cached(), scanMode{background: true, verify: true}); err != nil {
		t.Fatal(err)
	}
	if books := l.List(); len(books) != 1 || !books[0].Stale || books[0].ID != id {
		t.Fatalf("lost cached edition: %+v", books)
	}
	if _, err := l.OpenSource(id); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("open stale source: %v", err)
	}
	if got := l.SourceOpens(); got != 1 {
		t.Fatalf("got %d source opens, expected only the initial local book", got)
	}
	report, err := Check(dir)
	if err != nil || report.Totals.Unavailable != 2 || report.Totals.Warnings != 2 || report.Totals.Errors != 0 {
		t.Fatalf("diagnostics: %+v %v", report, err)
	}
	warnings := 0
	for _, file := range report.Files {
		warnings += len(file.Warnings)
	}
	if warnings != report.Totals.Warnings {
		t.Fatalf("per-file warnings = %d, totals.warnings = %d", warnings, report.Totals.Warnings)
	}
}

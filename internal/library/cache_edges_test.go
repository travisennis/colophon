package library_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/library"
)

func TestHistoricalTimestampSurvivesRestart(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	const stamp = "1601-01-01T12:34:56.012Z"
	writeBook(t, dir, "old.epub", epubtest.Book{Title: "Historical", Dates: []epubtest.DateSpec{{Text: stamp}}})
	for i := 0; i < 2; i++ {
		l, err := library.Open(dir, library.WithCacheDir(cache))
		if err != nil {
			t.Fatal(err)
		}
		p := l.List()[0]
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		if p.PublicationDate == nil || p.PublicationDate.Instant.Year() != 1601 || p.Dates[0].Instant.Year() != 1601 {
			t.Fatalf("startup %d: %+v", i, p.PublicationDate)
		}
	}
}

func TestCachePathConflictPreservesDirectory(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	private, err := library.CacheDir(dir, cache)
	if err != nil {
		t.Fatal(err)
	}
	clash := filepath.Join(private, "catalog.sqlite")
	if err := os.MkdirAll(clash, 0700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(clash, "keep")
	if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := library.Open(dir, library.WithCacheDir(cache))
	if err == nil {
		l.Close()
		t.Error("opened cache over directory")
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatal(err)
	}
}

func TestDuplicateNameReusedAfterRename(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	data := writeBook(t, dir, "a.epub", epubtest.Book{Title: "Book"})
	b := filepath.Join(dir, "b.epub")
	open := func() {
		l, err := library.Open(dir, library.WithCacheDir(cache))
		if err != nil {
			t.Fatal(err)
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(b, data, 0600); err != nil {
		t.Fatal(err)
	}
	open()
	if err := os.Rename(b, filepath.Join(dir, "c.epub")); err != nil {
		t.Fatal(err)
	}
	open()
	if err := os.WriteFile(b, data, 0600); err != nil {
		t.Fatal(err)
	}
	open()
}

func TestCacheBaseWithPunctuation(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache? #1")
	writeBook(t, dir, "test.epub", epubtest.Book{Title: "A"})
	l, err := library.Open(dir, library.WithCacheDir(cache))
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	private, err := library.CacheDir(dir, cache)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(private, "catalog.sqlite")); err != nil || st.Size() == 0 {
		t.Fatalf("expected database under %q", private)
	}
}

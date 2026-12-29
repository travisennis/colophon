package library_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/library"
)

func TestOutOfRangeCatalogClockSurvivesWarmStart(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	stamp := time.Date(2500, 2, 3, 4, 5, 6, 987654321, time.UTC)
	writeBook(t, dir, "future.epub", epubtest.Book{Title: "Future"})
	first, err := library.Open(dir, library.WithCacheDir(cache), library.WithClock(func() time.Time { return stamp }))
	if err != nil {
		t.Fatal(err)
	}
	if !first.CatalogUpdated().Equal(stamp) || !first.List()[0].Updated.Equal(stamp) {
		t.Fatalf("cold timestamps = %v / %v, want %v", first.CatalogUpdated(), first.List()[0].Updated, stamp)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	warm, err := library.Open(dir, library.WithCacheDir(cache), library.WithClock(func() time.Time { return stamp.Add(time.Hour) }))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = warm.Close() }()
	if warm.SourceOpens() != 0 || !warm.CatalogUpdated().Equal(stamp) || !warm.List()[0].Updated.Equal(stamp) {
		t.Fatalf("warm timestamps = %v / %v, opens=%d, want %v", warm.CatalogUpdated(), warm.List()[0].Updated, warm.SourceOpens(), stamp)
	}
}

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
		_ = l.Close()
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

func flipPathCase(path string) string {
	b := []byte(path)
	for i, c := range b {
		switch {
		case c >= 'a' && c <= 'z':
			b[i] = c - 'a' + 'A'
		case c >= 'A' && c <= 'Z':
			b[i] = c - 'A' + 'a'
		}
	}
	return string(b)
}

func caseVariantPath(t *testing.T, path string) string {
	t.Helper()
	variant := flipPathCase(path)
	originalInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	variantInfo, err := os.Stat(variant)
	if err != nil || !os.SameFile(originalInfo, variantInfo) {
		t.Skip("filesystem is case-sensitive")
	}
	if variant == path {
		t.Skip("path has no letters to vary")
	}
	return variant
}

func TestCaseVariantCacheContainment(t *testing.T) {
	root := t.TempDir()
	altRoot := caseVariantPath(t, root)
	inside := filepath.Join(root, "cache")
	if err := os.Mkdir(inside, 0700); err != nil {
		t.Fatal(err)
	}
	caseInside := filepath.Join(altRoot, "CACHE")
	for name, check := range map[string]func() error{
		"existing case-different base": func() error {
			_, err := library.CacheDir(root, caseInside)
			return err
		},
		"case-different root with existing base": func() error {
			_, err := library.CacheDir(altRoot, inside)
			return err
		},
		"missing base under case-different root": func() error {
			_, err := library.Open(root, library.WithCacheDir(filepath.Join(altRoot, "new-cache")))
			return err
		},
	} {
		if err := check(); !errors.Is(err, library.ErrCacheInsideLibrary) {
			t.Fatalf("%s: error = %v, want ErrCacheInsideLibrary", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "new-cache")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected case-variant cache left files behind: %v", err)
	}
}

func TestCaseVariantRootSharesCacheKeyAndLock(t *testing.T) {
	root := t.TempDir()
	altRoot := caseVariantPath(t, root)
	cacheBase := filepath.Join(t.TempDir(), "cache")
	firstDir, err := library.CacheDir(root, cacheBase)
	if err != nil {
		t.Fatal(err)
	}
	secondDir, err := library.CacheDir(altRoot, cacheBase)
	if err != nil {
		t.Fatal(err)
	}
	if firstDir != secondDir {
		t.Fatalf("case variants produced different cache directories: %q != %q", firstDir, secondDir)
	}

	writeBook(t, root, "book.epub", epubtest.Book{Title: "Case Variant"})
	first, err := library.Open(root, library.WithCacheDir(cacheBase))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.Open(altRoot, library.WithCacheDir(cacheBase)); !errors.Is(err, library.ErrCacheLocked) {
		t.Fatalf("case-variant writer error = %v, want ErrCacheLocked", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	warm, err := library.Open(altRoot, library.WithCacheDir(cacheBase))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = warm.Close() }()
	if opens := warm.SourceOpens(); opens != 0 {
		t.Fatalf("case-variant warm start opened %d sources, want 0", opens)
	}
}

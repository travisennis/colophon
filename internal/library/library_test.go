package library_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/library"
)

func TestOpenBuildsImmutableSnapshot(t *testing.T) {
	dir := t.TempDir()
	original := writeBook(t, dir, "unrelated-shelf-173.epub", epubtest.Book{
		Title:      "Pride and Prejudice",
		Creators:   []string{"Jane Austen"},
		Identifier: "urn:isbn:9780141439518",
	})
	info, err := os.Stat(filepath.Join(dir, "unrelated-shelf-173.epub"))
	if err != nil {
		t.Fatal(err)
	}
	cacheBase := filepath.Join(t.TempDir(), "cache")
	lib := openLibraryWithCache(t, dir, cacheBase)
	if warnings := lib.Warnings(); len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	books := lib.List()
	if len(books) != 1 {
		t.Fatalf("books = %d", len(books))
	}
	book := books[0]
	if book.Title != "Pride and Prejudice" {
		t.Fatalf("title = %q", book.Title)
	}
	if len(book.Creators) != 1 || book.Creators[0] != "Jane Austen" {
		t.Fatalf("creators = %q", book.Creators)
	}
	if !strings.HasPrefix(book.ID, "urn:colophon:edition:") {
		t.Fatalf("id = %q", book.ID)
	}
	if book.Filename != "unrelated-shelf-173.epub" || book.Size != int64(len(original)) {
		t.Fatalf("filename/size = %q/%d", book.Filename, book.Size)
	}
	if book.MediaType != library.EPUBMediaType {
		t.Fatalf("media type = %q", book.MediaType)
	}
	if !book.Modified.Equal(info.ModTime()) {
		t.Fatalf("modified = %v, want %v", book.Modified, info.ModTime())
	}
	if book.TitleFallback {
		t.Fatal("unexpected filename fallback")
	}
	found, ok := lib.Get(book.ID)
	if !ok || found.Title != book.Title {
		t.Fatalf("Get = %+v, %v", found, ok)
	}
	if _, ok := lib.Get("urn:colophon:edition:missing"); ok {
		t.Fatal("unknown ID found")
	}
	source, err := lib.OpenSource(book.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(source.File)
	_ = source.Close()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(original) {
		t.Fatal("source bytes differ from fixture")
	}

	// Reopening the same directory with the same cache derives the same public ID.
	if err := lib.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openLibraryWithCache(t, dir, cacheBase)
	if _, ok := reopened.Get(book.ID); !ok {
		t.Fatalf("ID %q not stable across warm reopen", book.ID)
	}
}

func TestBrokenSiblingProducesWarning(t *testing.T) {
	dir := t.TempDir()
	original := writeBook(t, dir, "good.epub", epubtest.Book{Title: "Good Book"})
	if err := os.WriteFile(filepath.Join(dir, "broken.epub"), []byte("not a zip archive"), 0600); err != nil {
		t.Fatal(err)
	}
	lib := openLibrary(t, dir)
	warnings := lib.Warnings()
	if len(warnings) != 1 || warnings[0].Name != "broken.epub" {
		t.Fatalf("warnings = %v", warnings)
	}
	if strings.Contains(warnings[0].Message, dir) {
		t.Fatalf("warning leaks absolute path: %q", warnings[0].Message)
	}
	books := lib.List()
	if len(books) != 1 || books[0].Title != "Good Book" {
		t.Fatalf("books = %+v", books)
	}
	source, err := lib.OpenSource(books[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(source.File)
	_ = source.Close()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(original) {
		t.Fatal("valid book unusable alongside broken sibling")
	}
}

func TestSkipsNonCandidates(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "real.epub", epubtest.Book{Title: "Real"})
	if err := os.WriteFile(filepath.Join(dir, ".hidden.epub"), []byte("hidden"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("notes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.epub", filepath.Join(dir, "link.epub")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "folder.epub"), 0700); err != nil {
		t.Fatal(err)
	}
	lib := openLibrary(t, dir)
	if warnings := lib.Warnings(); len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	books := lib.List()
	if len(books) != 1 || books[0].Filename != "real.epub" {
		t.Fatalf("books = %+v", books)
	}
}

func TestDuplicateCopiesGetDistinctStableIDs(t *testing.T) {
	dir := t.TempDir()
	data, err := epubtest.Build(epubtest.Book{Title: "Same Book"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"copy-a.epub", "copy-b.epub"} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	cacheBase := filepath.Join(t.TempDir(), "cache")
	lib := openLibraryWithCache(t, dir, cacheBase)
	books := lib.List()
	if len(books) != 2 {
		t.Fatalf("books = %d", len(books))
	}
	if books[0].ID == books[1].ID {
		t.Fatalf("duplicate IDs: %q", books[0].ID)
	}
	ids := map[string]string{books[0].Filename: books[0].ID, books[1].Filename: books[1].ID}
	if err := lib.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openLibraryWithCache(t, dir, cacheBase)
	for _, book := range reopened.List() {
		if ids[book.Filename] != book.ID {
			t.Fatalf("ID for %q changed: %q -> %q", book.Filename, ids[book.Filename], book.ID)
		}
	}
}

func TestMissingTitleFallsBackToFilename(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "Odd Book Name.epub", epubtest.Book{Creators: []string{"Anon"}})
	lib := openLibrary(t, dir)
	books := lib.List()
	if len(books) != 1 {
		t.Fatalf("books = %d", len(books))
	}
	if books[0].Title != "Odd Book Name" || !books[0].TitleFallback {
		t.Fatalf("title = %q fallback = %v", books[0].Title, books[0].TitleFallback)
	}
	warnings := lib.Warnings()
	if len(warnings) != 1 || warnings[0].Name != "Odd Book Name.epub" || !strings.Contains(warnings[0].Message, "title") {
		t.Fatalf("warnings = %v", warnings)
	}
}

func TestOpenSourceRejectsReplacementAndSymlinks(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "book.epub", epubtest.Book{Title: "Book"})
	lib := openLibrary(t, dir)
	book := lib.List()[0]

	if _, err := lib.OpenSource("urn:colophon:edition:unknown"); !errors.Is(err, library.ErrNotFound) {
		t.Fatalf("unknown ID err = %v", err)
	}

	targetDir := t.TempDir()
	target := filepath.Join(targetDir, "secret.epub")
	if err := os.WriteFile(target, []byte("SECRET CONTENT"), 0600); err != nil {
		t.Fatal(err)
	}
	bookPath := filepath.Join(dir, "book.epub")
	if err := os.Remove(bookPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, bookPath); err != nil {
		t.Fatal(err)
	}
	if src, err := lib.OpenSource(book.ID); !errors.Is(err, library.ErrUnavailable) {
		if src != nil {
			_ = src.Close()
		}
		t.Fatalf("symlink replacement err = %v", err)
	}

	if err := os.Remove(bookPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bookPath, []byte("replacement bytes, longer than before"), 0600); err != nil {
		t.Fatal(err)
	}
	if src, err := lib.OpenSource(book.ID); !errors.Is(err, library.ErrUnavailable) {
		if src != nil {
			_ = src.Close()
		}
		t.Fatalf("regular replacement err = %v", err)
	}
}

func TestOpenSourceRejectsSameSizeEditWithRestoredMtime(t *testing.T) {
	dir := t.TempDir()
	original := writeBook(t, dir, "book.epub", epubtest.Book{Title: "Book"})
	path := filepath.Join(dir, "book.epub")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	lib := openLibrary(t, dir)
	book := lib.List()[0]

	changed := append([]byte(nil), original...)
	changed[len(changed)/2] ^= 0xff
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(changed, 0); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		t.Fatal("test setup did not preserve size and modification time")
	}

	if src, err := lib.OpenSource(book.ID); !errors.Is(err, library.ErrUnavailable) {
		if src != nil {
			_ = src.Close()
		}
		t.Fatalf("same-size edit with restored mtime err = %v", err)
	}
}

func writeBook(t *testing.T, dir, name string, book epubtest.Book) []byte {
	t.Helper()
	data, err := epubtest.Build(book)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
		t.Fatal(err)
	}
	return data
}

func openLibrary(t *testing.T, dir string) *library.Library {
	t.Helper()
	return openLibraryWithCache(t, dir, filepath.Join(t.TempDir(), "cache"))
}

func openLibraryWithCache(t *testing.T, dir, cacheBase string, opts ...library.Option) *library.Library {
	t.Helper()
	options := append([]library.Option{library.WithCacheDir(cacheBase)}, opts...)
	lib, err := library.Open(dir, options...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lib.Close() })
	return lib
}

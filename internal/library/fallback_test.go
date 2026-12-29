package library

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
)

func TestOpenSourceDigestFallbackDetectsSameSizeEdit(t *testing.T) {
	dir := t.TempDir()
	original, err := epubtest.Build(epubtest.Book{Title: "Fallback"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "book.epub")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	lib := openLibrary(t, dir)
	// Simulate a platform that cannot report an inode change time.
	lib.books[0].source.changeKnown = false
	book := lib.List()[0]

	src, err := lib.OpenSource(book.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(src.File)
	_ = src.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, original) {
		t.Fatal("fallback verification changed served bytes")
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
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

	if src, err := lib.OpenSource(book.ID); !errors.Is(err, ErrUnavailable) {
		if src != nil {
			_ = src.Close()
		}
		t.Fatalf("same-size edit with restored mtime err = %v", err)
	}
}

func openLibrary(t *testing.T, dir string) *Library {
	t.Helper()
	lib, err := Open(dir, WithCacheDir(filepath.Join(t.TempDir(), "cache")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lib.Close() })
	return lib
}

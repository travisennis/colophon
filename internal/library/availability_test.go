package library

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsPlaceholderOrdinaryAndEmptyFiles(t *testing.T) {
	dir := t.TempDir()

	ordinary := filepath.Join(dir, "ordinary.epub")
	if err := os.WriteFile(ordinary, []byte("PK\x03\x04 synthetic epub bytes"), 0o600); err != nil {
		t.Fatalf("write ordinary file: %v", err)
	}
	info, err := os.Stat(ordinary)
	if err != nil {
		t.Fatalf("stat ordinary file: %v", err)
	}
	if isPlaceholder(info) {
		t.Fatal("ordinary regular file classified as placeholder")
	}

	empty := filepath.Join(dir, "empty.epub")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatalf("write empty file: %v", err)
	}
	info, err = os.Stat(empty)
	if err != nil {
		t.Fatalf("stat empty file: %v", err)
	}
	if isPlaceholder(info) {
		t.Fatal("empty regular file classified as placeholder")
	}
}

func TestIsPlaceholderDirectory(t *testing.T) {
	dir := t.TempDir()
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat directory: %v", err)
	}
	if isPlaceholder(info) {
		t.Fatal("directory classified as placeholder")
	}
}

func TestIsPlaceholderNil(t *testing.T) {
	if isPlaceholder(nil) {
		t.Fatal("nil FileInfo classified as placeholder")
	}
}

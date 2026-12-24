//go:build !darwin

package library

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsPlaceholderNonDarwinAlwaysFalse(t *testing.T) {
	dir := t.TempDir()

	ordinary := filepath.Join(dir, "ordinary.epub")
	if err := os.WriteFile(ordinary, []byte("PK\x03\x04 synthetic epub bytes"), 0o600); err != nil {
		t.Fatalf("write ordinary file: %v", err)
	}

	sparse := filepath.Join(dir, "sparse.epub")
	f, err := os.Create(sparse)
	if err != nil {
		t.Fatalf("create sparse file: %v", err)
	}
	if err := f.Truncate(1 << 20); err != nil {
		f.Close()
		t.Fatalf("truncate sparse file: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close sparse file: %v", err)
	}

	paths := []string{ordinary, sparse, dir}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if isPlaceholder(info) {
			t.Errorf("isPlaceholder(%s) = true, want false on non-Darwin", filepath.Base(path))
		}
	}
}
